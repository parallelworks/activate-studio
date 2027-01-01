import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The chat page asks the window's size, and the session view's client takes
// the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})

import { forgetModels, setLibrary } from '../src/api'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { reloadAppConfig, useAppConfig } from '../src/config'
import { ChatView } from '../src/views/ChatView'
import { accessOf } from './accessFixtures'

// An open Studio chat while the listing's marks change (a provider goes
// down, comes back, another goes down): the picker says so at once, and the
// chat is not drawn again, so what is in its box, an open card, the place
// read to and a queued message stay as they were.

const CHAT = 'c0ffee00-0000-4000-8000-000000000002'
const now = new Date().toISOString()
let down: string[]
let opened = 0
// The model the chat's reply came from.
let chatModel: string
// The open chat, or none (a new one).
let chatId: string | null
// What each message sent asked for.
let streamed: { model?: string; messages?: { content?: unknown }[] }[]
// The first reply's stream, which ends when the test says.
let endFirst: (() => void) | null

beforeEach(() => {
  localStorage.clear(); sessionStorage.clear(); forgetEngines(); clearChatRecords(); forgetModels(); setLibrary('kb')
  down = []; opened = 0; chatModel = 'alpha/model-a'; chatId = CHAT; streamed = []; endFirst = null
  localStorage.setItem('studio.chat.lastModel', 'alpha/model-a')
  location.hash = `#chat=${CHAT}`
  Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const chat = { id: CHAT, title: 'hello alpha', createdAt: now, updatedAt: now }
    if (url.pathname === '/api/chat/stream') {
      const body = JSON.parse(String(init?.body ?? '{}'))
      streamed.push(body)
      const done = `event: done\ndata: ${JSON.stringify({ content: 'Answered.', finishReason: 'stop', model: body.model, messageId: `srv-${streamed.length}` })}\n\n`
      if (streamed.length > 1) return new Response(done, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      // The first reply runs until the test ends it, so a second message waits in the queue.
      const stream = new ReadableStream<Uint8Array>({
        start(c) {
          c.enqueue(new TextEncoder().encode('event: content\ndata: {"text":"Writing"}\n\n'))
          endFirst = () => { c.enqueue(new TextEncoder().encode(done)); c.close() }
        },
      })
      return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
    const model = (id: string) => down.includes(id)
      ? { id: `${id} [unavailable]`, name: `${id} [unavailable]`, provider: 'me', provider_type: 'openai', provider_name: 'me', callable: false, unavailable: true }
      : { id, name: id, provider: 'me', provider_type: 'openai', provider_name: 'me' }
    switch (url.pathname) {
      case '/api/config': return json({
        appName: 'Studio', kbLabel: 'Shared library', aiEnabled: true, accounts: true, signIn: false, user: { id: 'ada', username: 'ada' }, suggestedPrompts: [],
        libraries: [{ id: 'kb', label: 'Shared library', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: false } }],
      })
      case '/api/chat/models': return json({
        models: ['alpha/model-a', 'beta/model-b'].map(model),
        impaired: down.map(id => ({ id, locked: false, reason: 'the provider is down' })),
        unreachableSessions: [],
      })
      case '/api/chat/engine': return json({ setting: 'auto', default: 'studio', current: 'studio', pwcode: false, reason: null })
      case '/api/chat/conversations': return json(chatId ? [chat] : [])
      case `/api/chat/conversations/${CHAT}`: opened++; return json({ ...chat, messages: [
        { id: 'u1', role: 'user', content: 'hello alpha', createdAt: now },
        { id: 'a1', role: 'assistant', content: 'Hello from alpha.', model: chatModel, parentId: 'u1', createdAt: now },
      ] })
      case `/api/chat/conversations/${CHAT}/generating`: return json(null)
      case '/api/access': return json(accessOf())
      case '/api/me/model-key': return json({ authEnabled: false, single: true, verified: true, mode: 'stored' })
      case '/api/ai/health': return json({ ok: true, status: 'ok', models: 2, gatewayHost: '127.0.0.1:7791', message: null, lastCallFailure: null, checkedAt: now })
      case '/api/notices': return json({ notices: [], unread: 0 })
      case '/api/tags': return json({ tags: [] })
      case '/api/kb/tags': return json({ own: [], inherited: [], stored: 'files' })
      case '/api/extensions': return json({ personas: [] })
      default: return json({})
    }
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); location.hash = '' })

function Config() { useAppConfig(); return null }
const draw = async () => {
  render(<Config />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) })
  Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true })
  return render(<ChatView active />)
}
// The listing read again, as when the tab comes back into view.
const listAgain = async () => {
  await act(async () => { document.dispatchEvent(new Event('visibilitychange')); await new Promise(r => setTimeout(r, 300)) })
}
// What the picker lists, opened and closed again.
const pickerLists = async (): Promise<string> => {
  const button = screen.getAllByRole('combobox').find(b => b.tagName === 'BUTTON')!
  await act(async () => { fireEvent.click(button); await new Promise(r => setTimeout(r, 100)) })
  const text = document.body.textContent ?? ''
  await act(async () => { fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' }); await new Promise(r => setTimeout(r, 50)) })
  return text
}

describe('an open chat while the marks of the listed models change', () => {
  it('is not drawn again, and the picker says each mark at once', async () => {
    await draw()
    expect(await screen.findByText('Hello from alpha.', {}, { timeout: 5000 })).toBeInTheDocument()
    await listAgain()
    const box = screen.getByRole('textbox')
    const loads = opened

    // beta goes down: the first mark since the page opened
    down = ['beta/model-b']
    await listAgain()
    await waitFor(async () => expect(await pickerLists()).toMatch(/beta\/model-b \[unavailable\]/), { timeout: 3000 })
    // beta comes back
    down = []
    await listAgain()
    await waitFor(async () => expect(await pickerLists()).not.toMatch(/\[unavailable\]/), { timeout: 3000 })
    // the chat's own model goes down, then the other with it
    down = ['alpha/model-a']
    await listAgain()
    await waitFor(async () => expect(await pickerLists()).toMatch(/alpha\/model-a \[unavailable\]/), { timeout: 3000 })
    down = ['alpha/model-a', 'beta/model-b']
    await listAgain()
    await waitFor(async () => expect(await pickerLists()).toMatch(/beta\/model-b \[unavailable\]/), { timeout: 3000 })

    // the same box, and the chat was not read again for a mark
    expect(screen.getByRole('textbox')).toBe(box)
    expect(opened).toBe(loads)
  })
})

// What the picker's box shows, and the line said when the chat's model is not offered.
const inBox = () => screen.getAllByRole('combobox').filter(b => b.tagName === 'BUTTON').map(b => b.textContent ?? '').join(' | ')
const notOffered = () => screen.queryByText(/is not offered now|This chat goes on with/)
const type = async (words: string) => {
  const box = screen.getByRole('textbox') as HTMLTextAreaElement
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(box, words)
    box.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await act(async () => { box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true })); await new Promise(r => setTimeout(r, 50)) })
}

// A mark is not a model taken away: a chat on a marked model keeps it, the
// picker shows it with its mark, and a message, a queued one as well, is
// sent to it. Here the chat is on the second model of the list, so a model
// put in its place would show.
describe.each([
  ['no model kept in the browser', null],
  ['the other model kept in the browser', 'alpha/model-a'],
])('a chat on the second model while its own mark comes and goes, %s', (_, stored) => {
  beforeEach(() => {
    chatModel = 'beta/model-b'
    localStorage.removeItem('studio.chat.lastModel')
    if (stored) localStorage.setItem('aiChat.model', JSON.stringify(stored))
  })

  it('keeps its model, says nothing of one not offered, and sends to it', async () => {
    await draw()
    expect(await screen.findByText('Hello from alpha.', {}, { timeout: 5000 })).toBeInTheDocument()
    await listAgain()
    await waitFor(() => expect(inBox()).toMatch(/beta\/model-b/), { timeout: 3000 })

    // its own model marked
    down = ['beta/model-b']
    await listAgain()
    await waitFor(() => expect(inBox()).toMatch(/beta\/model-b \[unavailable\]/), { timeout: 3000 })
    await act(async () => { await new Promise(r => setTimeout(r, 200)) })
    expect(inBox()).not.toMatch(/alpha/)
    expect(notOffered()).toBeNull()

    // a message sent while it is marked goes to it; a second waits in the queue
    await type('one')
    await waitFor(() => expect(streamed.length).toBe(1), { timeout: 5000 })
    expect(streamed[0].model).toBe('beta/model-b')
    await type('two')

    // the mark goes
    down = []
    await listAgain()
    await waitFor(() => expect(inBox()).not.toMatch(/\[unavailable\]/), { timeout: 3000 })
    expect(inBox()).toMatch(/beta\/model-b/)
    expect(inBox()).not.toMatch(/alpha/)
    expect(notOffered()).toBeNull()

    // the queued message goes to it as well
    expect(streamed.length).toBe(1)
    await act(async () => { endFirst?.(); await new Promise(r => setTimeout(r, 50)) })
    await waitFor(() => expect(streamed.length).toBe(2), { timeout: 5000 })
    expect(streamed[1].model).toBe('beta/model-b')
    expect(JSON.stringify(streamed[1].messages?.at(-1))).toMatch(/two/)
  }, 30000)
})

describe('a model kept in the browser with a mark on it, from before', () => {
  it('is the model without the mark', async () => {
    chatId = null
    location.hash = ''
    localStorage.removeItem('studio.chat.lastModel')
    localStorage.setItem('aiChat.model', JSON.stringify('beta/model-b [unavailable]'))
    await draw()
    await waitFor(() => expect(inBox()).toMatch(/beta\/model-b/), { timeout: 5000 })
    expect(inBox()).not.toMatch(/alpha|\[unavailable\]/)
    expect(JSON.parse(localStorage.getItem('aiChat.model') ?? 'null')).toBe('beta/model-b')
  }, 30000)
})
