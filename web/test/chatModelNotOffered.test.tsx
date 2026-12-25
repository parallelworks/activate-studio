import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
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

// A Studio chat answered by bed-coder on the person's endpoint, opened again
// once the endpoint offers other-writer alone (its address changed): the
// chat goes on with other-writer, and says so once.

const CHAT = 'c0ffee00-0000-4000-8000-000000000001'
const LINE = 'bed-coder is not offered now. This chat goes on with other-writer.'
const now = new Date().toISOString()
let offered: string[]
let unreachable: unknown[] = []
let partial: string | undefined
let quiet: string[] = []
let lastModel = 'bed-coder'
let streamed: unknown[] = []

beforeEach(() => {
  localStorage.clear(); sessionStorage.clear(); forgetEngines(); clearChatRecords(); forgetModels(); setLibrary('kb')
  offered = ['other-writer']; unreachable = []; partial = undefined; quiet = []; lastModel = 'bed-coder'; streamed = []
  location.hash = `#chat=${CHAT}`
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const chat = { id: CHAT, title: 'hello bed-coder', createdAt: now, updatedAt: now }
    if (url.pathname === '/api/chat/stream') { streamed.push(JSON.parse(String(init?.body ?? '{}'))); return new Response('event: done\ndata: {}\n\n', { status: 200, headers: { 'Content-Type': 'text/event-stream' } }) }
    switch (url.pathname) {
      case '/api/config': return json({
        appName: 'Studio', kbLabel: 'Shared library', aiEnabled: true, accounts: true, signIn: false, user: { id: 'ada', username: 'ada' }, suggestedPrompts: [],
        libraries: [{ id: 'kb', label: 'Shared library', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: false } }],
      })
      case '/api/chat/models': return json({
        models: [...offered.map(id => ({ id, name: id, provider: 'me', provider_type: 'openai', provider_name: 'me' })),
          ...quiet.map(id => ({ id, name: id, provider: 'me', provider_type: 'openai', provider_name: 'me', callable: false, notAnswering: true }))],
        unreachableSessions: unreachable, ...(partial ? { partial } : {}),
      })
      case '/api/chat/engine': return json({ setting: 'auto', default: 'studio', current: 'studio', pwcode: false, reason: null })
      case '/api/chat/conversations': return json([chat])
      case `/api/chat/conversations/${CHAT}`: return json({ ...chat, messages: [
        { id: 'u1', role: 'user', content: 'hello bed-coder', createdAt: now },
        { id: 'a1', role: 'assistant', content: "Hello from the bed's model.", model: lastModel, parentId: 'u1', createdAt: now },
      ] })
      case `/api/chat/conversations/${CHAT}/generating`: return json(null)
      case '/api/access': return json(accessOf())
      case '/api/me/model-key': return json({ authEnabled: false, single: true, verified: true, mode: 'stored' })
      case '/api/ai/health': return json({ ok: true, status: 'ok', models: offered.length, gatewayHost: '127.0.0.1:7791', message: null, lastCallFailure: null, checkedAt: now })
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

describe("a Studio chat whose last reply's model is not offered now", () => {
  it('says once, over the thread, that it goes on with the model in its box', async () => {
    await draw()
    expect(await screen.findByText("Hello from the bed's model.", {}, { timeout: 5000 })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByText(LINE)).toBeInTheDocument(), { timeout: 5000 })
    expect(screen.getAllByText(LINE)).toHaveLength(1)
  })

  it('says nothing where that model is still offered', async () => {
    offered = ['other-writer', 'bed-coder']
    await draw()
    expect(await screen.findByText("Hello from the bed's model.", {}, { timeout: 5000 })).toBeInTheDocument()
    await act(async () => { await new Promise(r => setTimeout(r, 300)) })
    expect(screen.queryByText(/is not offered now/)).toBeNull()
  })

  it('says the model is not answering where the list could not be read in full', async () => {
    partial = 'The endpoint did not answer.'
    await draw()
    expect(await screen.findByText("Hello from the bed's model.", {}, { timeout: 5000 })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByText(/is not answering now\. This chat goes on with /)).toBeInTheDocument(), { timeout: 5000 })
    expect(screen.getAllByText(/is not answering now\. This chat goes on with /)).toHaveLength(1)
    expect(screen.queryByText(/is not offered now/)).toBeNull()
  })

  it("says the model is not answering where its session is not answering", async () => {
    lastModel = 'session:ada:lab/coder'; unreachable = [{ owner: 'ada', name: 'lab' }]
    await draw()
    expect(await screen.findByText("Hello from the bed's model.", {}, { timeout: 5000 })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByText(/is not answering now\. This chat goes on with /)).toBeInTheDocument(), { timeout: 5000 })
    expect(screen.queryByText(/is not offered now/)).toBeNull()
  })

  it('keeps a model kept as not answering in its box, says so in the picker, and sends to it', async () => {
    quiet = ['bed-coder']
    await draw()
    expect(await screen.findByText("Hello from the bed's model.", {}, { timeout: 5000 })).toBeInTheDocument()
    await act(async () => { await new Promise(r => setTimeout(r, 300)) })
    expect(screen.queryByText(/is not offered now|This chat goes on with/)).toBeNull()
    await waitFor(() => expect(screen.getAllByText(/bed-coder · not answering now/).length).toBeGreaterThan(0), { timeout: 5000 })
    const box = screen.getByRole('textbox') as HTMLTextAreaElement
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!
      set.call(box, 'still there?')
      box.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await act(async () => { box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true })) })
    await waitFor(() => expect(streamed.length).toBe(1), { timeout: 5000 })
    expect((streamed[0] as { model?: string }).model).toBe('bed-coder')
  })
})
