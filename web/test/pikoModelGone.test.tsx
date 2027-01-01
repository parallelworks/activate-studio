import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'

vi.mock('@parallelworks/ui/ai', async importOriginal => ({
  ...await importOriginal<typeof import('@parallelworks/ui/ai')>(),
  useChat: () => ({
    models: [{ id: 'org:openai/gpt-5', name: 'GPT-5', provider: 'org:openai', provider_type: 'openai', provider_name: 'openai' }],
    providerIssues: [], refreshModels: () => {}, isLoadingModels: false, modelsError: null, currentUser: { username: 'ada' },
  }),
}))

import { FIXED_NOT_KNOWN, FIXED_OURS, fixedLine, type GoneContext, goneParts, goneWords, modelGone, modelGoneSaid, modelNamedIn, replyModelsOf } from '../src/pwcode/modelGone'
import { fixedOf, notServed, type EndpointModels } from '../src/pwcode/endpoints'
import { shownMessages, shownParts } from '../src/pwcode/turnFailure'
import { forgetPutAway, goneReplyOf, ModelGoneNotice } from '../src/pwcode/ModelGoneNotice'
import { AgentModelControls } from '../src/code/AgentModelControls'
import { PwCodeWords } from '../src/pwcode/PWCodeSession'

/** piko's error for a reply whose model call the endpoint answered with
 *  status and body, as pw v8.6.0 writes it. */
const pikoSaid = (status: string, body: string) => `stream error: API error ${status}: ${body}`

// The answers of the servers piko is used with, read from their source
// (25 December 2026), as server-go pikoinstall's test has them.
const GONE: [string, string][] = [
  ['vLLM before v0.10.1', pikoSaid('404 Not Found', '{"object": "error", "message": "The model `bed-coder` does not exist.", "type": "NotFoundError", "param": null, "code": 404}')],
  ['vLLM', pikoSaid('404 Not Found', '{"error": {"message": "The model `bed-coder` does not exist. Valid aliases: other-coder.", "type": "NotFoundError", "param": "model", "code": 404}}')],
  ['Ollama', pikoSaid('404 Not Found', `{"error": {"message": "model 'bed-coder' not found", "type": "not_found_error", "param": null, "code": null}}`)],
  ['llama.cpp router', pikoSaid('400 Bad Request', `{"error": {"code": 400, "message": "model 'bed-coder' not found", "type": "invalid_request_error"}}`)],
  ['LiteLLM', pikoSaid('400 Bad Request', '{"error": {"message": "/chat/completions: Invalid model name passed in model=bed-coder. Call `/v1/models` to view available models for your key.", "type": "invalid_request_error", "param": null, "code": "400", "provider_specific_fields": {"error": "x"}}}')],
  ['OpenAI', pikoSaid('404 Not Found', '{"error": {"message": "The model `bed-coder` does not exist or you do not have access to it.", "type": "invalid_request_error", "param": null, "code": "model_not_found"}}')],
]
const KEPT: [string, string][] = [
  ['vLLM or LiteLLM, a wrong path', pikoSaid('404 Not Found', '{"detail":"Not Found"}')],
  ['Ollama, a wrong path', pikoSaid('404 Not Found', '404 page not found')],
  ['llama.cpp, a wrong path', pikoSaid('404 Not Found', '{"error":{"message":"File Not Found","type":"not_found_error","code":404}}')],
  ['llama.cpp, no model named', pikoSaid('400 Bad Request', '{"error": {"code": 400, "message": "model name is missing from the request", "type": "invalid_request_error"}}')],
  ['a 400 naming the model for another reason', pikoSaid('400 Bad Request', '{"error": {"message": "bed-coder does not take tools", "code": "400"}}')],
  ['a 500 naming the model', pikoSaid('500 Internal Server Error', '{"error": {"message": "The model `bed-coder` does not exist."}}')],
  ['the endpoint not reached', 'stream error: dial tcp 127.0.0.1:7790: connect: connection refused'],
]

const RUN = "Its model list is fixed in piko's entry. To change it, run pw piko inference-servers remove stand, then pw piko inference-servers add stand --url http://127.0.0.1:7790/v1"
const BY_HAND = { name: 'stand', add: 'pw piko inference-servers add stand --url http://127.0.0.1:7790/v1 --api-key-file /k/stand', models: ['bed-coder', 'big'] }

/** What the page knows: the reply was on bed-coder of stand. */
const ON_STAND: GoneContext = { reply: 'inference-server/stand/bed-coder' }

/** piko's error for a reply whose endpoint answered 404 or 502 with a body
 *  it reads: the message with piko's advice after it, no status and no
 *  JSON (piko 0.9.0 in pw v8.3.0 to piko 0.17.0 in pw v8.6.0). Recorded
 *  from the real pw v8.6.0 against vLLM's, Ollama's and OpenAI's answers. */
const pikoRewrote = (message: string) => `${message}. Fix the connection, or pick another model with \`/model\``
const REWROTE_GONE: [string, string][] = [
  ['vLLM since v0.10.1', pikoRewrote('The model `bed-coder` does not exist.')],
  ['Ollama', pikoRewrote("model 'bed-coder' not found")],
  ['OpenAI', pikoRewrote('The model `bed-coder` does not exist or you do not have access to it.')],
  ['Ollama before 0.4', pikoRewrote('model "bed-coder" not found, try pulling it first')],
  ['llama.cpp router, a 400 piko passes alone', "model 'bed-coder' not found"],
  ['LiteLLM, a 400 piko passes alone', '/chat/completions: Invalid model name passed in model=bed-coder. Call `/v1/models` to view available models for your key.'],
  ['a compaction on the model', 'compaction failed: The model `bed-coder` does not exist.'],
]
const REWROTE_KEPT: [string, string][] = [
  ['a wrong path', pikoRewrote('Not Found')],
  ['another model', pikoRewrote("model 'bed-coder-2' not found")],
  ['a longer name', pikoRewrote('The model `bed-coder.v2` does not exist.')],
  ['a model not named', pikoRewrote('model not found')],
  ['the model named for another reason', pikoRewrote('The model `bed-coder` is still loading')],
  ['a gateway that cannot reach the server', pikoRewrote('Connection error.')],
  ['a wrong key', 'Inference server epa rejected its credential. Update its locally saved configuration on the session host with `pw piko inference-servers auth epa`, or update its configured environment variable or token file.'],
  ['a full context', "This model's maximum context length is 4096 tokens. However, you requested 5000 tokens (4000 in the messages, 1000 in the completion). Please reduce the length of the messages or completion."],
  ['the endpoint not reached', "piko couldn't reach 127.0.0.1:7793. Check the network connection and try again."],
  ['a busy model', 'The model bed-coder is overloaded; try again later.'],
]

describe('a model the endpoint does not serve, as piko rewrites its answer', () => {
  it.each(REWROTE_GONE)('is told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(true)
    expect(modelNamedIn(text)).toBe('bed-coder')
  })
  it.each(REWROTE_KEPT)('is not told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(false)
  })
  it('draws the card, and under Details the endpoint\'s own words without piko\'s advice', () => {
    const text = REWROTE_GONE[0]![1]
    const parts = shownParts([{ kind: 'error', text }], { name: 'stand', ours: false, gone: () => ON_STAND })
    expect(parts).toEqual([
      { kind: 'error', text: modelGoneSaid('bed-coder', 'stand') },
      { kind: 'notice', text: 'Details', detail: '```\nThe model `bed-coder` does not exist.\n```' },
    ])
    expect(JSON.stringify(parts)).not.toMatch(/\/model|\.\./)
    // A wrong path keeps piko's words.
    expect(shownParts([{ kind: 'error', text: REWROTE_KEPT[0]![1] }], { name: 'stand', ours: false, gone: () => ON_STAND })).toEqual([{ kind: 'error', text: REWROTE_KEPT[0]![1] }])
  })
})

describe('a model the endpoint does not serve', () => {
  it.each(GONE)('is told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(true)
    expect(modelNamedIn(text)).toBe('bed-coder')
  })
  it.each(KEPT)('is not told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(false)
  })

  it('says it first by the reply\'s own model and entry, and keeps a wrong path in piko\'s words', () => {
    const vllm = GONE[0]![1]
    expect(goneWords(vllm, ON_STAND)).toEqual({ said: 'bed-coder is no longer served by stand. Pick another model under the message box, then send your message again.', fixed: '', model: 'bed-coder', entry: 'stand' })
    expect(goneWords(KEPT[0]![1], ON_STAND)).toBeUndefined()
    // A reply on a model of no endpoint is not this.
    expect(goneWords(vllm, { reply: 'org:openai/gpt-5' })).toBeUndefined()
    expect(goneWords(vllm, undefined)).toBeUndefined()
  })

  it('names the reply\'s own entry whatever is picked since, and no entry where the reply\'s model is not known', () => {
    // Picked since: another model on another entry, the same model on
    // another entry, a platform model. The reply was on stand/bed-coder.
    for (const now of ['inference-server/second/other', 'inference-server/second/bed-coder', 'org:openai/gpt-5']) {
      expect(goneWords(GONE[2]![1], { ...ON_STAND, now })?.said).toBe(modelGoneSaid('bed-coder', 'stand'))
    }
    // Not known: the model the answer names, its endpoint unnamed.
    expect(goneWords(GONE[2]![1], { reply: '', now: 'inference-server/second/other' })?.said).toBe('bed-coder is no longer served by its endpoint. Pick another model under the message box, then send your message again.')
    expect(goneWords(GONE[2]![1], { reply: '', now: 'inference-server/second/other', fixed: BY_HAND })?.fixed).toBe('')
  })

  it('takes each reply\'s model from the chat\'s record, by the message it answers', () => {
    const record = [
      { id: 'u1', role: 'user', content: 'a', pikoMessage: 'msg_1' },
      { id: 'pwc-1', role: 'assistant', content: 'x', parentId: 'u1', model: 'piko · inference-server/stand/bed-coder' },
      { id: 'u2', role: 'user', content: 'b', pikoMessage: 'msg_2' },
      { id: 'pwc-2', role: 'assistant', content: 'y', parentId: 'u2', model: 'piko · inference-server/second/other' },
      { id: 'u3', role: 'user', content: 'c' },
      { id: 'n1', role: 'assistant', content: 'note', parentId: 'u3', model: 'Studio' },
    ]
    expect([...replyModelsOf(record)]).toEqual([['a:msg_1', 'inference-server/stand/bed-coder'], ['a:msg_2', 'inference-server/second/other']])
  })

  it('draws an older reply further up by its own model, after a platform model was picked and the chat opened again', () => {
    const on: Record<string, string> = { 'a:msg_1': 'inference-server/stand/bed-coder', 'a:msg_2': 'inference-server/second/other' }
    const gone = (id: string): GoneContext | undefined => (on[id] ? { reply: on[id]!, now: 'org:openai/gpt-5' } : undefined)
    const other = pikoSaid('404 Not Found', `{"error": {"message": "model 'other' not found", "type": "not_found_error"}}`)
    const list = [
      { id: 'u:msg_1', role: 'user', content: 'a' },
      { id: 'a:msg_1', role: 'assistant', content: '', parts: [{ kind: 'error', text: GONE[2]![1] }] },
      { id: 'u:msg_2', role: 'user', content: 'b' },
      { id: 'a:msg_2', role: 'assistant', content: '', parts: [{ kind: 'error', text: other }] },
    ] as ChatMessage[]
    const drawn = shownMessages(list, { name: '', ours: false, gone })
    expect(drawn[1]!.parts![0]).toEqual({ kind: 'error', text: modelGoneSaid('bed-coder', 'stand') })
    expect(drawn[3]!.parts![0]).toEqual({ kind: 'error', text: modelGoneSaid('other', 'second') })
  })

  it('draws the card in those words, the line under it, and the endpoint\'s answer under Details as it came', () => {
    const text = GONE[1]![1]
    const owner = (ctx: GoneContext) => ({ name: 'stand', ours: false, gone: () => ctx })
    expect(shownParts([{ kind: 'notice', text }, { kind: 'error', text }], owner(ON_STAND))).toEqual([
      { kind: 'error', text: modelGoneSaid('bed-coder', 'stand') },
      { kind: 'notice', text: 'Details', detail: '```\n' + text + '\n```' },
    ])
    expect(shownParts([{ kind: 'error', text }], owner({ ...ON_STAND, fixed: BY_HAND }))).toEqual([
      { kind: 'error', text: modelGoneSaid('bed-coder', 'stand') },
      { kind: 'notice', text: `${RUN} --api-key-file /k/stand --model big --model <model> (one --model for each model to add).` },
      { kind: 'notice', text: 'Details', detail: '```\n' + text + '\n```' },
    ])
    // An answer with a run of three backticks in it is fenced by more.
    expect(goneParts('a ``` b', { said: 's', fixed: '' }).at(-1)).toEqual({ kind: 'notice', text: 'Details', detail: '````\na ``` b\n````' })
    // Without the page knowing anything of the reply's model, piko's words stand.
    expect(shownParts([{ kind: 'error', text }], { name: 'stand', ours: false })).toEqual([{ kind: 'error', text }])
  })
})

describe('the second line of a fixed list', () => {
  it('keeps the other models and says where the key is kept, never the key', () => {
    expect(fixedLine(undefined, 'bed-coder')).toBe('')
    expect(fixedLine({ ours: true }, 'bed-coder')).toBe(FIXED_OURS)
    expect(fixedLine({ notKnown: true }, 'bed-coder')).toBe(FIXED_NOT_KNOWN)
    expect(fixedLine({ name: 'stand' }, 'bed-coder')).toBe(FIXED_NOT_KNOWN)
    expect(fixedLine({ ...BY_HAND, models: ['bed-coder', 'big', 'small'] }, 'bed-coder')).toBe(`${RUN} --api-key-file /k/stand --model big --model small --model <model> (one --model for each model to add).`)
    // A key in the OS credential store: piko's remove takes it away, and
    // its add asks for it again.
    expect(fixedLine({ name: 'stand', add: 'pw piko inference-servers add stand --url http://127.0.0.1:7790/v1 --api-key', models: ['bed-coder'], asks: true }, 'bed-coder'))
      .toBe(`${RUN} --api-key --model <model> (one --model for each model to add). piko asks for its key again as it adds it: have the key at hand before the remove.`)
  })
})

describe('the box', () => {
  const list = (over: Partial<EndpointModels>): EndpointModels => ({
    models: [{ id: 'inference-server/stand/other-coder', model: 'other-coder', endpoint: 'stand', host: '127.0.0.1:7790' }],
    failed: [], entries: [{ endpoint: 'stand', read: true }], ...over,
  })
  it('marks an endpoint model its endpoint\'s list, read just now, does not have', () => {
    expect(notServed(list({}), 'inference-server/stand/bed-coder')).toBe(true)
    expect(notServed(list({}), 'inference-server/stand/other-coder')).toBe(false)
    // Not read (failed, empty, or fixed): nothing is said.
    expect(notServed(list({ entries: [{ endpoint: 'stand' }] }), 'inference-server/stand/bed-coder')).toBe(false)
    expect(notServed(list({ entries: [] }), 'inference-server/stand/bed-coder')).toBe(false)
    expect(notServed(list({}), 'org:openai/gpt-5')).toBe(false)
    expect(fixedOf(list({}), 'stand')).toBeUndefined()
    expect(fixedOf(list({ entries: [{ endpoint: 'stand', fixed: BY_HAND }] }), 'stand')).toEqual(BY_HAND)
  })

  it('shows the mark after the model\'s name in the chip, and none once it is listed again', async () => {
    const api = {
      useClaudeModels: () => ({ data: [], error: undefined, isLoading: false, mutate: async () => undefined }),
      useAntigravityModels: () => ({ data: undefined, error: undefined, isLoading: false, mutate: async () => undefined }),
    } as unknown as Parameters<typeof AgentModelControls>[0]['api']
    const setting = (value: string | null) => ({ value, onChange: () => {}, disabled: false })
    const chip = (endpoints: EndpointModels) => (
      <PwCodeWords><AgentModelControls api={api} machine="m1" claudeReady={false} canStart model={setting('inference-server/stand/bed-coder')}
        allocation={setting(null)} account={undefined} panel={null} onPanelChange={() => {}} endpoints={endpoints} onEndpoint /></PwCodeWords>
    )
    const { rerender } = render(chip(list({})))
    const c = await screen.findByTestId('agents-model-chip')
    expect(c.textContent).toContain('· not offered now')
    expect(c.getAttribute('data-gone')).toBe('true')
    rerender(chip(list({ models: [...list({}).models, { id: 'inference-server/stand/bed-coder', model: 'bed-coder', endpoint: 'stand', host: '127.0.0.1:7790' }] })))
    await waitFor(() => expect(screen.getByTestId('agents-model-chip').textContent).not.toContain('not offered'))
  })
})

describe('the notice over the message box', () => {
  afterEach(() => { forgetPutAway() })
  const failed = (text: string, more: Partial<ChatMessage> = {}): ChatMessage[] => [
    { id: 'u1', role: 'user', content: 'What is the pump margin?', ...more } as ChatMessage,
    { id: 'r1', role: 'assistant', content: '', parts: [{ kind: 'error', text }] } as ChatMessage,
  ]
  const gone = () => ON_STAND
  const reply = { id: 'r1', model: 'bed-coder', entry: 'stand', retry: 'What is the pump margin?', more: false }

  it('is for the last reply that failed so, with the message to send again', () => {
    expect(goneReplyOf(failed(GONE[0]![1]), gone)).toEqual(reply)
    expect(goneReplyOf(failed(KEPT[0]![1]), gone)).toBeUndefined()
    // The model picked since is a line of piko's after the error.
    const picked = failed(GONE[0]![1])
    picked[1] = { ...picked[1]!, parts: [...picked[1]!.parts!, { kind: 'notice', text: 'Model: inference-server/second/bed-coder' }] }
    expect(goneReplyOf(picked, () => ({ ...ON_STAND, now: 'inference-server/second/bed-coder' }))).toEqual(reply)
    expect(goneReplyOf([...failed(GONE[0]![1]), { id: 'r2', role: 'assistant', content: 'Hi', parts: [{ kind: 'text', text: 'Hi' }] } as ChatMessage], gone)).toBeUndefined()
    // A message with a picture: more than words.
    expect(goneReplyOf(failed(GONE[0]![1], { attachments: [{ id: 'a', name: 'p.png' }] as ChatMessage['attachments'] }), gone)?.more).toBe(true)
  })

  const view = (props: Partial<Parameters<typeof ModelGoneNotice>[0]>, opened = () => {}) => (
    <div>
      <ModelGoneNotice reply={reply} current="inference-server/stand/bed-coder" {...props} />
      <button type="button" data-testid="agents-model-chip" onClick={opened}>bed-coder</button>
    </div>
  )

  it('says what to do, opens the box\'s picker, and once another model is picked sends the message again on it', async () => {
    const opened = vi.fn()
    const sent: string[] = []
    const onRetry = async (t: string) => { sent.push(t); return true }
    const { rerender } = render(view({ onRetry }, opened))
    // The card says the model is not served; the notice, what to do.
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('Pick another model to go on')
    expect(screen.getByTestId('pwcode-model-gone').textContent).not.toContain('no longer served')
    expect(screen.queryByText('Open Settings, Accounts')).toBeNull()
    fireEvent.click(screen.getByText('Pick another model'))
    expect(opened).toHaveBeenCalledOnce()
    rerender(view({ onRetry, current: 'inference-server/stand/other-coder' }, opened))
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('Send your message again on other-coder?')
    fireEvent.click(screen.getByText('Retry'))
    await waitFor(() => expect(sent).toEqual(['What is the pump margin?']))
    await waitFor(() => expect(screen.queryByTestId('pwcode-model-gone')).toBeNull())
  })

  it('counts the same model on another endpoint, or a platform model, as picked', () => {
    const onRetry = async () => true
    const { rerender } = render(view({ onRetry, current: 'inference-server/second/bed-coder' }))
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('Send your message again on bed-coder?')
    expect(screen.getByText('Retry')).toBeTruthy()
    rerender(view({ onRetry, current: 'org:openai/gpt-5' }))
    expect(screen.getByText('Retry')).toBeTruthy()
  })

  it('offers no Retry for a message with pictures or files, and says to send it again', () => {
    render(view({ reply: { ...reply, more: true }, onRetry: async () => true, current: 'inference-server/stand/other-coder' }))
    expect(screen.queryByText('Retry')).toBeNull()
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('Send your message again on other-coder, with its pictures and files.')
  })

  it('goes where the Studio\'s own fixed list is changed, and Not now puts it away', () => {
    render(<ModelGoneNotice reply={reply} current="inference-server/stand/bed-coder" ours />)
    fireEvent.click(screen.getByText('Open Settings, Accounts'))
    expect(location.hash).toContain('settings:accounts')
    fireEvent.click(screen.getByText('Not now'))
    expect(screen.queryByTestId('pwcode-model-gone')).toBeNull()
  })
})
