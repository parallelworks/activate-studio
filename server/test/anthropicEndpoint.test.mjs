// An endpoint that speaks Anthropic's Messages API. The Studio still builds
// chat completions; for an endpoint whose protocol is "anthropic" each one is
// sent to /messages with cache breakpoints, and the answer read back as a
// chat completion. Thinking blocks come back beside the turn and go back with
// it, as Claude requires within a tool loop. Test, the model list, health,
// chat, and the OpenAI-compatible endpoint the Studio serves all work through
// it. Anthropic is a stand-in on the loopback interface.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'

const IX = fs.mkdtempSync(path.join(os.tmpdir(), 'an-ix-'))
process.env.KB_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'an-kb-'))
process.env.INDEX_BASE = IX
process.env.HOME = fs.mkdtempSync(path.join(os.tmpdir(), 'an-home-'))
process.env.PW_GATEWAY_URL = 'https://gw.test/api/openai/v1'
for (const k of ['AUTH_JWKS_URL', 'PW_API_KEY', 'OPENAI_API_KEY', 'DISABLE_PERSONAL_KEYS', 'PW_ALLOCATION']) delete process.env[k]
process.env.AI_ENABLED = '1'

const KEY = 'sk-ant-api03-studio-test-0001'
const SIG = 'EqQBCkYIBxgCKkB'
const THOUGHT = 'The person asks about a report, so the library search comes first.'
const STALE = { type: 'thinking', thinking: 'The user wants the 2019 survey.', signature: `${SIG}stale` }

// Every request Anthropic sees, with the headers it was sent.
const seen = []
const messagesSeen = () => seen.filter(r => r.method === 'POST')
const anthropic = http.createServer((req, res) => {
  const error = (status, type, message) => { res.writeHead(status, { 'Content-Type': 'application/json', 'request-id': 'req_011' }); res.end(JSON.stringify({ type: 'error', error: { type, message } })) }
  let raw = ''
  req.on('data', d => { raw += d })
  req.on('end', () => {
    const body = raw ? JSON.parse(raw) : null
    seen.push({ method: req.method, url: req.url, headers: req.headers, body, raw })
    const [pathname, query] = req.url.split('?')
    if (req.headers['x-api-key'] !== KEY) return error(401, 'authentication_error', 'invalid x-api-key')
    if (req.headers['anthropic-version'] !== '2023-06-01') return error(400, 'invalid_request_error', 'anthropic-version: header is required')
    if (req.method === 'GET' && pathname === '/anthropic/v1/models') {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      return res.end(JSON.stringify({
        data: [
          { type: 'model', id: 'claude-opus-5-5', display_name: 'Claude Opus 5.5', created_at: '2026-09-01T00:00:00Z' },
          { type: 'model', id: 'claude-haiku-4-5-20251001', display_name: 'Claude Haiku 4.5', created_at: '2025-10-01T00:00:00Z' },
        ],
        has_more: false, first_id: 'claude-opus-5-5', last_id: 'claude-haiku-4-5-20251001', limit: query,
      }))
    }
    if (req.method !== 'POST' || pathname !== '/anthropic/v1/messages') return error(404, 'not_found_error', 'Not found')
    if (body.model === 'claude-haiku-4-5-20251001' && body.thinking) return error(400, 'invalid_request_error', 'thinking.type.adaptive: Adaptive thinking is not supported on this model.')
    if (raw.includes(STALE.signature)) return error(400, 'invalid_request_error', 'messages.1.content.0: Invalid `signature` in `thinking` block. The block is bound to a different conversation. Remove the block, or set `thinking.block_binding.prefix_mismatch_behavior` to "drop_block".')
    const msgs = body.messages
    const lastCall = msgs.map((m, i) => [m, i]).filter(([m]) => m.role === 'assistant' && m.content.some(b => b.type === 'tool_use')).pop()
    if (body.thinking && lastCall && lastCall[0].content[0].type !== 'thinking') {
      return error(400, 'invalid_request_error', `messages.${lastCall[1]}.content.0.type: Expected \`thinking\` or \`redacted_thinking\`, but found \`${lastCall[0].content[0].type}\`. When \`thinking\` is enabled, a final \`assistant\` message must start with a thinking block (preceeding the lastmost set of \`tool_use\` and \`tool_result\` blocks).`)
    }

    const events = []
    const later = msgs.length > 1
    events.push({ type: 'message_start', message: { id: 'msg_01XFDUDYJgAACzvnptvVoYEL', type: 'message', role: 'assistant', model: body.model, content: [], stop_reason: null, usage: { input_tokens: 24, cache_creation_input_tokens: later ? 310 : 1480, cache_read_input_tokens: later ? 1480 : 0, output_tokens: 1 } } })
    let i = 0
    if (body.thinking) {
      events.push(
        { type: 'content_block_start', index: i, content_block: { type: 'thinking', thinking: '', signature: '' } },
        { type: 'content_block_delta', index: i, delta: { type: 'thinking_delta', thinking: THOUGHT } },
        { type: 'content_block_delta', index: i, delta: { type: 'signature_delta', signature: SIG + body.model } },
        { type: 'content_block_stop', index: i },
      )
      i++
    }
    const answered = msgs.some(m => m.role === 'user' && m.content.some(b => b.type === 'tool_result'))
    const offered = (body.tools ?? []).length > 0 && body.tool_choice?.type !== 'none'
    let stop = 'end_turn'
    const text = (...parts) => {
      events.push({ type: 'content_block_start', index: i, content_block: { type: 'text', text: '' } })
      for (const p of parts) events.push({ type: 'content_block_delta', index: i, delta: { type: 'text_delta', text: p } })
      events.push({ type: 'content_block_stop', index: i })
    }
    if (answered) {
      text('The library has no report ', 'on the pump fault tree.')
    } else if (offered) {
      const search = body.tools.find(t => t.name === 'search_kb')
      events.push({ type: 'content_block_start', index: i, content_block: { type: 'tool_use', id: 'toolu_01A09q90qw90lq917835lq9', name: search ? 'search_kb' : body.tools[0].name, input: {} } })
      if (search) {
        events.push(
          { type: 'content_block_delta', index: i, delta: { type: 'input_json_delta', partial_json: '{"query": "pump' } },
          { type: 'content_block_delta', index: i, delta: { type: 'input_json_delta', partial_json: ' fault tree"}' } },
        )
      }
      events.push({ type: 'content_block_stop', index: i })
      stop = 'tool_use'
    } else {
      text('po', 'ng')
    }
    events.push({ type: 'message_delta', delta: { stop_reason: stop, stop_sequence: null }, usage: { output_tokens: 48 } }, { type: 'message_stop' })
    res.writeHead(200, { 'Content-Type': 'text/event-stream', 'request-id': 'req_012' })
    res.end(events.map(e => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join(''))
  })
})
await new Promise(r => anthropic.listen(0, '127.0.0.1', r))
const origin = `http://127.0.0.1:${anthropic.address().port}`
const baseUrl = `${origin}/anthropic/v1`
test.after(() => anthropic.close())

const { default: Fastify } = await import('fastify')
const { kbRoutes, sanitizedErrorHandler } = await import('../dist/routes.js')
const { chatRoutes } = await import('../dist/chat/routes.js')
const { settingsRoutes } = await import('../dist/settings.js')
const { ragProxyRoutes } = await import('../dist/ragProxy.js')
const { modelHeaders } = await import('../dist/chat/gateway.js')
const { toAnthropic, anthropicBody, relax } = await import('../dist/chat/anthropic.js')
const C = await import('../dist/credentials.js')

const app = Fastify()
app.setErrorHandler(sanitizedErrorHandler(app))
await app.register(kbRoutes)
await app.register(settingsRoutes)
await app.register(chatRoutes)
await app.register(ragProxyRoutes)
await app.ready()
const j = async (method, url, payload) => {
  const r = await app.inject({ method, url, ...(payload ? { payload } : {}) })
  return { status: r.statusCode, body: r.json() }
}

const endpoint = { auth: 'x-api-key', protocol: 'anthropic' }

test('the protocol is an option like the others, OpenAI unless set', () => {
  assert.deepEqual(C.normalizeEndpointOptions(endpoint), endpoint)
  assert.deepEqual(C.normalizeEndpointOptions({ protocol: 'anthropic' }), { protocol: 'anthropic' }, 'on its own it is still something to store')
  assert.equal(C.normalizeEndpointOptions({ protocol: 'openai' }), null, 'OpenAI is the default, stored as nothing')
  assert.throws(() => C.normalizeEndpointOptions({ protocol: 'gemini' }), /unknown protocol "gemini"/)
  assert.equal(C.endpointSummary({ auth: 'api-key' }).protocol, 'openai', 'options saved before the protocol existed read as OpenAI')
  assert.equal(C.endpointSummary(endpoint).protocol, 'anthropic')
  assert.deepEqual(modelHeaders('k', endpoint), { 'x-api-key': 'k', 'anthropic-version': '2023-06-01' })
  assert.deepEqual(modelHeaders('k', { ...endpoint, auth: 'none', headers: [{ name: 'Anthropic-Version', value: '2023-01-01' }] }), { 'Anthropic-Version': '2023-01-01' }, 'a version of its own is kept')
  assert.deepEqual(modelHeaders('k', { auth: 'x-api-key' }), { 'x-api-key': 'k' })
})

test('a chat completion becomes the Messages request the Go server sends, byte for byte', () => {
  const searchTool = { type: 'function', function: { name: 'search_kb', description: 'Search the knowledge base.', parameters: { type: 'object', properties: { query: { type: 'string' } }, required: ['query'] } } }
  const call = toAnthropic({
    model: 'claude-opus-5-5',
    messages: [
      { role: 'system', content: 'You answer from the knowledge base.' },
      { role: 'user', content: 'When were the tide gauges last calibrated?' },
      {
        role: 'assistant', content: 'Searching.',
        tool_calls: [
          { id: 'toolu_1', type: 'function', function: { name: 'search_kb', arguments: '{"query":"tide gauge calibration"}' } },
          { id: 'toolu_2', type: 'function', function: { name: 'search_kb', arguments: '' } },
        ],
        thinking_blocks: [{ type: 'thinking', thinking: 'Two searches <first>.', signature: 'EqQBsig' }],
      },
      { role: 'tool', tool_call_id: 'toolu_1', content: 'tide-gauges/2019-survey.pdf: recalibrated in March' },
      { role: 'tool', tool_call_id: 'toolu_2', content: '' },
    ],
    tools: [searchTool], tool_choice: 'auto', max_tokens: 8192, reasoning_effort: 'high', stream: false,
  })
  // The same string as server-go/internal/llm/anthropic_test.go's.
  const want = '{"model":"claude-opus-5-5","max_tokens":8192,' +
    '"system":[{"type":"text","text":"You answer from the knowledge base.","cache_control":{"type":"ephemeral"}}],' +
    '"messages":[{"role":"user","content":[{"type":"text","text":"When were the tide gauges last calibrated?"}]},' +
    '{"role":"assistant","content":[{"type":"thinking","thinking":"Two searches <first>.","signature":"EqQBsig"},' +
    '{"type":"text","text":"Searching."},' +
    '{"type":"tool_use","id":"toolu_1","name":"search_kb","input":{"query":"tide gauge calibration"}},' +
    '{"type":"tool_use","id":"toolu_2","name":"search_kb","input":{}}]},' +
    '{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"tide-gauges/2019-survey.pdf: recalibrated in March"},' +
    '{"type":"tool_result","tool_use_id":"toolu_2","cache_control":{"type":"ephemeral"}}]}],' +
    '"tools":[{"name":"search_kb","description":"Search the knowledge base.","input_schema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}],' +
    '"tool_choice":{"type":"auto"},"thinking":{"type":"adaptive","display":"summarized"},"output_config":{"effort":"high"},"stream":true}'
  assert.equal(anthropicBody(call), want)
  assert.equal(anthropicBody(call), want, 'the same request renders the same bytes, so the prefix caches')
  assert.equal(call.clientStream, false)

  // A model's output cap, from its error, is what the request is lowered to.
  const capped = toAnthropic({ model: 'claude-3-haiku-20240307', messages: [{ role: 'user', content: 'ping' }] })
  const q = {}
  assert.ok(relax(capped, 'max_tokens: 32000 > 4096, which is the maximum allowed number of output tokens for claude-3-haiku-20240307', q))
  assert.deepEqual([capped.req.max_tokens, q.maxTokens], [4096, 4096])
  assert.equal(relax(capped, 'messages: roles must alternate', q), false, 'an error that names nothing it can drop is the answer')
})

test('Test reaches Anthropic with the key in x-api-key, lists its models, and checks tool calling with thinking on', async () => {
  seen.length = 0
  const wrong = await j('POST', '/api/me/model-key/test', { key: 'sk-ant-api03-wrong', baseUrl, endpoint })
  assert.equal(wrong.body.status, 'auth')

  seen.length = 0
  const ok = await j('POST', '/api/me/model-key/test', { key: KEY, baseUrl, endpoint, model: 'claude-opus-5-5' })
  assert.deepEqual([ok.body.status, ok.body.models, ok.body.checked], ['ok', 2, 'models'])
  assert.equal(ok.body.toolCheck.result, 'calls', JSON.stringify(ok.body.toolCheck))
  assert.deepEqual(seen.map(r => `${r.method} ${r.url}`), ['GET /anthropic/v1/models?limit=1000', 'POST /anthropic/v1/messages'])
  for (const r of seen) {
    assert.equal(r.headers['x-api-key'], KEY)
    assert.equal(r.headers['anthropic-version'], '2023-06-01')
    assert.equal(r.headers.authorization, undefined, 'the key goes in x-api-key only')
  }
  const probe = seen[1].body
  assert.equal(probe.stream, true, 'the API is always streamed to')
  assert.equal(probe.max_tokens, 1024, 'the check\'s cap is raised to what thinking needs')
  assert.deepEqual(probe.thinking, { type: 'adaptive', display: 'summarized' })
  assert.deepEqual(probe.tool_choice, { type: 'auto' })
  assert.deepEqual(probe.tools.at(-1).cache_control, { type: 'ephemeral' }, 'with no system prompt the tools end the cached prefix')

  // A model that refuses thinking is asked again without it, and from then
  // on is asked without it.
  seen.length = 0
  const haiku = await j('POST', '/api/me/model-key/test', { key: KEY, baseUrl, endpoint, model: 'claude-haiku-4-5-20251001' })
  assert.equal(haiku.body.toolCheck.result, 'calls', JSON.stringify(haiku.body.toolCheck))
  assert.deepEqual(messagesSeen().map(r => r.body.thinking?.type ?? 'none'), ['adaptive', 'none'])
  seen.length = 0
  await j('POST', '/api/me/model-key/test', { key: KEY, baseUrl, endpoint, model: 'claude-haiku-4-5-20251001' })
  assert.deepEqual(messagesSeen().map(r => r.body.thinking?.type ?? 'none'), ['none'])
})

test('saved, chat runs its tool loop through Anthropic and sends each thinking block back with its turn', async () => {
  const saved = await j('POST', '/api/me/model-key', { key: KEY, baseUrl, endpoint, persist: true })
  assert.equal(saved.status, 200)
  assert.deepEqual(saved.body.endpoint, { auth: 'x-api-key', headers: [], models: [], query: '', protocol: 'anthropic' })
  assert.deepEqual(C.resolveUserCred(undefined), { key: KEY, baseUrl, endpoint })

  seen.length = 0
  const health = (await j('GET', '/api/ai/health')).body
  assert.deepEqual([health.status, health.models], ['ok', 2])
  const models = (await j('GET', '/api/chat/models?refresh=1')).body
  assert.deepEqual(models.models.map(m => m.id).sort(), ['claude-haiku-4-5-20251001', 'claude-opus-5-5'])
  assert.ok(seen.every(r => r.url === '/anthropic/v1/models?limit=1000'), seen.map(r => r.url).join(', '))

  seen.length = 0
  const chat = await app.inject({ method: 'POST', url: '/api/chat/stream', payload: { model: 'claude-opus-5-5', messages: [{ role: 'user', content: 'Which report covers the pump fault tree?' }] } })
  assert.match(chat.body, /The library has no report /)
  assert.match(chat.body, /on the pump fault tree\./)
  assert.ok(chat.body.includes(THOUGHT), 'the summarized thinking shows as the reply\'s reasoning')
  const followUp = messagesSeen().find(r => r.body.messages.some(m => m.content.some(b => b.type === 'tool_result')))
  assert.ok(followUp, messagesSeen().map(r => r.raw.slice(0, 300)).join('\n'))
  const turn = followUp.body.messages.find(m => m.role === 'assistant')
  assert.deepEqual(turn.content[0], { type: 'thinking', thinking: THOUGHT, signature: `${SIG}claude-opus-5-5` }, 'the thinking block goes back as it came, before the call')
  assert.deepEqual(turn.content.find(b => b.type === 'tool_use'), { type: 'tool_use', id: 'toolu_01A09q90qw90lq917835lq9', name: 'search_kb', input: { query: 'pump fault tree' } })
  assert.deepEqual(followUp.body.system.at(-1).cache_control, { type: 'ephemeral' }, 'the system prompt ends a cached prefix')
  assert.deepEqual(followUp.body.messages.at(-1).content.at(-1).cache_control, { type: 'ephemeral' }, 'and so does the conversation so far')
  assert.equal(followUp.body.messages.at(-1).content.at(-1).type, 'tool_result')
})

test('the OpenAI-compatible endpoint the Studio serves answers through Anthropic, streamed or not', async () => {
  const rag = await app.inject({ method: 'POST', url: '/v1/chat/completions', payload: { model: 'studio-rag/claude-opus-5-5', messages: [{ role: 'user', content: 'ping' }], stream: true } })
  assert.equal(rag.statusCode, 200)
  assert.match(rag.body, /"delta":\{"content":"po"\}/)
  assert.match(rag.body, /"delta":\{"content":"ng"\}/)
  assert.match(rag.body, /"finish_reason":"stop"/)
  assert.match(rag.body, /data: \[DONE\]/)

  seen.length = 0
  const whole = await app.inject({ method: 'POST', url: '/v1/chat/completions', payload: { model: 'studio-rag/claude-opus-5-5', messages: [{ role: 'user', content: 'ping' }] } })
  const full = whole.json()
  assert.equal(full.object, 'chat.completion')
  assert.deepEqual(full.choices[0].message, { role: 'assistant', content: 'pong', reasoning_content: THOUGHT, thinking_blocks: [{ type: 'thinking', thinking: THOUGHT, signature: `${SIG}claude-opus-5-5` }] })
  assert.equal(full.choices[0].finish_reason, 'stop')
  const later = messagesSeen()[0].body.messages.length > 1
  assert.equal(full.usage.prompt_tokens, later ? 24 + 310 + 1480 : 24 + 1480, 'input counts include what was written to and read from the cache')
  assert.equal(full.usage.prompt_tokens_details.cached_tokens, later ? 1480 : 0)
  assert.equal(full.usage.completion_tokens, 48)

  // A client that sends back a thinking block the API no longer accepts
  // gets its answer without the block.
  seen.length = 0
  const stale = await app.inject({ method: 'POST', url: '/v1/chat/completions', payload: { model: 'studio-rag/claude-opus-5-5', messages: [
    { role: 'user', content: 'When was the 2019 survey?' },
    { role: 'assistant', content: 'It was in March.', thinking_blocks: [STALE] },
    { role: 'user', content: 'ping' },
  ] } })
  assert.equal(stale.json().choices[0].message.content, 'pong')
  assert.deepEqual(messagesSeen().map(r => r.raw.includes(STALE.signature)), [true, false])

  seen.length = 0
  const agent = await app.inject({ method: 'POST', url: '/v1/chat/completions', payload: { model: 'studio-agent/claude-opus-5-5', messages: [{ role: 'user', content: 'Which report covers the pump fault tree?' }] } })
  assert.match(agent.json().choices[0].message.content, /The library has no report on the pump fault tree\./)
  const followUp = messagesSeen().find(r => r.body.messages.some(m => m.content.some(b => b.type === 'tool_result')))
  assert.equal(followUp.body.messages.find(m => m.role === 'assistant').content[0].signature, `${SIG}claude-opus-5-5`)
  await j('POST', '/api/me/model-key/clear', {})
})
