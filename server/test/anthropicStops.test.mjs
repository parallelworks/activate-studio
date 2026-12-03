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
