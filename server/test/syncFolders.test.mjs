// A sync indexes a folder whose own files changed alone, so the folders in
// it keep their indexes, and a new folder with everything in it; and it
// catches a file written over in place with its old time kept.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const made = []
const tmp = p => { const d = fs.mkdtempSync(path.join(os.tmpdir(), p)); made.push(d); return d }
test.after(() => { for (const d of made) fs.rmSync(d, { recursive: true, force: true }) })
const HOME = tmp('sfold-home-')
const KB = tmp('sfold-kb-')
const IX = tmp('sfold-ix-')
const GUFI = process.env.GUFI_BIN || '/opt/gufi/bin'
const REAL = fs.existsSync(path.join(GUFI, 'gufi_dir2index')) && fs.existsSync(path.join(GUFI, 'gufi_query'))

Object.assign(process.env, { HOME, KB_ROOT: KB, INDEX_BASE: IX, GUFI_BIN: GUFI, SWEEP_INTERVAL_SEC: '300' })
for (const k of ['AUTH_JWKS_URL', 'STUDIO_CONFIG_FILE', 'STUDIO_RESTARTABLE', 'PW_PLATFORM_HOST', 'STUDIO_INDEX_DIR', 'STUDIO_DATA_DIR']) delete process.env[k]

const put = (file, text) => { fs.mkdirSync(path.dirname(file), { recursive: true }); fs.writeFileSync(file, text) }
const write = (rel, text) => put(path.join(KB, rel), text)
write('alpha/note.md', 'alpha\n')
write('beta/note.md', 'beta\n')

const { default: Fastify } = await import('fastify')
const { kbRoutes, sanitizedErrorHandler } = await import('../dist/routes.js')
const { GUFI_INDEX } = await import('../dist/config.js')
const { ctimePath } = await import('../dist/dirScan.js')
const B = await import('../dist/libraryBuild.js')
const L = await import('../dist/libraries.js')
const G = await import('../dist/gufi.js')
const app = Fastify()
app.setErrorHandler(sanitizedErrorHandler(app))
await app.register(kbRoutes)
await app.register(B.libraryBuildRoutes)
await app.ready()
const j = async (method, url, body) => (await app.inject({ method, url, ...(body ? { payload: body } : {}) })).json()
const sleep = ms => new Promise(r => setTimeout(r, ms))
const syncNow = async () => (await j('POST', '/api/index/sweep')).changed
const db = rel => path.join(GUFI_INDEX, rel, 'db.db')

test('a sync indexes a changed folder alone and a new folder whole', { skip: !REAL && 'needs GUFI', timeout: 120_000 }, async () => {
  await j('PUT', '/api/index/settings', { depth: 'names' })
  const { id } = await j('POST', '/api/index/build')
  for (let s = (await j('GET', `/api/index/job/${id}`)).state; s === 'queued' || s === 'running'; s = (await j('GET', `/api/index/job/${id}`)).state) await sleep(50)
  assert.deepEqual(await syncNow(), [])

  await sleep(20)
  write('beta/keep/k.md', 'kept\n')
  assert.deepEqual(await syncNow(), ['beta', 'beta/keep'])
  const kept = fs.statSync(db('beta/keep'))

  await sleep(20)
  write('beta/fresh/f.md', 'new\n')
  assert.deepEqual(await syncNow(), ['beta', 'beta/fresh'])
  assert.equal(fs.statSync(db('beta/keep')).ino, kept.ino, 'a folder that did not change was indexed again')
  assert.ok(fs.existsSync(db('beta/fresh')))
  assert.ok(fs.existsSync(db('beta')))
})

// cp -p, scp -p or touch -r onto an existing name: the mtime says nothing
// changed, the ctime that it did.
const writeOver = (file, text) => {
  const was = fs.statSync(file)
  fs.writeFileSync(file, text)
  fs.utimesSync(file, was.atime, was.mtime)
}

test('a sync catches a file written over in place with its old time kept', { skip: !REAL && 'needs GUFI', timeout: 120_000 }, async () => {
  await sleep(20)
  const was = fs.statSync(db('alpha'))
  writeOver(path.join(KB, 'alpha', 'note.md'), 'the quokka\n')
  assert.deepEqual(await syncNow(), ['alpha'])
  assert.notEqual(fs.statSync(db('alpha')).ino, was.ino, 'alpha was not indexed again')
  assert.deepEqual(await syncNow(), [], 'indexing moved a ctime')
  // An index from before ctimes were kept: its first sync records them and
  // takes nothing for changed by them.
  await sleep(20)
  fs.chmodSync(path.join(KB, 'alpha', 'note.md'), 0o600)
  const record = ctimePath(path.join(IX, 'sweep-state.json'))
  fs.rmSync(record)
  assert.deepEqual(await syncNow(), [])
  assert.ok(fs.existsSync(record))
})

test('a library sync catches a file written over in place with its old time kept', { skip: !REAL && 'needs GUFI', timeout: 120_000 }, async () => {
  const src = tmp('sfold-lib-')
  put(path.join(src, 'top.md'), 'top\n')
  put(path.join(src, 'data', 'n.md'), 'A compressor note.\n')
  const r = await j('POST', '/api/libraries/build', { sourceRoot: src, indexRoot: tmp('sfold-libix-'), label: 'Overwritten', create: true })
  const id = r.library.id
  for (let i = 0; i < 600; i++) {
    const l = (await j('GET', '/api/libraries')).libraries.find(x => x.id === id)
    if (l?.build && (l.build.state === 'ready' || l.build.state === 'failed') && !l.build.progress) break
    await sleep(100)
  }
  assert.deepEqual(await B.syncLibrary(id), [])
  await sleep(20)
  writeOver(path.join(src, 'data', 'n.md'), 'A bowfin note.\n')
  assert.deepEqual(await B.syncLibrary(id), ['data'])
  assert.deepEqual((await G.searchFts('bowfin', 5, L.getLibrary(id).indexRoot)).map(h => h.path), ['data/n.md'])
  assert.deepEqual(await B.syncLibrary(id), [], 'indexing moved a ctime')
})
