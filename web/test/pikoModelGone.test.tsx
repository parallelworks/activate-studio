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

import { FIXED_NOT_KNOWN, goneParts, goneWords, modelGone, modelGoneSaid, modelNamedIn } from '../src/pwcode/modelGone'
import { fixedLineOf, notServed, type EndpointModels } from '../src/pwcode/endpoints'
import { shownParts } from '../src/pwcode/turnFailure'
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

const FIXED_BY_HAND = "Its model list is fixed in piko's entry. To change it, run pw piko inference-servers remove stand, then pw piko inference-servers add stand --url http://127.0.0.1:7790/v1 --api-key-file /k/stand --model <model>"

describe('a model the endpoint does not serve', () => {
  it.each(GONE)('is told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(true)
    expect(modelNamedIn(text)).toBe('bed-coder')
  })
  it.each(KEPT)('is not told from %s', (_name, text) => {
    expect(modelGone(text, 'bed-coder')).toBe(false)
  })

  it('says it first, with the entry\'s line where its list is fixed, and keeps a wrong path in piko\'s words', () => {
    const vllm = GONE[0]![1]
    const ctx = { id: 'inference-server/stand/bed-coder' }
    expect(goneWords(vllm, ctx)).toEqual({ said: 'bed-coder is no longer served by stand. Pick another model under the message box, then send your message again.', fixed: '', model: 'bed-coder' })
    expect(goneWords(vllm, { ...ctx, fixed: '' })?.fixed).toBe('')
    expect(goneWords(vllm, { ...ctx, fixed: FIXED_BY_HAND })?.fixed).toBe(FIXED_BY_HAND)
    expect(goneWords(vllm, { ...ctx, fixed: FIXED_NOT_KNOWN })?.fixed).toBe('Its model list is fixed; change it where the endpoint was added.')
    expect(goneWords(KEPT[0]![1], ctx)).toBeUndefined()
    expect(goneWords(vllm, { id: 'org:openai/gpt-5' })).toBeUndefined()
    expect(goneWords(vllm, undefined)).toBeUndefined()
  })

  it('names the model the reply was on where another was picked since', () => {
    // The session is on other-coder now; the reply was on bed-coder.
    expect(goneWords(GONE[2]![1], { id: 'inference-server/stand/other-coder' })?.said).toBe(modelGoneSaid('bed-coder', 'stand'))
  })

  it('draws the card in those words, the line under it, and the endpoint\'s answer under Details as it came', () => {
    const text = GONE[1]![1]
    const owner = { name: 'stand', ours: false, gone: { id: 'inference-server/stand/bed-coder', fixed: '' } }
    expect(shownParts([{ kind: 'notice', text }, { kind: 'error', text }], owner)).toEqual([
      { kind: 'error', text: modelGoneSaid('bed-coder', 'stand') },
      { kind: 'notice', text: 'Details', detail: '```\n' + text + '\n```' },
    ])
    expect(shownParts([{ kind: 'error', text }], { ...owner, gone: { ...owner.gone, fixed: FIXED_BY_HAND } })).toEqual([
      { kind: 'error', text: modelGoneSaid('bed-coder', 'stand') },
      { kind: 'notice', text: FIXED_BY_HAND },
      { kind: 'notice', text: 'Details', detail: '```\n' + text + '\n```' },
    ])
    // An answer with a run of three backticks in it is fenced by more.
    expect(goneParts('a ``` b', { said: 's', fixed: '' }).at(-1)).toEqual({ kind: 'notice', text: 'Details', detail: '````\na ``` b\n````' })
    // Without the chat's model, piko's words stand.
    expect(shownParts([{ kind: 'error', text }], { name: 'stand', ours: false })).toEqual([{ kind: 'error', text }])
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
    expect(fixedLineOf(list({}), 'stand')).toBe('')
    expect(fixedLineOf(list({ entries: [{ endpoint: 'stand', fixed: FIXED_BY_HAND }] }), 'stand')).toBe(FIXED_BY_HAND)
    expect(fixedLineOf(list({ entries: [] }), 'stand')).toBeUndefined()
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
  const failed = (text: string): ChatMessage[] => [
    { id: 'u1', role: 'user', content: 'What is the pump margin?' } as ChatMessage,
    { id: 'r1', role: 'assistant', content: '', parts: [{ kind: 'error', text }] } as ChatMessage,
  ]
  const ctx = { id: 'inference-server/stand/bed-coder' }

  it('is for the last reply that failed so, with the message to send again', () => {
    expect(goneReplyOf(failed(GONE[0]![1]), ctx)).toEqual({ id: 'r1', model: 'bed-coder', entry: 'stand', retry: 'What is the pump margin?' })
    expect(goneReplyOf(failed(KEPT[0]![1]), ctx)).toBeUndefined()
    // The model picked since is a line of piko's after the error.
    const picked = failed(GONE[0]![1])
    picked[1] = { ...picked[1]!, parts: [...picked[1]!.parts!, { kind: 'notice', text: 'Model: inference-server/stand/other-coder' }] }
    expect(goneReplyOf(picked, { id: 'inference-server/stand/other-coder' })).toEqual({ id: 'r1', model: 'bed-coder', entry: 'stand', retry: 'What is the pump margin?' })
    expect(goneReplyOf([...failed(GONE[0]![1]), { id: 'r2', role: 'assistant', content: 'Hi', parts: [{ kind: 'text', text: 'Hi' }] } as ChatMessage], ctx)).toBeUndefined()
  })

  it('opens the box\'s picker, and once another model is picked sends the message again on it', async () => {
    const reply = goneReplyOf(failed(GONE[0]![1]), ctx)
    const opened = vi.fn()
    const sent: string[] = []
    const onRetry = async (t: string) => { sent.push(t); return true }
    const view = (current: string) => (
      <div>
        <ModelGoneNotice reply={reply} current={current} onRetry={onRetry} />
        <button type="button" data-testid="agents-model-chip" onClick={opened}>bed-coder</button>
      </div>
    )
    const { rerender } = render(view('inference-server/stand/bed-coder'))
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('bed-coder is no longer served by stand')
    expect(screen.queryByText('Open Settings, Accounts')).toBeNull()
    fireEvent.click(screen.getByText('Pick another model'))
    expect(opened).toHaveBeenCalledOnce()
    rerender(view('inference-server/stand/other-coder'))
    expect(screen.getByTestId('pwcode-model-gone').textContent).toContain('Send your message again on other-coder?')
    fireEvent.click(screen.getByText('Retry'))
    await waitFor(() => expect(sent).toEqual(['What is the pump margin?']))
    await waitFor(() => expect(screen.queryByTestId('pwcode-model-gone')).toBeNull())
  })

  it('goes where the Studio\'s own fixed list is changed, and Not now puts it away', () => {
    const reply = goneReplyOf(failed(GONE[0]![1]), ctx)
    render(<ModelGoneNotice reply={reply} current="inference-server/stand/bed-coder" ours />)
    fireEvent.click(screen.getByText('Open Settings, Accounts'))
    expect(location.hash).toContain('settings:accounts')
    fireEvent.click(screen.getByText('Not now'))
    expect(screen.queryByTestId('pwcode-model-gone')).toBeNull()
  })
})
