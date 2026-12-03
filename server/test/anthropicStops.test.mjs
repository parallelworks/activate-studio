// How the Studio's Anthropic adapter (server/src/chat/anthropic.ts) reports
// the API's stop reasons. Anthropic is a stand-in on the loopback interface;
// server-go/internal/llm/anthropic_stops_test.go checks the Go adapter alike.
import test from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'

const { modelFetch } = await import('../dist/chat/anthropic.js')

const anthropic = http.createServer((req, res) => {
  let raw = ''
  req.on('data', d => { raw += d })
  req.on('end', () => {
    const body = JSON.parse(raw)
    const events = [
      { type: 'message_start', message: { id: 'msg_01Paused', type: 'message', role: 'assistant', model: body.model, content: [], usage: { input_tokens: 30, output_tokens: 1 } } },
      { type: 'content_block_start', index: 0, content_block: { type: 'text', text: '' } },
      { type: 'content_block_delta', index: 0, delta: { type: 'text_delta', text: 'The survey covers four stations; ' } },
      { type: 'content_block_stop', index: 0 },
      { type: 'message_delta', delta: { stop_reason: 'pause_turn', stop_sequence: null }, usage: { output_tokens: 12 } },
      { type: 'message_stop' },
    ]
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    res.end(events.map(e => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join(''))
  })
})
await new Promise(r => anthropic.listen(0, '127.0.0.1', r))
test.after(() => anthropic.close())
const base = `http://127.0.0.1:${anthropic.address().port}/v1`
const endpoint = { auth: 'x-api-key', protocol: 'anthropic' }
const send = body => modelFetch(`${base}/chat/completions`, { method: 'POST', headers: { 'x-api-key': 'sk-ant-api03-stops', 'anthropic-version': '2023-06-01' }, body: JSON.stringify(body) }, endpoint)

test('a turn the API pauses, to be sent back and continued, ends as length, streamed or whole', async () => {
  for (const stream of [false, true]) {
    const text = await (await send({ model: 'claude-opus-5-5', messages: [{ role: 'user', content: 'Which stations does the survey cover?' }], stream })).text()
    assert.match(text, /four stations/)
    assert.match(text, /"finish_reason":"length"/, `stream ${stream}: ${text}`)
    assert.doesNotMatch(text, /"finish_reason":"stop"/, `stream ${stream}: a paused turn reads as finished`)
  }
})

test("an Anthropic endpoint's model listing follows a redirect on its own origin only, so its key and headers go to no other host", async t => {
  const reached = []
  const other = http.createServer((req, res) => {
    reached.push(req.headers)
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end('{"data":[]}')
  })
  await new Promise(r => other.listen(0, '127.0.0.1', r))
  const listed = []
  // The endpoint moves its listing to /v1/models/ on its own origin.
  const own = http.createServer((req, res) => {
    const [path, query = ''] = req.url.split('?')
    if (path === '/v1/models/') {
      listed.push([req.headers['x-api-key'], req.headers['x-tenant'], query])
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end('{"data":[{"id":"claude-opus-4-5","type":"model"}]}')
      return
    }
    res.writeHead(308, { Location: `/v1/models/?${query}` })
    res.end()
  })
  // This one sends it to another host.
  const away = http.createServer((req, res) => {
    res.writeHead(307, { Location: `http://127.0.0.1:${other.address().port}${req.url}` })
    res.end()
  })
  await new Promise(r => own.listen(0, '127.0.0.1', r))
  await new Promise(r => away.listen(0, '127.0.0.1', r))
  t.after(() => { for (const s of [other, own, away]) { s.closeAllConnections(); s.close() } })
  const ep = { auth: 'x-api-key', protocol: 'anthropic', headers: [{ name: 'X-Tenant', value: 'tenant-secret' }] }
  const headers = { 'x-api-key': 'sk-ant-api03-listing', 'X-Tenant': 'tenant-secret', 'anthropic-version': '2023-06-01' }

  const res = await modelFetch(`http://127.0.0.1:${own.address().port}/v1/models`, { headers }, ep)
  assert.equal(res.status, 200)
  assert.deepEqual((await res.json()).data.map(m => m.id), ['claude-opus-4-5'])
  assert.deepEqual(listed, [['sk-ant-api03-listing', 'tenant-secret', 'limit=1000']], 'the same origin is sent the key and headers')

  await assert.rejects(modelFetch(`http://127.0.0.1:${away.address().port}/v1/models`, { headers }, ep))
  assert.deepEqual(reached.map(h => [h['x-api-key'], h['x-tenant']]), [], 'the other host was sent the key and the tenant header')
})
