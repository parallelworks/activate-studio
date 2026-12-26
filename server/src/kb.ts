import fs from 'node:fs/promises'
import path from 'node:path'
import { brotliDecompressSync } from 'node:zlib'
import {
  KB_ROOT, EXTRACT_CACHE, EXCLUDE_DIRS, EXCLUDE_FILE_SUFFIXES,
  TEXT_SUFFIXES, EXTRACTED_SUFFIXES, IMAGE_SUFFIXES, MODEL_SUFFIXES, MAX_PREVIEW_BYTES,
} from './config.js'
import { PROVENANCE_PREFIX } from './preextract.js'

/** The line an extract cache entry carries, naming the size, mtime, ctime
 *  and SHA-256 its source had when it was read. It is metadata, not
 *  content: a downmark entry carries it after the provenance line, so
 *  skipping that line skips it; another entry has it as its first line. */
const STAMP_PREFIX = '<!-- studio source '

/** An extract cache entry's text. The Go server writes the text after the
 *  stamp line brotli-compressed when that saves space, and says so on the
 *  line: `<!-- studio source <size> <mtime> <ctime> <sha256> br <length> -->`
 *  (cacheentry.go). The line itself stays plain. An encoding this version
 *  does not know reads as no text. */
export function decodeEntry(b: Buffer): string | null {
  const nl = b.indexOf(10)
  const line = b.subarray(0, nl < 0 || nl > 512 ? 0 : nl).toString('utf8')
  const at = line.indexOf(STAMP_PREFIX)
  const end = at < 0 ? -1 : line.indexOf(' -->', at)
  const f = end < 0 ? [] : line.slice(at + STAMP_PREFIX.length, end).trim().split(/\s+/)
  if (f.length !== 6) return b.toString('utf8')
  if (f[4] !== 'br') return null
  // The plain entry it stands for: the stamp without the encoding.
  const plain = line.slice(0, at + STAMP_PREFIX.length) + f.slice(0, 4).join(' ') + line.slice(end)
  return plain + '\n' + brotliDecompressSync(b.subarray(nl + 1)).toString('utf8')
}

export interface KbEntry {
  name: string
  path: string // relative to KB_ROOT, '' for root
  type: 'dir' | 'file'
  size: number
  mtime: number
  kind: 'text' | 'extracted' | 'image' | 'model' | 'binary' | 'dir'
}

export class KbError extends Error {
  constructor(public status: number, message: string) { super(message) }
}

/** Resolve a client-supplied relative path safely inside a corpus root, the
 * knowledge base unless a library's own source root is given. */
export function resolveKb(rel: string, base: string = KB_ROOT): string {
  const cleaned = rel.replace(/^\/+/, '')
  const abs = path.resolve(base, cleaned)
  if (abs !== base && !abs.startsWith(base + path.sep)) {
    throw new KbError(400, 'path escapes the knowledge base root')
  }
  return abs
}

/** Dot directories the Library shows anyway. */
export const VISIBLE_DOT_DIRS = new Set(['.agents'])

export function classify(name: string, isDir: boolean): KbEntry['kind'] {
  if (isDir) return 'dir'
  const ext = path.extname(name).toLowerCase()
  if (TEXT_SUFFIXES.has(ext)) return 'text'
  if (EXTRACTED_SUFFIXES.has(ext)) return 'extracted'
  if (IMAGE_SUFFIXES.has(ext)) return 'image'
  if (MODEL_SUFFIXES.has(ext)) return 'model'
  return 'binary'
}

export function excluded(name: string, isDir: boolean): boolean {
  if (isDir) return EXCLUDE_DIRS.has(name)
  return EXCLUDE_FILE_SUFFIXES.some(s => name.toLowerCase().endsWith(s))
}

/** Dot entries are left out of a listing unless asked for. The persona
 *  library is the exception, material a user writes that only lives under a
 *  dot to stay out of the way. Machinery (.git, .cache) stays out either
 *  way, by excluded(). */
export function hiddenName(name: string): boolean {
  return name.startsWith('.') && name !== '.' && !VISIBLE_DOT_DIRS.has(name)
}

export async function listDir(rel: string, base: string = KB_ROOT, showHidden = false): Promise<KbEntry[]> {
  const abs = resolveKb(rel, base)
  let dirents
  try {
    dirents = await fs.readdir(abs, { withFileTypes: true })
  } catch (e) {
    // A directory the interface expects but nothing has created yet
    // (chat-sessions before the first chat) lists as empty.
    if ((e as NodeJS.ErrnoException).code === 'ENOENT') return []
    throw e
  }
  const out: KbEntry[] = []
  for (const d of dirents) {
    if (!showHidden && hiddenName(d.name)) continue
    if (excluded(d.name, d.isDirectory())) continue
    const p = path.join(abs, d.name)
    let st
    try { st = await fs.stat(p) } catch { continue }
    out.push({
      name: d.name,
      path: path.relative(base, p),
      type: d.isDirectory() ? 'dir' : 'file',
      size: st.size,
      mtime: Math.floor(st.mtimeMs / 1000),
      kind: classify(d.name, d.isDirectory()),
    })
  }
  out.sort((a, b) => (a.type === b.type ? a.name.localeCompare(b.name) : a.type === 'dir' ? -1 : 1))
  return out
}

/** Extracted-text cache path for a KB-relative file path. */
export function extractPath(rel: string): string {
  return path.join(EXTRACT_CACHE, rel + '.txt')
}

/** Carry a path-keyed cache entry to a new path, if it exists. Extraction
 *  of a large PDF costs seconds; a move is not a reason to redo it. */
export async function moveCacheEntry(from: string, to: string): Promise<void> {
  try {
    await fs.mkdir(path.dirname(to), { recursive: true })
    await fs.rename(from, to)
  } catch { /* nothing cached, or across devices: it will be rebuilt */ }
}

export interface FileContent {
  path: string
  kind: KbEntry['kind']
  size: number
  mtime: number
  truncated: boolean
  content: string | null // null when binary/image (client uses download URL)
  source: 'raw' | 'extracted' | 'none'
  /** Set for extracted text: 'markdown' where downmark converted the
   *  document, 'text' where a fallback reader produced it. The suffix
   *  cannot answer this — the same PDF is Markdown on a host with the
   *  native binary and pdftotext's column-aligned output without it, and
   *  rendering the latter as Markdown turns its columns into code blocks. */
  format?: 'markdown' | 'text'
}

/** The text a library's extraction cache holds for a document or an image,
 *  without its converter's provenance line, or null when there is none. It
 *  reads the cache entry only, so it works when the original file is not
 *  there. */
export async function cachedText(rel: string, cacheRoot: string = EXTRACT_CACHE): Promise<{ content: string; truncated: boolean; format: 'markdown' | 'text' } | null> {
  const file = resolveKb(rel + '.txt', cacheRoot) // refuses a path that leaves the cache
  try {
    const raw = decodeEntry(await fs.readFile(file))
    if (raw === null || !raw.trim()) return null
    // The provenance line is metadata, not content: it decides how the
    // text is rendered and is then dropped from what the reader sees. A
    // stamp line of the entry's own is metadata too.
    const isMarkdown = raw.startsWith(PROVENANCE_PREFIX)
    let text = raw
    if (isMarkdown) {
      text = raw.slice(raw.indexOf('\n') + 1).replace(/^\n/, '')
    } else if (raw.startsWith(STAMP_PREFIX)) {
      // An entry with nothing after the stamp line holds no text.
      const nl = raw.indexOf('\n')
      if (nl < 0) return null
      text = raw.slice(nl + 1)
      if (!text.trim()) return null
    }
    return { content: text.slice(0, MAX_PREVIEW_BYTES), truncated: text.length > MAX_PREVIEW_BYTES, format: isMarkdown ? 'markdown' : 'text' }
  } catch { return null /* no cache entry */ }
}

/** `cacheRoot` is where the library keeps its extracted text, the main
 *  folder's cache unless a library the Studio built gives its own. */
export async function readFileContent(rel: string, root: string = KB_ROOT, cacheRoot: string = EXTRACT_CACHE): Promise<FileContent> {
  const abs = resolveKb(rel, root)
  const st = await fs.stat(abs)
  if (st.isDirectory()) throw new KbError(400, 'path is a directory')
  const kind = classify(abs, false)
  const base = { path: rel, kind, size: st.size, mtime: Math.floor(st.mtimeMs / 1000) }
  if (kind === 'text') {
    const truncated = st.size > MAX_PREVIEW_BYTES
    const fh = await fs.open(abs, 'r')
    try {
      const len = Math.min(st.size, MAX_PREVIEW_BYTES)
      const buf = Buffer.alloc(len)
      await fh.read(buf, 0, len, 0)
      return { ...base, truncated, content: buf.toString('utf8'), source: 'raw' }
    } finally { await fh.close() }
  }
  if (kind === 'extracted' || kind === 'image') {
    // Extracted text for documents; OCR plus vision caption for images.
    const cached = await cachedText(rel, cacheRoot)
    if (cached) return { ...base, ...cached, source: 'extracted' }
    return { ...base, truncated: false, content: null, source: 'none' }
  }
  if (kind === 'binary') {
    // Unknown suffixes are often text anyway (logs, .bak copies, dotless
    // files); sniff the head and serve as text when the bytes read as text.
    const fh = await fs.open(abs, 'r')
    try {
      const len = Math.min(st.size, 65536)
      const head = Buffer.alloc(len)
      await fh.read(head, 0, len, 0)
      if (looksLikeText(head)) {
        const previewLen = Math.min(st.size, MAX_PREVIEW_BYTES)
        const buf = previewLen === len ? head : Buffer.alloc(previewLen)
        if (previewLen !== len) await fh.read(buf, 0, previewLen, 0)
        return { ...base, kind: 'text', truncated: st.size > MAX_PREVIEW_BYTES, content: buf.toString('utf8'), source: 'raw' }
      }
    } finally { await fh.close() }
  }
  return { ...base, truncated: false, content: null, source: 'none' }
}

/** True when a buffer looks like readable text: no NUL bytes and only a
 *  trace of control characters outside tab/newline/carriage return. */
function looksLikeText(buf: Buffer): boolean {
  if (buf.length === 0) return true
  let control = 0
  for (const b of buf) {
    if (b === 0) return false
    if (b < 32 && b !== 9 && b !== 10 && b !== 13) control++
  }
  return control / buf.length < 0.02
}
