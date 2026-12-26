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
import { assistantClosed, LEAVE_IT_OUT } from '../src/assistantFolders'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { reloadAppConfig } from '../src/config'
import { forgetStarts, setStart } from '../src/pwcode/newChatStart'
import { saveScope } from '../src/scope'

// What the server says of the shared library while a message about it
// would be refused (foldergate.AssistantWhy).
const WHY = "The assistant does not read the shared library while it follows its folders' permissions (Preview). Search finds in it what you may open."
// Where it is the person's only library: every message is refused.
const ONLY = "The assistant is not available to you while the shared library, your only one, follows its folders' permissions (Preview). Search finds in it what you may open. To use the assistant, add a library of your own under Settings, Indexing, Libraries."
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
      const body = JSON.parse(String(init?.body ?? '{}')) as { userMessageId?: string; messages?: { role: string; content: string }[] }
      sent.push(body)
      const own = body.messages?.filter(m => m.role === 'user').at(-1)
      if (body.userMessageId && own) kept = [{ id: body.userMessageId, role: 'user', content: own.content, parentId: null, createdAt: now, unsent: true, refused: REFUSAL, error: REFUSAL }]
      return json({ error: REFUSAL, folderPermissions: true }, 403)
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
  location.hash = ''
  studio()
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

describe('the line before anything is typed', () => {
  it('says to someone with no other library that the assistant is not available, and how to have it, in place of the starters', async () => {
    await show()
    expect(screen.getByText(ONLY)).toBeTruthy()
    expect(screen.queryByText(SUBTITLE)).toBeNull()
    expect(starters()).toEqual([])
  })

  it('tells someone with other libraries to leave it out, and goes once it is left out', async () => {
    libraries = [lib('kb', { assistantWhy: WHY }), lib('mine')]
    await show()
    expect(screen.getByText(`${WHY} ${LEAVE_IT_OUT}`)).toBeTruthy()
    expect(starters()).toEqual([])
    await act(async () => { saveScope('chat', ['mine']); await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByText(WHY, { exact: false })).toBeNull()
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
    expect(screen.getByText(SUBTITLE)).toBeTruthy()
    expect(starters().length).toBeGreaterThan(0)
  })
})

describe('a message sent all the same', () => {
  it('is answered with the reason alone', async () => {
    await show()
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
    fireEvent.change(box, { target: { value: 'What files are here?' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent.length).toBe(1))
    await waitFor(() => expect(screen.getByText(REFUSAL)).toBeTruthy())
    expect(document.body.textContent).not.toContain('chat stream')
    expect(document.body.textContent).not.toContain('folderPermissions')
  })

  it('says the same, with its words once and Retry, when the chat is opened again', async () => {
    await show()
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
    fireEvent.change(box, { target: { value: 'What files are here?' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(screen.getByText(REFUSAL)).toBeTruthy())
    const now = () => ({ why: screen.getAllByText(REFUSAL).length, words: screen.getAllByText('What files are here?').length, retry: !!screen.queryByRole('button', { name: /Retry/ }) })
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

describe('assistantClosed', () => {
  const kb = lib('kb', { assistantWhy: WHY }), mine = lib('mine')
  it('follows the scope and a piko chat’s start', () => {
    expect(assistantClosed([kb], ['kb'])).toBe(WHY)
    expect(assistantClosed([kb, mine], 'all')).toBe(`${WHY} ${LEAVE_IT_OUT}`)
    expect(assistantClosed([kb, mine], ['mine'])).toBeNull()
    expect(assistantClosed([kb, mine], ['mine'], 'kb')).toBe(WHY)
    expect(assistantClosed([kb, mine], ['kb'], 'mine')).toBe(`${WHY} ${LEAVE_IT_OUT}`)
    expect(assistantClosed([lib('kb'), mine], 'all', 'kb')).toBeNull()
  })
})

// HELP says it where it says what closes: the administrator reads it
// before the press.
describe('HELP', () => {
  it('says someone with no other library cannot use the assistant at all', () => {
    const md = readFileSync('../docs/HELP.md', 'utf8')
    const closes = md.slice(md.indexOf('##### What closes while it is on'), md.indexOf('##### What each person sees'))
    expect(closes).toContain('Someone with no other library cannot use the assistant at all')
    expect(closes).toContain("the Studio's assistant answers in place of piko")
  })
})
