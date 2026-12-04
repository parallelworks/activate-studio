// Extract cache entries the Go server compresses (<rel>.txt.br beside the
// plain name, or <rel>.txt.gz from an earlier one) read in this server and
// in enrich.py as the Go server reads them: text, size and time; the plain
// entry unless a compressed one is newer.
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import { createRequire, syncBuiltinESMExports } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { brotliCompressSync, gzipSync } from 'node:zlib'
import { BR, GZ, entryHead, readEntry, removeEntry, statEntry } from '../dist/cacheEntry.js'

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const indexer = path.join(root, 'indexer')
const python = execFileSync('sh', ['-c', `command -v ${process.env.PYTHON_BIN || 'python3'}`], { encoding: 'utf8' }).trim()
const py = code => JSON.parse(execFileSync(python, ['-c', `import sys, json; from pathlib import Path; sys.path.insert(0, ${JSON.stringify(indexer)}); import enrich; ${code}`],
  { encoding: 'utf8', env: { ...process.env, PYTHONDONTWRITEBYTECODE: '1' } }))

test('gzipped and plain cache entries read alike here, in enrich.py and as the Go server reads them', async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'cacheentry-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const text = '<!-- extracted by downmark 0.10.0 -->\n\n' + 'Passages of a paper, ünïcödé. '.repeat(300)
  const entry = path.join(dir, 'a.pdf.txt')
  fs.writeFileSync(entry + GZ, gzipSync(Buffer.from(text, 'utf8')))
  const at = new Date(Date.now() - 3_600_000)
  fs.utimesSync(entry + GZ, at, at)
  const bytes = Buffer.byteLength(text, 'utf8')

  assert.equal(await readEntry(entry), text)
  const st = await statEntry(entry)
  assert.equal(st.size, bytes)
  assert.equal(Math.round(st.mtimeMs / 1000), Math.round(at.getTime() / 1000))
  assert.equal((await entryHead(entry, 38)).toString('utf8'), text.slice(0, 38))
  const p = py(`e = Path(${JSON.stringify(entry)}); print(json.dumps([enrich.cache_read(e), enrich.cache_stat(e)[1], enrich.cache_entry(e) is not None]))`)
  assert.deepEqual(p, [text, bytes, true])

  // A plain entry written after it (by this server or enrich.py) is the
  // entry, even at the same time on a coarse clock; an older one is not.
  fs.writeFileSync(entry, 'plain\r\ntext')
  fs.utimesSync(entry, at, at)
  assert.equal(await readEntry(entry), 'plain\r\ntext')
  assert.deepEqual(py(`e = Path(${JSON.stringify(entry)}); print(json.dumps([enrich.cache_read(e), enrich.cache_stat(e)[1]]))`), ['plain\ntext', 11])
  const before = new Date(at.getTime() - 60_000)
  fs.utimesSync(entry, before, before)
  assert.equal(await readEntry(entry), text)
  assert.equal(py(`print(json.dumps(enrich.cache_read(Path(${JSON.stringify(entry)}))))`), text)

  // An empty gzipped entry (an image with no text) has no size.
  const empty = path.join(dir, 'b.png.txt')
  fs.writeFileSync(empty + GZ, gzipSync(Buffer.alloc(0)))
  assert.equal((await statEntry(empty)).size, 0)
  assert.equal(py(`print(json.dumps(enrich.cache_stat(Path(${JSON.stringify(empty)}))[1]))`), 0)

  await removeEntry(entry)
  assert.equal(fs.existsSync(entry) || fs.existsSync(entry + GZ), false)
  await assert.rejects(readEntry(entry), { code: 'ENOENT' })
  await assert.rejects(statEntry(entry), { code: 'ENOENT' })
  assert.equal(py(`print(json.dumps(enrich.cache_entry(Path(${JSON.stringify(entry)})) is None))`), true)
})

test('brotli entries read here, and in enrich.py when it has the brotli module; without it they are missing', async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'cacheentry-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const text = '<!-- extracted by downmark 0.10.0 -->\n\n' + 'Passages of a paper, ünïcödé. '.repeat(300)
  const entry = path.join(dir, 'a.pdf.txt')
  const at = new Date(Date.now() - 3_600_000)
  fs.writeFileSync(entry + BR, brotliCompressSync(Buffer.from(text, 'utf8')))
  fs.utimesSync(entry + BR, at, at)
  const bytes = Buffer.byteLength(text, 'utf8')
  const e = JSON.stringify(entry)

  assert.equal(await readEntry(entry), text)
  assert.equal((await statEntry(entry)).size, bytes)
  assert.equal((await entryHead(entry, 38)).toString('utf8'), text.slice(0, 38))
  const hasBrotli = py('print(json.dumps(enrich.brotli is not None))')
  assert.deepEqual(py(`e = Path(${e}); print(json.dumps(None if enrich.cache_entry(e) is None else [enrich.cache_read(e), enrich.cache_stat(e)[1]]))`),
    hasBrotli ? [text, bytes] : null)

  // An older gzipped form is not the entry, so enrich.py without brotli
  // reads none rather than the older text; a newer gzipped form is.
  fs.writeFileSync(entry + GZ, gzipSync(Buffer.from('gzipped', 'utf8')))
  const before = new Date(at.getTime() - 60_000)
  fs.utimesSync(entry + GZ, before, before)
  assert.equal(await readEntry(entry), text)
  assert.equal(py(`print(json.dumps(enrich.cache_entry(Path(${e})) is None))`), !hasBrotli)
  const now = new Date()
  fs.utimesSync(entry + GZ, now, now)
  assert.equal(await readEntry(entry), 'gzipped')
  assert.equal(py(`print(json.dumps(enrich.cache_read(Path(${e}))))`), 'gzipped')

  // An empty brotli entry (an image with no text) has no size.
  const empty = path.join(dir, 'b.png.txt')
  fs.writeFileSync(empty + BR, brotliCompressSync(Buffer.alloc(0)))
  assert.equal((await statEntry(empty)).size, 0)
  if (hasBrotli) assert.equal(py(`print(json.dumps(enrich.cache_stat(Path(${JSON.stringify(empty)}))[1]))`), 0)

  await removeEntry(entry)
  assert.equal([entry, entry + GZ, entry + BR].some(f => fs.existsSync(f)), false)
})

test("a brotli entry's head is decoded only as far as asked for", async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'cacheentry-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  let text = '<!-- extracted by downmark 0.10.0 -->\n\n'
  for (let v = 1n; text.length < 1 << 20; v = (v * 6364136223846793005n + 1442695040888963407n) & 0xffffffffffffffffn) text += ` ${v.toString(16)}`
  const entry = path.join(dir, 'a.docx.txt')
  const whole = brotliCompressSync(Buffer.from(text, 'utf8'))
  fs.writeFileSync(entry + BR, whole)
  assert.equal((await statEntry(entry)).size, Buffer.byteLength(text, 'utf8'))
  assert.equal((await entryHead(entry, 40)).toString('utf8'), text.slice(0, 40))
  // Cut off its end: the head is still there, the rest is not, so the
  // size, which takes all of it, fails.
  fs.writeFileSync(entry + BR, whole.subarray(0, whole.length >> 1))
  assert.equal((await entryHead(entry, 40)).toString('utf8'), text.slice(0, 40), 'decoded past the head')
  await assert.rejects(statEntry(entry))
  await assert.rejects(readEntry(entry))
})

const req = createRequire(import.meta.url)

// The version preextract writes in an entry's first line.
async function downmarkVersion() {
  try {
    return JSON.parse(fs.readFileSync(req.resolve('@giraffesyo/downmark/package.json'), 'utf8')).version
  } catch {
    return (await import('@giraffesyo/downmark')).version()
  }
}

test('preextract decodes a current brotli entry once, not twice', async t => {
  const { preExtract } = await import('../dist/preextract.js')
  const ver = await downmarkVersion()
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'preextract-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const kbRoot = path.join(dir, 'kb')
  const cacheRoot = path.join(dir, 'cache')
  fs.mkdirSync(kbRoot)
  fs.mkdirSync(cacheRoot)
  const doc = path.join(kbRoot, 'a.docx')
  fs.writeFileSync(doc, 'not a document: the entry is current, so it is not converted')
  const at = new Date(Date.now() - 3_600_000)
  fs.utimesSync(doc, at, at)
  const text = `<!-- extracted by downmark ${ver} -->\n\n` + crypto.randomBytes(512 * 1024).toString('hex')
  fs.writeFileSync(path.join(cacheRoot, 'a.docx.txt' + BR), brotliCompressSync(Buffer.from(text, 'utf8')))

  const zlib = req('node:zlib')
  const decompress = zlib.brotliDecompressSync
  let decoded = 0
  zlib.brotliDecompressSync = (...args) => {
    const out = decompress(...args)
    decoded += out.length
    return out
  }
  syncBuiltinESMExports()
  t.after(() => {
    zlib.brotliDecompressSync = decompress
    syncBuiltinESMExports()
  })
  const summary = await preExtract({ kbRoot, cacheRoot, ocr: false, jobs: 1 })
  assert.equal(summary.reused, 1, JSON.stringify(summary))
  assert.equal(summary.converted, 0)
  assert.ok(decoded >= text.length && decoded < text.length * 1.5, `${decoded} bytes decoded of an entry of ${text.length}`)
})

test('preextract converts a brotli entry cut short again', async t => {
  const { preExtract } = await import('../dist/preextract.js')
  const ver = await downmarkVersion()
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'preextract-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const kbRoot = path.join(dir, 'kb')
  const cacheRoot = path.join(dir, 'cache')
  fs.mkdirSync(kbRoot)
  fs.mkdirSync(cacheRoot)
  const doc = path.join(kbRoot, 'a.docx')
  fs.copyFileSync(path.join(root, 'testdata', 'corpus', 'docs', 'handbook.docx'), doc)
  const at = new Date(Date.now() - 3_600_000)
  fs.utimesSync(doc, at, at)
  // Current and newer than the document, but cut short: its head is whole.
  const text = `<!-- extracted by downmark ${ver} -->\n\n` + crypto.randomBytes(512 * 1024).toString('hex')
  const whole = brotliCompressSync(Buffer.from(text, 'utf8'))
  fs.writeFileSync(path.join(cacheRoot, 'a.docx.txt' + BR), whole.subarray(0, whole.length >> 1))
  const summary = await preExtract({ kbRoot, cacheRoot, ocr: false, jobs: 1 })
  assert.equal(summary.reused, 0, JSON.stringify(summary))
  assert.equal(summary.converted, 1, JSON.stringify(summary))
  const entry = await readEntry(path.join(cacheRoot, 'a.docx.txt'))
  assert.ok(entry.startsWith(`<!-- extracted by downmark ${ver} -->`) && entry.includes('VELOCITY-INLET-7734'), entry.slice(0, 200))
})

test('enrich.py extracts a brotli entry cut short again, instead of stopping', async t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'preextract-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const kbRoot = path.join(dir, 'kb')
  const cacheRoot = path.join(dir, 'cache')
  const index = path.join(dir, 'index')
  for (const d of [kbRoot, cacheRoot, index]) fs.mkdirSync(d)
  const doc = path.join(kbRoot, 'a.docx')
  py(`import zipfile
with zipfile.ZipFile(${JSON.stringify(doc)}, 'w') as z: z.writestr('word/document.xml', '<w:document><w:body><w:p><w:r><w:t>read again</w:t></w:r></w:p></w:body></w:document>')
print(1)`)
  const at = new Date(Date.now() - 3_600_000)
  fs.utimesSync(doc, at, at)
  // A cut entry Go's Update keeps, which reads only its first byte.
  const text = `<!-- extracted by downmark ${await downmarkVersion()} -->\n\n` + crypto.randomBytes(512 * 1024).toString('hex')
  const whole = brotliCompressSync(Buffer.from(text, 'utf8'))
  fs.writeFileSync(path.join(cacheRoot, 'a.docx.txt' + BR), whole.subarray(0, whole.length >> 1))

  if (!py('print(json.dumps(enrich.brotli is not None))')) t.diagnostic('enrich.py has no brotli module here, so the entry is missing to it, not damaged')
  fs.writeFileSync(path.join(index, 'db.db'), '')
  execFileSync(python, [path.join(indexer, 'enrich.py'), '--kb-root', kbRoot, '--index', index, '--extract-cache', cacheRoot, '--jobs', '1', '--no-ocr'],
    { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], env: { ...process.env, PYTHONDONTWRITEBYTECODE: '1' } })
  const db = JSON.stringify(path.join(index, 'db.db'))
  assert.deepEqual(py(`import sqlite3; print(json.dumps(sqlite3.connect(${db}).execute('SELECT fname, wordf FROM words').fetchall()))`), [['a.docx', 'read again']])
  assert.equal(fs.readFileSync(path.join(cacheRoot, 'a.docx.txt'), 'utf8'), 'read again')

  // A gzipped entry an earlier server left, cut short, still stops the
  // read: its size comes from its trailer, so read as no text, the pass
  // would drop its words and never extract it again.
  const gz = path.join(dir, 'b.docx.txt')
  const zipped = gzipSync(Buffer.from(text, 'utf8'))
  fs.writeFileSync(gz + GZ, zipped.subarray(0, zipped.length >> 1))
  assert.equal(py(`
try: enrich.cache_read(Path(${JSON.stringify(gz)})); print('"read"')
except OSError: print('"OSError"')
except EOFError: print('"EOFError"')`), 'EOFError')
})
