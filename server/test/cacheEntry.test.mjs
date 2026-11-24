// Extract cache entries the Go server compresses (<rel>.txt.br beside the
// plain name, or <rel>.txt.gz from an earlier one) read in this server and
// in enrich.py as the Go server reads them: text, size and time; the plain
// entry unless a compressed one is newer.
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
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
