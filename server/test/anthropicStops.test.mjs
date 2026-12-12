// How the Studio's Anthropic adapter (server/src/chat/anthropic.ts) reports
// the API's stop reasons, and what it asks of a model at its limits.
// Anthropic is a stand-in on the loopback interface; the Go adapter's tests
// (server-go/internal/llm/anthropic_stops_test.go, anthropic_quirks_test.go)
// check the same.
import test from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'

const { modelFetch, toAnthropic, relax } = await import('../dist/chat/anthropic.js')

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

test('an effort above high that a model refuses steps down, and its lower levels keep their effort', () => {
  const ask = effort => ({ model: 'claude-opus-4-5', messages: [{ role: 'user', content: 'hi' }], reasoning_effort: effort })
  const refused = "output_config.effort: Input should be 'low', 'medium' or 'high'"
  const q = {}
  const call = toAnthropic(ask('max'), q)
  assert.equal(call.req.output_config?.effort, 'max')
  assert.ok(relax(call, refused, q))
  assert.equal(call.req.output_config?.effort, 'xhigh', 'max refused: xhigh next')
  assert.ok(relax(call, refused, q))
  assert.equal(call.req.output_config?.effort, 'high', 'xhigh refused: high next')
  assert.ok(!q.noEffort)
  assert.equal(toAnthropic(ask('low'), q).req.output_config?.effort, 'low', 'a lower level keeps its effort')
  assert.equal(toAnthropic(ask('max'), q).req.output_config?.effort, 'high', 'what was refused is remembered')
  assert.equal(toAnthropic(ask('max'), {}).req.output_config?.effort, 'max', 'for that model only')

  const none = {}
  const sonnet = toAnthropic({ ...ask('high'), model: 'claude-sonnet-4-5' }, none)
  assert.ok(relax(sonnet, 'output_config.effort: Extra inputs are not permitted', none))
  assert.equal(sonnet.req.output_config, undefined)
  assert.equal(none.noEffort, true, 'a model that refuses high takes no effort')
})

test('a request a gateway refuses piece by piece, effort at every level last of all but the cache, is answered without effort', async t => {
  const efforts = []
  const gateway = http.createServer((req, res) => {
    let raw = ''
    req.on('data', d => { raw += d })
    req.on('end', () => {
      const b = JSON.parse(raw)
      efforts.push(b.output_config?.effort ?? '')
      const refuse = message => {
        res.writeHead(400, { 'Content-Type': 'application/json' })
        res.end(JSON.stringify({ type: 'error', error: { type: 'invalid_request_error', message } }))
      }
      if (raw.includes('EqQBCkYIBxgCKkBstale')) return refuse('messages.1.content.0: Invalid `signature` in `thinking` block.')
      if (b.max_tokens > 8192) return refuse(`max_tokens: ${b.max_tokens} > 8192, which is the maximum allowed number of output tokens for ${b.model}`)
      if (b.temperature !== undefined) return refuse('temperature: Extra inputs are not permitted')
      if (b.thinking) return refuse('thinking: Extra inputs are not permitted')
      if (b.output_config) return refuse('output_config.effort: Extra inputs are not permitted')
      if (raw.includes('cache_control')) return refuse('cache_control: Extra inputs are not permitted')
      const events = [
        { type: 'message_start', message: { id: 'msg_01Gateway', type: 'message', role: 'assistant', model: b.model, content: [], usage: { input_tokens: 30, output_tokens: 1 } } },
        { type: 'content_block_start', index: 0, content_block: { type: 'text', text: '' } },
        { type: 'content_block_delta', index: 0, delta: { type: 'text_delta', text: 'pong' } },
        { type: 'content_block_stop', index: 0 },
        { type: 'message_delta', delta: { stop_reason: 'end_turn', stop_sequence: null }, usage: { output_tokens: 2 } },
        { type: 'message_stop' },
      ]
      res.writeHead(200, { 'Content-Type': 'text/event-stream' })
      res.end(events.map(e => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join(''))
    })
  })
  await new Promise(r => gateway.listen(0, '127.0.0.1', r))
  t.after(() => gateway.close())
  const stale = { type: 'thinking', thinking: 'The user wants the 2019 survey.', signature: 'EqQBCkYIBxgCKkBstale' }
  const res = await modelFetch(`http://127.0.0.1:${gateway.address().port}/v1/chat/completions`, {
    method: 'POST',
    headers: { 'x-api-key': 'sk-ant-api03-gateway', 'anthropic-version': '2023-06-01' },
    body: JSON.stringify({
      model: 'claude-gateway-1', max_tokens: 32000, temperature: 0.2, reasoning_effort: 'max',
      messages: [
        { role: 'system', content: 'You answer from the knowledge base.' },
        { role: 'user', content: 'Which stations does the survey cover?' },
        { role: 'assistant', content: 'Four.', thinking_blocks: [stale] },
        { role: 'user', content: 'Which four?' },
      ],
    }),
  }, endpoint)
  const text = await res.text()
  assert.equal(res.status, 200, `after ${efforts.length} requests with efforts ${JSON.stringify(efforts)}: ${text}`)
  assert.match(text, /pong/)
  assert.deepEqual(efforts, ['max', 'max', 'max', 'max', 'max', 'xhigh', 'high', '', ''])
})

test('the 1,024 floor is for thinking: a request without it keeps the cap it asked for', () => {
  const label = { type: 'function', function: { name: 'label', parameters: { type: 'object', properties: { kind: { type: 'string' } } } } }
  const forced = toAnthropic({ model: 'claude-opus-5-5', messages: [{ role: 'user', content: 'Label: light rain' }], max_tokens: 50, tools: [label], tool_choice: 'required' }, {})
  assert.equal(forced.req.thinking, undefined)
  assert.equal(forced.req.max_tokens, 50, 'a forced tool goes without thinking and keeps its cap')

  const ask = { model: 'claude-opus-5-5', messages: [{ role: 'user', content: 'One word for light rain?' }], max_tokens: 50 }
  const q = {}
  const call = toAnthropic(ask, q)
  assert.ok(call.req.thinking)
  assert.equal(call.req.max_tokens, 1024, 'with thinking a small cap is raised')
  assert.ok(relax(call, 'thinking: Extra inputs are not permitted', q))
  assert.equal(call.req.thinking, undefined)
  assert.equal(call.req.max_tokens, 50, 'the retry without thinking keeps the cap asked for')
  assert.equal(toAnthropic(ask, q).req.max_tokens, 50, 'later requests to that model keep their cap')
  assert.equal(toAnthropic({ ...ask, max_tokens: 9000 }, { noThinking: true, maxTokens: 4096 }).req.max_tokens, 4096, "the model's ceiling still holds")
})
