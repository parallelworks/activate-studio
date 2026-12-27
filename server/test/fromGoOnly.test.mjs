// Behind the Go server that started it (STUDIO_BEHIND_GO=1 with the bridge
// secret), Node answers only requests that carry the secret; started any
// other way, it answers as before.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import Fastify from 'fastify'

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fromgo-'))
process.env.KB_ROOT = path.join(tmp, 'kb')
process.env.INDEX_BASE = path.join(tmp, 'ix')
fs.mkdirSync(process.env.KB_ROOT)
fs.mkdirSync(process.env.INDEX_BASE)

const { fromGoOnly, BRIDGE_HEADER } = await import('../dist/frontBridge.js')

async function appWith(env) {
  const saved = { behind: process.env.STUDIO_BEHIND_GO, secret: process.env.STUDIO_BRIDGE_SECRET }
  for (const [k, v] of Object.entries(env)) {
    if (v === undefined) delete process.env[k]
    else process.env[k] = v
  }
  const app = Fastify()
  fromGoOnly(app)
  app.get('/healthz', async () => ({ ok: true }))
  app.post('/api/chat/stream', async () => ({ ok: true }))
  app.post('/internal/gufi-vt', async () => 'own secret')
  await app.ready()
  for (const [k, v] of Object.entries({ STUDIO_BEHIND_GO: saved.behind, STUDIO_BRIDGE_SECRET: saved.secret })) {
    if (v === undefined) delete process.env[k]
    else process.env[k] = v
  }
  return app
}

test('behind the Go server, only a request with the bridge secret is answered', async () => {
  const app = await appWith({ STUDIO_BEHIND_GO: '1', STUDIO_BRIDGE_SECRET: 's3cret' })
  process.env.STUDIO_BRIDGE_SECRET = 's3cret'
  try {
    assert.equal((await app.inject({ url: '/healthz' })).statusCode, 404)
    assert.equal((await app.inject({ method: 'POST', url: '/api/chat/stream', payload: {} })).statusCode, 404)
    assert.equal((await app.inject({ url: '/healthz', headers: { [BRIDGE_HEADER]: 'wrong!' } })).statusCode, 404)
    assert.equal((await app.inject({ url: '/healthz', headers: { [BRIDGE_HEADER]: 's3cret' } })).statusCode, 200)
    assert.equal((await app.inject({ method: 'POST', url: '/api/chat/stream', payload: {}, headers: { [BRIDGE_HEADER]: 's3cret' } })).statusCode, 200)
    // gufi_vt's wrapper keeps its own per-process secret, checked by its route.
    assert.equal((await app.inject({ method: 'POST', url: '/internal/gufi-vt?x=1', payload: {} })).statusCode, 200)
  } finally {
    delete process.env.STUDIO_BRIDGE_SECRET
    await app.close()
  }
})

test('a Node not started by the Go server answers as before', async () => {
  for (const env of [{ STUDIO_BEHIND_GO: undefined, STUDIO_BRIDGE_SECRET: 's3cret' }, { STUDIO_BEHIND_GO: '1', STUDIO_BRIDGE_SECRET: undefined }]) {
    const app = await appWith(env)
    try {
      assert.equal((await app.inject({ url: '/healthz' })).statusCode, 200, JSON.stringify(env))
    } finally {
      await app.close()
    }
  }
})
