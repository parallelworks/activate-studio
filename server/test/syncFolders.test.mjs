// A sync indexes a folder whose own files changed alone, so the folders in
// it keep their indexes, and a new folder with everything in it.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const tmp = p => fs.mkdtempSync(path.join(os.tmpdir(), p))
const HOME = tmp('sfold-home-')
const KB = tmp('sfold-kb-')
const IX = tmp('sfold-ix-')
const GUFI = process.env.GUFI_BIN || '/opt/gufi/bin'
const REAL = fs.existsSync(path.join(GUFI, 'gufi_dir2index')) && fs.existsSync(path.join(GUFI, 'gufi_query'))

Object.assign(process.env, { HOME, KB_ROOT: KB, INDEX_BASE: IX, GUFI_BIN: GUFI, SWEEP_INTERVAL_SEC: '300' })
for (const k of ['AUTH_JWKS_URL', 'STUDIO_CONFIG_FILE', 'STUDIO_RESTARTABLE', 'PW_PLATFORM_HOST', 'STUDIO_INDEX_DIR', 'STUDIO_DATA_DIR']) delete process.env[k]

const write = (rel, text) => { fs.mkdirSync(path.dirname(path.join(KB, rel)), { recursive: true }); fs.writeFileSync(path.join(KB, rel), text) }
write('alpha/note.md', 'alpha\n')
write('beta/note.md', 'beta\n')

const { default: Fastify } = await import('fastify')
const { kbRoutes, sanitizedErrorHandler } = await import('../dist/routes.js')
const { GUFI_INDEX } = await import('../dist/config.js')
const app = Fastify()
app.setErrorHandler(sanitizedErrorHandler(app))
await app.register(kbRoutes)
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
