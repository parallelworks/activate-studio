/**
 * A CSV or TSV file as the table editor holds it, so that a save writes
 * back what was there wherever nothing changed: each row keeps its text as
 * the file had it, its line ending and the blank lines before it, and a
 * changed row keeps each cell it did not change as it was written (its
 * quotes and all). Only what changed is written anew, in RFC 4180 form: a
 * value holding the delimiter, a quote or a line break is quoted, and its
 * quotes doubled. The file's byte order mark and final newline stay.
 *
 * Every change makes a new document and leaves the old one as it was, so
 * undo is the document before.
 */

export interface CsvRow {
  cells: string[]
  /** The row as the file has it, or null once it has changed. */
  raw: string | null
  /** Each cell as the file writes it, quotes and all; null for one changed or new. */
  src: (string | null)[]
  /** The blank lines before it, their line endings included. */
  lead: string
  /** The line ending after it in the file: '' for a last line without one. */
  eol: string
}

export interface CsvDoc {
  delim: string
  bom: boolean
  /** The line ending new rows take: the one the file uses most. */
  eol: string
  /** What follows the last row: the file's final newline, or nothing. */
  final: string
  /** Blank lines after the last row. */
  tail: string
  /** The file quotes every value, so new ones are quoted too. */
  quoteAll: boolean
  rows: CsvRow[]
}

/** The most a table is edited as a table; past any of them it is edited as text. */
export const TABLE_MAX = { rows: 10_000, cols: 256, values: 300_000 }

/** Reads a file's text. A record is read as `parseDelimited` reads one
 *  (CsvTable.tsx), so the editor shows what the table did. */
export function readCsv(content: string, delim: string): CsvDoc {
  const bom = content.charCodeAt(0) === 0xfeff
  const s = bom ? content.slice(1) : content
  const rows: CsvRow[] = []
  const ends = new Map<string, number>()
  let lead = ''
  let i = 0
  let quoted = 0, all = 0
  while (i < s.length) {
    const start = i
    const cells: string[] = []
    const src: string[] = []
    let field = ''
    let from = i
    let inQuotes = false
    let eolLen = 0
    while (i < s.length) {
      const c = s[i]
      if (inQuotes) {
        if (c === '"') {
          if (s[i + 1] === '"') { field += '"'; i += 2; continue }
          inQuotes = false; i++; continue
        }
        field += c; i++; continue
      }
      if (c === '"' && field === '') { inQuotes = true; i++; continue }
      if (c === delim) { cells.push(field); src.push(s.slice(from, i)); field = ''; i++; from = i; continue }
      if (c === '\r' || c === '\n') { eolLen = c === '\r' && s[i + 1] === '\n' ? 2 : 1; break }
      field += c; i++
    }
    cells.push(field)
    src.push(s.slice(from, i))
    const raw = s.slice(start, i)
    const eol = s.slice(i, i + eolLen)
    i += eolLen
    if (raw === '') { lead += eol; continue }
    if (eol) ends.set(eol, (ends.get(eol) ?? 0) + 1)
    if (rows.length < 500) for (const t of src) { all++; if (t.startsWith('"')) quoted++ }
    rows.push({ cells, raw, src, lead, eol })
    lead = ''
  }
  let eol = '\n', most = 0
  for (const [e, n] of ends) if (n > most) { eol = e; most = n }
  return {
    delim, bom, eol,
    final: rows.length ? rows[rows.length - 1].eol : eol,
    tail: lead,
    quoteAll: all > 1 && quoted / all >= 0.9,
    rows,
  }
}

/** A value as the file writes it. */
export function quoteCell(v: string, doc: Pick<CsvDoc, 'delim' | 'eol' | 'quoteAll'>): string {
  const t = /[\r\n]/.test(v) ? v.replace(/\r\n|\r|\n/g, doc.eol) : v
  return doc.quoteAll || t.includes(doc.delim) || /["\r\n]/.test(t) ? `"${t.replace(/"/g, '""')}"` : t
}

function rowText(r: CsvRow, doc: CsvDoc): string {
  if (r.raw !== null) return r.raw
  const t = r.cells.map((v, c) => r.src[c] ?? quoteCell(v, doc)).join(doc.delim)
  // An empty line is no row when the file is read again.
  return t === '' ? '""' : t
}

/** The file's text. */
export function writeCsv(doc: CsvDoc): string {
  const n = doc.rows.length
  let out = doc.bom ? '﻿' : ''
  doc.rows.forEach((r, i) => { out += r.lead + rowText(r, doc) + (i < n - 1 ? (r.eol || doc.eol) : doc.final) })
  return out + doc.tail
}

/** The most cells a row has. */
export function widthOf(doc: CsvDoc): number {
  let w = 0
  for (const r of doc.rows) w = Math.max(w, r.cells.length)
  return w
}

/** Why the file is not edited as a table, or null when it can be. */
export function tooLargeForTable(doc: CsvDoc): string | null {
  let values = 0
  for (const r of doc.rows) values += r.cells.length
  if (doc.rows.length > TABLE_MAX.rows) return `It has more than ${TABLE_MAX.rows.toLocaleString()} rows`
  if (widthOf(doc) > TABLE_MAX.cols) return `It has more than ${TABLE_MAX.cols} columns`
  if (values > TABLE_MAX.values) return `It has more than ${TABLE_MAX.values.toLocaleString()} values`
  return null
}

const blankRow = (width: number): CsvRow => ({ cells: Array(width).fill(''), raw: null, src: Array(width).fill(null), lead: '', eol: '' })

/** Values set at rows and columns; a row past the end is added, and a row
 *  shorter than the column is filled out with empty cells. A value that is
 *  as it was changes nothing. */
export function setCells(doc: CsvDoc, changes: { r: number; c: number; v: string }[]): CsvDoc {
  let rows: CsvRow[] | null = null
  const width = Math.max(1, widthOf(doc))
  for (const { r, c, v } of changes) {
    const list = rows ?? doc.rows
    if ((list[r]?.cells[c] ?? '') === v && (r < list.length || v === '')) continue
    if (!rows) rows = [...doc.rows]
    while (rows.length <= r) rows.push(blankRow(width))
    const was = rows[r]
    const row: CsvRow = { ...was, raw: null, cells: [...was.cells], src: [...was.src] }
    while (row.cells.length <= c) { row.cells.push(''); row.src.push(null) }
    row.cells[c] = v
    row.src[c] = null
    rows[r] = row
  }
  return rows ? { ...doc, rows } : doc
}

/** `n` empty rows put in at row `at`. */
export function insertRows(doc: CsvDoc, at: number, n = 1): CsvDoc {
  const width = Math.max(1, widthOf(doc))
  const rows = [...doc.rows]
  rows.splice(Math.min(at, rows.length), 0, ...Array.from({ length: n }, () => blankRow(width)))
  return { ...doc, rows }
}

export function deleteRows(doc: CsvDoc, which: Iterable<number>): CsvDoc {
  const gone = new Set(which)
  return { ...doc, rows: doc.rows.filter((_, i) => !gone.has(i)) }
}

/** `n` empty columns put in at column `at`, in each row that reaches it. */
export function insertCols(doc: CsvDoc, at: number, n = 1): CsvDoc {
  if (!doc.rows.length) return insertCols(insertRows(doc, 0), at, n)
  return {
    ...doc,
    rows: doc.rows.map(r => {
      if (r.cells.length < at) return r
      const cells = [...r.cells], src = [...r.src]
      cells.splice(at, 0, ...Array(n).fill(''))
      src.splice(at, 0, ...Array(n).fill(null))
      return { ...r, raw: null, cells, src }
    }),
  }
}

/** Columns `from` to `to`, both included, taken out of each row that has them. */
export function deleteCols(doc: CsvDoc, from: number, to: number): CsvDoc {
  return {
    ...doc,
    rows: doc.rows.map(r => {
      if (r.cells.length <= from) return r
      const cells = [...r.cells], src = [...r.src]
      cells.splice(from, to - from + 1)
      src.splice(from, to - from + 1)
      if (!cells.length) { cells.push(''); src.push(null) }
      return { ...r, raw: null, cells, src }
    }),
  }
}

/** Text copied from a spreadsheet: rows of tab separated values, a value
 *  in quotes where it holds a tab, a quote or a line break. */
export function parsePasted(text: string): string[][] {
  const t = text.replace(/\r\n?/g, '\n').replace(/\n$/, '')
  const rows: string[][] = []
  let row: string[] = []
  let field = ''
  let inQuotes = false
  for (let i = 0; i < t.length; i++) {
    const c = t[i]
    if (inQuotes) {
      if (c === '"') {
        if (t[i + 1] === '"') { field += '"'; i++ } else inQuotes = false
      } else field += c
      continue
    }
    if (c === '"' && field === '') { inQuotes = true; continue }
    if (c === '\t') { row.push(field); field = ''; continue }
    if (c === '\n') { row.push(field); rows.push(row); row = []; field = ''; continue }
    field += c
  }
  row.push(field)
  rows.push(row)
  return rows
}

/** The header row a new table starts with, from the names typed. */
export function headerLine(names: string[], delim: string): string {
  if (!names.length) return ''
  return names.map(n => quoteCell(n, { delim, eol: '\n', quoteAll: false })).join(delim) + '\n'
}

/** Column names as typed for a new table: separated by commas. */
export function columnNames(typed: string): string[] {
  return typed.split(/[,\t]/).map(s => s.trim()).filter(Boolean)
}
