// Extract cache entries the Go server gzips (<rel>.txt.gz beside the plain
// name) read in this server and in enrich.py as the Go server reads them:
// text, size and time; the plain entry unless the gzipped one is newer.
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync } from 'node:zlib'
import { GZ, entryHead, readEntry, removeEntry, statEntry } from '../dist/cacheEntry.js'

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
