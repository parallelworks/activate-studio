import { describe, expect, it } from 'vitest'
import {
  columnNames, deleteCols, deleteRows, headerLine, insertCols, insertRows, parsePasted, quoteCell, readCsv, setCells,
  TABLE_MAX, tooLargeForTable, widthOf, writeCsv,
} from '../src/csvDoc'
import { parseDelimited } from '../src/components/CsvTable'

const same = (text: string, delim = ',') => writeCsv(readCsv(text, delim))

describe('a CSV file read and written back', () => {
  it('comes back byte for byte when nothing changed', () => {
    const files = [
      '',
      'a,b,c\n1,2,3\n',
      'a,b,c\r\n1,2,3\r\n',
      'a,b,c\n1,2,3',
      '﻿Name,Age\nAda,36\n',
      'a,b\n\n\n1,2\n\n',
      '\n\na,b\n',
      'x,"quoted, with comma","with ""quotes"""\n',
      'x,"two\nlines",y\r\n"three\r\nlines\r\nhere",b,c\r\n',
      'a;b;c\n1;2;3\n',
      'a\tb\n"t\tab"\tz\n',
      'mixed\r\nendings\nhere\rtoo\n',
      'ragged,row\nonly one\nthree,cells,here\n',
      '  spaced , values \n',
      '"unclosed,quote\nruns to the end',
      'a,b,\n,,\n',
      '"","",""\n',
    ]
    for (const f of files) expect(same(f, f.includes(';') ? ';' : f.includes('\t') ? '\t' : ',')).toBe(f)
  })

  it('reads values as the read-only table does', () => {
    const text = 'h1,h2\n"a, b","say ""hi"""\n"line\none",x\n'
    expect(readCsv(text, ',').rows.map(r => r.cells)).toEqual(parseDelimited(text, ',').rows)
  })

  it('writes only the rows that changed; the others keep their own quotes and endings', () => {
    const text = '﻿id,"name",note\r\n1,"Ada",first\r\n2,Bob,"second, too"\n3,Cy,third'
    const doc = readCsv(text, ',')
    const out = writeCsv(setCells(doc, [{ r: 2, c: 1, v: 'Robert' }]))
    expect(out).toBe('﻿id,"name",note\r\n1,"Ada",first\r\n2,Robert,"second, too"\n3,Cy,third')
  })

  it('quotes a value that holds the delimiter, a quote or a line break, and nothing else', () => {
    const doc = readCsv('a,b\n1,2\n', ',')
    const out = writeCsv(setCells(doc, [
      { r: 1, c: 0, v: 'x,y' }, { r: 1, c: 1, v: 'say "hi"' },
    ]))
    expect(out).toBe('a,b\n"x,y","say ""hi"""\n')
    expect(writeCsv(setCells(doc, [{ r: 1, c: 0, v: 'two\nlines' }]))).toBe('a,b\n"two\nlines",2\n')
    expect(quoteCell('plain', { delim: ',', eol: '\n', quoteAll: false })).toBe('plain')
    expect(quoteCell('tab\there', { delim: '\t', eol: '\n', quoteAll: false })).toBe('"tab\there"')
    expect(quoteCell('comma,fine', { delim: '\t', eol: '\n', quoteAll: false })).toBe('comma,fine')
  })

  it('writes a line break in a value as the file ends its lines', () => {
    const doc = readCsv('a,b\r\n1,2\r\n', ',')
    expect(writeCsv(setCells(doc, [{ r: 1, c: 1, v: 'one\ntwo' }]))).toBe('a,b\r\n1,"one\r\ntwo"\r\n')
  })

  it('quotes new values where the file quotes all of its own', () => {
    const doc = readCsv('"a","b"\n"1","2"\n', ',')
    expect(doc.quoteAll).toBe(true)
    expect(writeCsv(insertRows(setCells(doc, [{ r: 1, c: 1, v: 'x' }]), 2))).toBe('"a","b"\n"1","x"\n"",""\n')
  })

  it('keeps a file without a final newline that way, and one with it', () => {
    expect(writeCsv(insertRows(readCsv('a,b\n1,2', ','), 2))).toBe('a,b\n1,2\n,')
    expect(writeCsv(insertRows(readCsv('a,b\n1,2\n', ','), 2))).toBe('a,b\n1,2\n,\n')
    // Rows added take the line ending the file uses most.
    expect(writeCsv(insertRows(readCsv('a,b\r\n1,2\r\n3,4\n', ','), 1))).toBe('a,b\r\n,\r\n1,2\r\n3,4\n')
  })

  it('keeps an empty row that is all the file has as a row', () => {
    const doc = insertRows(readCsv('only\n', ','), 1)
    const out = writeCsv(doc)
    expect(out).toBe('only\n""\n')
    expect(readCsv(out, ',').rows).toHaveLength(2)
  })

  it('adds and deletes rows and columns', () => {
    const doc = readCsv('a,b,c\n1,2,3\n4,5,6\n', ',')
    expect(writeCsv(insertRows(doc, 1))).toBe('a,b,c\n,,\n1,2,3\n4,5,6\n')
    expect(writeCsv(deleteRows(doc, [1, 2]))).toBe('a,b,c\n')
    expect(writeCsv(insertCols(doc, 1))).toBe('a,,b,c\n1,,2,3\n4,,5,6\n')
    expect(writeCsv(insertCols(doc, 3, 2))).toBe('a,b,c,,\n1,2,3,,\n4,5,6,,\n')
    expect(writeCsv(deleteCols(doc, 0, 1))).toBe('c\n3\n6\n')
    // A header renamed is its first row's value.
    expect(writeCsv(setCells(doc, [{ r: 0, c: 2, v: 'Status' }]))).toBe('a,b,Status\n1,2,3\n4,5,6\n')
  })

  it('keeps cells it did not change as written when a column comes or goes', () => {
    const doc = readCsv('"a","b"\n"x, y",2\n', ',')
    expect(writeCsv(insertCols(doc, 1))).toBe('"a",,"b"\n"x, y",,2\n')
    expect(writeCsv(deleteCols(doc, 1, 1))).toBe('"a"\n"x, y"\n')
  })

  it('leaves alone rows too short to reach a column put in or taken out', () => {
    const doc = readCsv('a,b,c\nshort\n1,2,3\n', ',')
    expect(writeCsv(insertCols(doc, 2))).toBe('a,b,,c\nshort\n1,2,,3\n')
    expect(writeCsv(deleteCols(doc, 2, 2))).toBe('a,b\nshort\n1,2\n')
  })

  it('fills out a short row, and adds rows, for a value set past them', () => {
    const doc = readCsv('a,b,c\nshort\n', ',')
    expect(writeCsv(setCells(doc, [{ r: 1, c: 2, v: 'z' }]))).toBe('a,b,c\nshort,,z\n')
    expect(writeCsv(setCells(doc, [{ r: 3, c: 0, v: 'new' }]))).toBe('a,b,c\nshort\n,,\nnew,,\n')
  })

  it('changes nothing for a value set as it was', () => {
    const doc = readCsv('a,"b"\n', ',')
    expect(setCells(doc, [{ r: 0, c: 1, v: 'b' }, { r: 5, c: 0, v: '' }])).toBe(doc)
  })

  it('starts an empty file with the rows typed into it', () => {
    const doc = readCsv('', ',')
    expect(writeCsv(setCells(doc, [{ r: 0, c: 0, v: 'Issue' }]))).toBe('Issue\n')
  })

  it('leaves each change to a new document, the one before as it was', () => {
    const doc = readCsv('a,b\n1,2\n', ',')
    const next = setCells(doc, [{ r: 1, c: 0, v: '9' }])
    expect(writeCsv(doc)).toBe('a,b\n1,2\n')
    expect(writeCsv(next)).toBe('a,b\n9,2\n')
    expect(next.rows[0]).toBe(doc.rows[0])
  })

  it('says when a file is too large to edit as a table', () => {
    expect(tooLargeForTable(readCsv('a,b\n1,2\n', ','))).toBeNull()
    const rows = Array.from({ length: TABLE_MAX.rows + 1 }, (_, i) => String(i)).join('\n')
    expect(tooLargeForTable(readCsv(rows, ','))).toMatch(/more than 10,000 rows/)
    const wide = Array.from({ length: TABLE_MAX.cols + 1 }, () => 'x').join(',')
    expect(tooLargeForTable(readCsv(wide, ','))).toMatch(/more than 256 columns/)
    const many = Array.from({ length: 2000 }, () => Array.from({ length: 200 }, () => '1').join(',')).join('\n')
    expect(tooLargeForTable(readCsv(many, ','))).toMatch(/more than 300,000 values/)
    expect(widthOf(readCsv(wide, ','))).toBe(TABLE_MAX.cols + 1)
  })
})

describe('text pasted from a spreadsheet', () => {
  it('is rows of tab separated values, quoted where a value holds a tab, quote or line break', () => {
    expect(parsePasted('a\tb\n1\t2\n')).toEqual([['a', 'b'], ['1', '2']])
    expect(parsePasted('a\tb\r\n1\t2')).toEqual([['a', 'b'], ['1', '2']])
    expect(parsePasted('"two\nlines"\t"say ""hi"""')).toEqual([['two\nlines', 'say "hi"']])
    expect(parsePasted('one')).toEqual([['one']])
    expect(parsePasted('a\n\nb')).toEqual([['a'], [''], ['b']])
  })
})

describe('a new table', () => {
  it('starts with the column names typed, as its header', () => {
    expect(columnNames('Date, Issue, Reported by, Status, Fixed in')).toEqual(['Date', 'Issue', 'Reported by', 'Status', 'Fixed in'])
    expect(columnNames(' , ')).toEqual([])
    expect(headerLine(['Date', 'Issue', 'Say "x"'], ',')).toBe('Date,Issue,"Say ""x"""\n')
    expect(headerLine(['a', 'b'], '\t')).toBe('a\tb\n')
    expect(headerLine([], ',')).toBe('')
  })
})
