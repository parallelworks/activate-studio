import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
process.env.KB_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'kb-'))
process.env.INDEX_BASE = fs.mkdtempSync(path.join(os.tmpdir(), 'ix-'))
const { resolveModel, VOICE_STYLE } = await import('../dist/ragProxy.js')

test('studio-voice is the agent with a spoken-answer style, and keeps an explicit underlying model', () => {
  const v = resolveModel('studio-voice')
  assert.equal(v.mode, 'agent'); assert.equal(v.voice, true)
  const w = resolveModel('studio-voice/me:provider/model-x')
  assert.equal(w.underlying, 'me:provider/model-x'); assert.equal(w.voice, true)
  assert.equal(resolveModel('studio-agent').voice, undefined)
  assert.match(VOICE_STYLE, /one or two short sentences/)
  assert.match(VOICE_STYLE, /No markdown/)
})
