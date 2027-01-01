import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
const IX = fs.mkdtempSync(path.join(os.tmpdir(), 'ix-'))
process.env.KB_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'kb-'))
process.env.INDEX_BASE = IX
process.env.STUDIO_RUN_POLL_MS = '15'
// A conversation that launched the run, written before the modules load.
fs.writeFileSync(path.join(IX, 'conversations.json'), JSON.stringify([{ id: 'c1', title: 'hpc', owner: 'me', createdAt: 'x', updatedAt: 'x', activeBranchId: null,
  messages: [{ id: 'u1', role: 'user', content: 'run it', timestamp: 'x' }, { id: 'a1', role: 'assistant', content: 'launched', parentId: 'u1', timestamp: 'x' }] }]))
// A running run also looks for the session it opened; these tests never reach a platform.
globalThis.fetch = async () => { throw new Error('no network in tests') }
const runs = await import('../dist/runs.js')
const sleep = ms => new Promise(r => setTimeout(r, ms))
// Waits for what a step needs, not a fixed span: a loaded runner drifts the
// poll timer and the writes after it.
async function until(what, ok, ms = 10_000) {
  const deadline = Date.now() + ms
  // A file read while it is written counts as not yet.
  const met = () => { try { return ok() } catch { return false } }
  while (!met()) {
    if (Date.now() > deadline) assert.fail(`waited ${ms} ms for ${what}`)
    await sleep(15)
  }
}
const lastNote = () => JSON.parse(fs.readFileSync(path.join(IX, 'conversations.json'), 'utf8'))[0].messages.at(-1)

test('a launched run is followed to its end, recorded, and reported into its conversation', async () => {
  let views = 0
  runs.setRunsCli(async args => { assert.deepEqual(args.slice(0, 3), ['workflows', 'runs', 'view']); views++; return JSON.stringify({ slug: args[3], status: views < 3 ? 'running' : 'completed' }) + '\n\nA new version of the PW CLI is available.\n' })
  runs.recordRun({ slug: 'hellobatch-00007', workflow: 'hellobatch', resource: 'vega', conversationId: 'c1', owner: 'me' })
  assert.equal(runs.listRuns()[0].state, 'running')
  await until('the run to complete', () => runs.listRuns()[0].state === 'completed')
  const r = runs.listRuns()[0]
  assert.equal(r.state, 'completed'); assert.ok(r.endedAt)
  const lines = fs.readFileSync(path.join(IX, 'runs.jsonl'), 'utf8').trim().split('\n').map(l => JSON.parse(l))
  assert.deepEqual(lines.map(l => l.t), ['launch', 'end'])
  await until('the note in the conversation', () => lastNote().id !== 'a1')
  const note = lastNote()
  assert.equal(note.role, 'assistant')
  assert.equal(note.parentId, 'a1', 'parented to the last message so it sits on the active branch')
  assert.match(note.content, /Run hellobatch-00007 of hellobatch on vega finished: completed/)
  assert.match(note.content, /workflow_run_detail hellobatch-00007/)
})
test('after a restart, runs that had not ended are watched again from the file', async () => {
  runs.resetRunsForTests()
  fs.writeFileSync(path.join(IX, 'runs.jsonl'), JSON.stringify({ t: 'launch', slug: 'x-1', workflow: 'w', launchedAt: '2026-09-05T00:00:00Z' }) + '\n'
    + JSON.stringify({ t: 'launch', slug: 'x-2', workflow: 'w', launchedAt: '2026-09-05T00:00:01Z' }) + '\n'
    + JSON.stringify({ t: 'end', slug: 'x-2', state: 'completed', endedAt: '2026-09-05T00:01:00Z' }) + '\n')
  const fresh = await import('../dist/runs.js?v=2')
  const asked = []
  fresh.setRunsCli(async args => { asked.push(args[3]); return JSON.stringify({ status: 'error' }) })
  assert.equal(fresh.watchRegisteredRuns(), 1, 'only the run without an end event')
  await until('x-1 to be read as an error', () => fresh.listRuns().find(r => r.slug === 'x-1').state === 'error')
  assert.deepEqual([...new Set(asked)], ['x-1'])
  assert.equal(fresh.listRuns().find(r => r.slug === 'x-1').state, 'error')
  assert.equal(fresh.listRuns().find(r => r.slug === 'x-2').state, 'completed')
})
test('a run the platform keeps failing to report is dropped from watching, not polled forever', async () => {
  const fresh = await import('../dist/runs.js?v=3')
  fresh.resetRunsForTests()
  let n = 0
  fresh.setRunsCli(async () => { n++; throw new Error('Workflow run not found') })
  fresh.recordRun({ slug: 'gone-1', workflow: 'w' })
  // Wait for the give-up point rather than a fixed span: a loaded runner
  // drifts the interval timer, and a count band around a sleep is exactly
  // the assertion that flakes there. Then a grace period proves it stopped.
  const deadline = Date.now() + 10_000
  while (n < 30 && Date.now() < deadline) await sleep(15)
  assert.equal(n, 30, `gave up after 30 failures (saw ${n})`)
  await sleep(15 * 6)
  assert.equal(n, 30, `no polls after giving up (saw ${n})`)
})
