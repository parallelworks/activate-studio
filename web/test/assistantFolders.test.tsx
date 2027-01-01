import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads, and the chat
// page asks the window's size.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})

import { ChatView } from '../src/views/ChatView'
import { forgetModels } from '../src/api'
import { assistantClosed, LEAVE_IT_OUT, LEFT_OUT, noLibrary, sharedLeftOut } from '../src/assistantFolders'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { reloadAppConfig } from '../src/config'
import { forgetStarts, setStart } from '../src/pwcode/newChatStart'
import { saveScope } from '../src/scope'

// What the server says of the shared library while a message about it
// would be refused (foldergate.AssistantWhy).
const WHY = "The assistant does not read the shared library while it follows its folders' permissions (Preview). Search finds in it what you may open."
// Where it is the person's only library: the chat goes on without one.
const ONLY = "The assistant answers without a library while the shared library, your only one, follows its folders' permissions (Preview). Search finds in it what you may open. To have it read your files, add a library of your own under Settings, Indexing, Libraries."
const ANSWER = 'A general answer.'
const REFUSAL = "Not available while the shared library follows its folders' permissions (Preview): the assistant does not read it as you yet. An administrator can turn that off under Settings, Indexing, Libraries."
const STARTERS = ['What is in this knowledge base?', 'What tools can you use and what can I ask you to do?']
const SUBTITLE = /Pick a starter below/

const lib = (id: string, more: Record<string, unknown> = {}) => ({
  id, label: id === 'kb' ? 'Team files' : 'My files', primary: id === 'kb', writable: true, pinned: id === 'kb', source: true,
  caps: { index: true, fullText: true, vectors: false }, ...more,
})
let libraries: ReturnType<typeof lib>[]
let sent: { library?: unknown; pwcodeLibrary?: unknown }[]
/** The chat's messages as the Studio keeps them: a message the gate
 *  refused is kept as not sent, with the refusal (chat keepGateRefused),
 *  and read with it as its error (conversations.WithUnanswered). */
let kept: Record<string, unknown>[]

function studio() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : null
    const url = new URL(req ? req.url : String(input), 'http://studio.example')
    const path = url.pathname
    const method = (req?.method ?? init?.method ?? 'GET').toUpperCase()
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const now = new Date().toISOString()
    if (path === '/api/config') return json({ loaded: true, aiEnabled: true, features: {}, libraries, suggestedPrompts: STARTERS, user: { id: 'bob', username: 'bob' } })
    if (path === '/api/chat/models') return json({ models: [{ id: 'm', object: 'model', name: 'm', provider: 'p', provider_type: 'local', provider_name: 'local' }], unreachableSessions: [] })
    if (path === '/api/chat/engine') return json({ setting: 'auto', default: 'studio', current: 'studio', answered: false, pwcode: false, reason: null, model: 'm', lastModel: '' })
    if (path === '/api/chat/conversations' && method === 'GET') return json([])
    if (path === '/api/chat/conversations' && method === 'POST') return json({ id: '11111111-0000-4000-8000-000000000000', title: 'New', createdAt: now, updatedAt: now, isOwner: true })
    if (/^\/api\/chat\/conversations\/[^/]+$/.test(path)) return json({ id: path.split('/').pop(), title: 'New', messages: kept, activeBranchId: null, isOwner: true, canCollaborate: true, createdAt: now, updatedAt: now })
    if (path === '/api/chat/stream') {
      // A message about the shared library alone is refused, and stays in
      // its chat as not sent; any other goes on without it (server-go
      // foldergate KeepsOthers).
      const body = JSON.parse(String(init?.body ?? '{}')) as { library?: unknown; userMessageId?: string; messages?: { role: string; content: string }[] }
      sent.push(body)
      if (body.library === 'kb') {
        const own = body.messages?.filter(m => m.role === 'user').at(-1)
        if (body.userMessageId && own) kept = [{ id: body.userMessageId, role: 'user', content: own.content, parentId: null, createdAt: now, unsent: true, refused: REFUSAL, error: REFUSAL }]
        return json({ error: REFUSAL, folderPermissions: true }, 403)
      }
      return new Response(`event: content\ndata: ${JSON.stringify({ text: ANSWER })}\n\nevent: done\ndata: {"finishReason":"stop"}\n\n`, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
    if (path.startsWith('/api/tags')) return json({ tags: [] })
    if (path === '/api/me/model-key') return json({ authEnabled: false })
    if (path === '/api/extensions') return json({ personas: [] })
    return json({})
  }))
}

// The page keeps the configuration it read last: read again for this test.
const show = async () => {
  render(<ChatView />)
  await waitFor(() => expect(screen.getByRole('heading', { level: 1 })).toBeTruthy(), { timeout: 5000 })
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 150)) })
}
const starters = () => STARTERS.filter(s => screen.queryByRole('button', { name: s }))

beforeEach(() => {
  libraries = [lib('kb', { assistantWhy: ONLY })]
  sent = []
  kept = []
  localStorage.clear(); forgetEngines(); forgetModels(); clearChatRecords(); forgetStarts()
  saveScope('chat', 'all')
  location.hash = ''
  studio()
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

const send = async (text: string) => {
  const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
  fireEvent.change(box, { target: { value: text } })
  fireEvent.keyDown(box, { key: 'Enter' })
}
const scopeButton = () => document.querySelector('[data-testid="chat-scope"]')

describe('the line before anything is typed', () => {
  it('says to someone with no other library that the assistant answers without one, and how to have it read their files, and the Scope says No library', async () => {
    await show()
    expect(screen.getByText(ONLY)).toBeTruthy()
    expect(screen.queryByText(SUBTITLE)).toBeNull()
    expect(starters()).toEqual([])
    expect(scopeButton()?.textContent).toBe('Searches no library')
  })

  it('says the shared library is left out of all libraries, with the starters', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    await show()
    expect(screen.getByText(LEFT_OUT)).toBeTruthy()
    expect(starters().length).toBeGreaterThan(0)
    expect(screen.queryByText(WHY, { exact: false })).toBeNull()
  })

  it('tells someone who chose the shared library alone to leave it out, and goes once it is left out', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    saveScope('chat', ['kb'])
    await show()
    expect(screen.getByText(`${WHY} ${LEAVE_IT_OUT}`)).toBeTruthy()
    expect(starters()).toEqual([])
    await act(async () => { saveScope('chat', ['mine']); await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByText(WHY, { exact: false })).toBeNull()
    expect(screen.queryByText(LEFT_OUT)).toBeNull()
    expect(screen.getByText(SUBTITLE)).toBeTruthy()
    expect(starters().length).toBeGreaterThan(0)
  })

  it('is said for a piko chat started in the shared library, whatever the scope', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    saveScope('chat', ['mine'])
    setStart(null, { folder: '/srv/lib/docs', library: { id: 'kb', path: 'docs', machineName: 'box' } })
    await show()
    expect(screen.getByText(WHY)).toBeTruthy()
    expect(starters()).toEqual([])
  })

  it('is not there with the setting off, and the starters are', async () => {
    libraries = [lib('kb'), lib('mine')]
    await show()
    expect(screen.queryByText(WHY, { exact: false })).toBeNull()
    expect(screen.queryByText(LEFT_OUT)).toBeNull()
    expect(screen.getByText(SUBTITLE)).toBeTruthy()
    expect(starters().length).toBeGreaterThan(0)
    expect(scopeButton()?.textContent).not.toContain('no library')
  })
})

describe('a message', () => {
  it('from someone with no other library goes on, naming no library', async () => {
    await show()
    await send('What is a good name for a cat?')
    await waitFor(() => expect(sent.length).toBe(1))
    expect(sent[0].library ?? undefined).toBeUndefined()
    await waitFor(() => expect(screen.getByText(ANSWER)).toBeTruthy())
  })

  it('in all libraries goes on, and the chat says over the thread that the shared library is left out', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    await show()
    await send('What is in my notes?')
    await waitFor(() => expect(sent.length).toBe(1))
    expect(sent[0].library).toBe('all')
    await waitFor(() => expect(screen.getByText(ANSWER)).toBeTruthy())
    expect(document.querySelector('.shared-left-out')?.textContent).toBe(LEFT_OUT)
  })

  it('about the shared library alone is answered with the reason alone', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    saveScope('chat', ['kb'])
    await show()
    await send('What files are here?')
    await waitFor(() => expect(sent.length).toBe(1))
    expect(sent[0].library).toBe('kb')
    await waitFor(() => expect(screen.getByText(REFUSAL)).toBeTruthy())
    expect(document.body.textContent).not.toContain('chat stream')
    expect(document.body.textContent).not.toContain('folderPermissions')
  })

  it('says the same, with its words once and Retry, when the chat is opened again', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    saveScope('chat', ['kb'])
    await show()
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
    fireEvent.change(box, { target: { value: 'What files are here?' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(screen.getByText(REFUSAL)).toBeTruthy())
    const now = () => ({ why: screen.getAllByText(REFUSAL).length, words: screen.getAllByText('What files are here?', { ignore: '.chat-head *' }).length, retry: !!screen.queryByRole('button', { name: /Retry/ }) })
    const before = now()
    expect(before).toEqual({ why: 1, words: 1, retry: true })
    // The page reloaded on the chat.
    const id = location.hash
    cleanup(); clearChatRecords(); forgetEngines(); forgetModels()
    location.hash = id
    render(<ChatView />)
    await waitFor(() => expect(screen.getByText(REFUSAL)).toBeTruthy(), { timeout: 5000 })
    expect(now()).toEqual(before)
  })
})

describe('assistantClosed, noLibrary and sharedLeftOut', () => {
  const kb = lib('kb', { assistantWhy: WHY }), mine = lib('mine'), only = lib('kb', { assistantWhy: ONLY })
  it('refuse only what is about the shared library alone', () => {
    expect(assistantClosed([only], ['kb'])).toBeNull()
    expect(assistantClosed([kb, mine], 'all')).toBeNull()
    expect(assistantClosed([kb, mine], ['kb', 'mine'])).toBeNull()
    expect(assistantClosed([kb, mine], ['kb'])).toBe(`${WHY} ${LEAVE_IT_OUT}`)
    expect(assistantClosed([kb, mine], ['mine'])).toBeNull()
    expect(assistantClosed([kb, mine], ['mine'], 'kb')).toBe(WHY)
    expect(assistantClosed([kb, mine], ['kb'], 'mine')).toBe(`${WHY} ${LEAVE_IT_OUT}`)
    expect(assistantClosed([lib('kb'), mine], 'all', 'kb')).toBeNull()
  })
  it('say no library where the shared one is the only one, and left out where it is among others', () => {
    expect(noLibrary([only])).toBe(ONLY)
    expect(noLibrary([kb, mine])).toBeNull()
    expect(noLibrary([lib('kb')])).toBeNull()
    expect(sharedLeftOut([kb, mine], 'all')).toBe(LEFT_OUT)
    expect(sharedLeftOut([kb, mine, lib('two')], ['kb', 'two'])).toBe(LEFT_OUT)
    expect(sharedLeftOut([kb, mine], ['mine'])).toBeNull()
    expect(sharedLeftOut([kb, mine], ['kb'])).toBeNull()
    expect(sharedLeftOut([only], ['kb'])).toBeNull()
    expect(sharedLeftOut([lib('kb'), mine], 'all')).toBeNull()
  })
})

// HELP says it where it says what closes: the administrator reads it
// before the press.
describe('HELP', () => {
  it('says the assistant goes on with the shared library left out', () => {
    const md = readFileSync('../docs/HELP.md', 'utf8')
    const closes = md.slice(md.indexOf('### What closes while it is on'), md.indexOf('### What each person sees'))
    expect(closes).toContain('The assistant and piko go on with the shared library left out')
    expect(closes).toContain('with no other library they answer without one, the chat **Searches no library**, and piko works in your own folder')
    expect(closes).toContain('Each tool call on the shared library is refused by itself')
    expect(closes).not.toContain('cannot use the assistant')
  })
})
