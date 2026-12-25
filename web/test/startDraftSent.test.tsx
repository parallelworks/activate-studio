import { afterEach, describe, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'
import { forgetSentStartDraft } from '../src/chat/startDraft'

const NOT_TAKEN = 'event: error\ndata: {"message":"piko does not answer for you on this Studio\'s machine now.","kind":"pwcode"}\n\n'

/** The Studio: a chat is made, and its messages' stream says what `stream`
 *  gives, or the request goes nowhere. */
function studio(stream: string | 'unreached') {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input instanceof Request ? input.url : input)
    const method = (input instanceof Request ? input.method : init?.method) ?? 'GET'
    if (url.endsWith('/api/chat/conversations') && method === 'POST') return new Response(JSON.stringify({ id: 'n1', title: 'first' }), { status: 200 })
    if (url.endsWith('/api/chat/stream')) {
      if (stream === 'unreached') throw new TypeError('Failed to fetch')
      return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
    return new Response('{}', { status: 200 })
  }))
}

/** What ui's ChatInput does with a message that failed, sent from the start
 *  screen: its words go back in the start screen's stored draft. */
const putBack = (text: string) => localStorage.setItem('aiChatDraft:new', JSON.stringify({ text, savedAt: Date.now() }))
const startDraft = () => (JSON.parse(localStorage.getItem('aiChatDraft:new') ?? 'null') as { text: string } | null)?.text ?? null

/** A new chat made from the start screen, and its first message sent. */
async function first(text: string) {
  const adapter = createStudioAdapter()
  await adapter.conversations.create('first')
  await adapter.streamCompletion({ model: 'm', messages: [{ role: 'user', content: text }], conversationId: 'n1' } as never, { onContent: () => {} } as never).catch(() => {})
}

afterEach(() => { localStorage.clear(); vi.unstubAllGlobals() })

describe("a new chat's first message that failed", () => {
  it('kept by the chat it made, is no draft of the next New chat', async () => {
    studio(NOT_TAKEN)
    await first('lost alpha')
    putBack('lost alpha')
    forgetSentStartDraft()
    expect(startDraft()).toBeNull()
  })

  it('is forgotten by itself once the chat had it, also where nothing opens a New chat', async () => {
    studio(NOT_TAKEN)
    await first('lost alpha')
    putBack('lost alpha')
    await new Promise(r => setTimeout(r, 1200))
    expect(startDraft()).toBeNull()
  })

  it('that reached no chat stays in the start screen, as before', async () => {
    studio('unreached')
    await first('lost alpha')
    putBack('lost alpha')
    forgetSentStartDraft()
    expect(startDraft()).toBe('lost alpha')
  })

  it('a later message of a chat is none of the start screen', async () => {
    studio(NOT_TAKEN)
    const adapter = createStudioAdapter()
    await adapter.streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'in a chat' }], conversationId: 'c9' } as never, { onContent: () => {} } as never).catch(() => {})
    putBack('in a chat')
    forgetSentStartDraft()
    expect(startDraft()).toBe('in a chat')
  })

  it('kept by its chat, is no draft of the start screen after a restart either', () => {
    localStorage.setItem('studioSentFromStart', JSON.stringify([{ text: 'lost alpha', at: Date.now() }]))
    putBack('lost alpha')
    forgetSentStartDraft()
    expect(startDraft()).toBeNull()
  })

  it('leaves a draft with other words', () => {
    localStorage.setItem('studioSentFromStart', JSON.stringify([{ text: 'lost alpha', at: Date.now() }]))
    putBack('something else')
    forgetSentStartDraft()
    expect(startDraft()).toBe('something else')
  })
})
