import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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

import { toast } from '@parallelworks/ui'
import { ChatView } from '../src/views/ChatView'
import { createStudioAdapter } from '../src/adapter'
import { CHAT_GONE, chatRequestError } from '../src/chatGone'
import { forgetModels } from '../src/api'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { reloadAppConfig } from '../src/config'
import { forgetStarts } from '../src/pwcode/newChatStart'
import { saveScope } from '../src/scope'

// The chat the page has open, deleted on the Studio since, and the new chat
// the Studio keeps the message in (server-go chat/gonekept.go).
const OLD = '22222222-0000-4000-8000-000000000001'
const NEW = '33333333-0000-4000-8000-000000000002'
const SAID = 'This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.'
const WHY = 'Not sent: the chat this was written in is no longer on the Studio, so it is kept here, without the earlier messages.'

let gone: boolean
let kept: Record<string, unknown>[]
let sends: number
let bodies: Record<string, unknown>[]

function studio() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : null
    const url = new URL(req ? req.url : String(input), 'http://studio.example')
    const path = url.pathname
    const method = (req?.method ?? init?.method ?? 'GET').toUpperCase()
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const now = new Date().toISOString()
    const summary = (id: string, title: string) => ({ id, title, createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true })
    if (path === '/api/config') return json({ loaded: true, aiEnabled: true, authEnabled: true, features: {}, libraries: [], suggestedPrompts: [], user: { id: 'ada', username: 'ada' } })
    if (path === '/api/chat/models') return json({ models: [{ id: 'm', object: 'model', name: 'm', provider: 'p', provider_type: 'local', provider_name: 'local' }], unreachableSessions: [] })
    // A Studio whose new chats are piko's, where piko has no model for the
    // person: the old chat and the new one are the Studio assistant's.
    if (path === '/api/chat/engine') {
      const id = url.searchParams.get('conversation')
      const answered = id === OLD || (id === NEW && gone)
      return json({ setting: 'pwcode', default: 'pwcode', current: answered ? 'studio' : 'pwcode', answered, pwcode: true, reason: null, model: '', lastModel: '' })
    }
    if (path === '/api/chat/pwcode/model') return json({ needed: true })
    if (path === '/api/chat/conversations' && method === 'GET') return json(gone ? (kept.length ? [summary(NEW, 'Kept')] : []) : [summary(OLD, 'Old chat')])
    if (path === `/api/chat/conversations/${OLD}`) {
      return gone ? json({ error: 'conversation not found' }, 404)
        : json({ id: OLD, title: 'Old chat', messages: [{ id: 'e1', role: 'user', content: 'EARLIER-QUESTION', parentId: null, createdAt: now }, { id: 'e2', role: 'assistant', content: 'EARLIER-ANSWER', parentId: 'e1', createdAt: now }], activeBranchId: 'e2', isOwner: true, canCollaborate: true, createdAt: now, updatedAt: now })
    }
    // No reply is being written in either.
    if (path.endsWith('/generating')) return json(null)
    if (path === `/api/chat/conversations/${NEW}`) return json({ id: NEW, title: 'Kept', messages: kept, activeBranchId: null, isOwner: true, canCollaborate: true, createdAt: now, updatedAt: now })
    if (path === '/api/chat/stream') {
      // Deleted in another tab: the message is kept in a new chat.
      const body = JSON.parse(String(init?.body ?? '{}')) as { conversationId?: string; userMessageId?: string; messages?: { role: string; content: string }[] }
      sends++
      bodies.push(body)
      // Retry in the new chat: answered.
      if (body.conversationId === NEW) return new Response('event: content\ndata: {"text":"THE-ANSWER"}\n\nevent: done\ndata: {"finishReason":"stop","model":"m"}\n\n', { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      gone = true
      const own = body.messages?.filter(m => m.role === 'user').at(-1)
      kept = [{ id: body.userMessageId, role: 'user', content: own?.content, parentId: null, createdAt: now, unsent: true, refused: WHY, error: WHY }]
      return json({ error: SAID, keptIn: NEW }, 404)
    }
    if (path.startsWith('/api/tags')) return json({ tags: [] })
    if (path === '/api/me/model-key') return json({ authEnabled: false })
    if (path === '/api/extensions') return json({ personas: [] })
    return json({})
  }))
}

const show = async () => {
  render(<ChatView />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 150)) })
  await waitFor(() => expect(screen.getByText('EARLIER-ANSWER')).toBeTruthy(), { timeout: 5000 })
}

const send = async (text: string) => {
  const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
  fireEvent.change(box, { target: { value: text } })
  fireEvent.keyDown(box, { key: 'Enter' })
}

beforeEach(() => {
  gone = false
  kept = []
  sends = 0
  bodies = []
  localStorage.clear(); forgetEngines(); forgetModels(); clearChatRecords(); forgetStarts()
  saveScope('chat', 'all')
  location.hash = `#chat=${OLD}`
  studio()
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

describe('a message to a chat the Studio no longer has', () => {
  it('opens the new chat it was kept in, says so, and shows the message there as not sent, without the earlier messages', async () => {
    const info = vi.spyOn(toast, 'info')
    await show()
    await send('where is the budget?')
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`))
    expect(sends).toBe(1)
    await waitFor(() => expect(screen.getByText('where is the budget?')).toBeTruthy())
    await waitFor(() => expect(screen.getAllByText(WHY, { exact: false }).length).toBeGreaterThan(0))
    expect(info).toHaveBeenCalledWith(SAID)
    expect(document.body.textContent).not.toContain('EARLIER')
    expect(document.body.textContent).not.toContain('chat stream')
    expect(document.body.textContent).not.toContain('keptIn')
    // It says what answered the chat it was sent to, which the new chat
    // takes as its choice.
    expect(bodies[0]).toMatchObject({ conversationId: OLD, chatEngine: 'studio', model: 'm' })
  })

  it('Retry in the new chat sends, answered as the chat it was sent to, with nothing chosen first', async () => {
    const error = vi.spyOn(toast, 'error')
    await show()
    await send('where is the budget?')
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`))
    await waitFor(() => expect(screen.getByText('where is the budget?')).toBeTruthy())
    // As long as a person takes to press it: a piko chat with no model
    // would be held by then, and its Retry send nothing.
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    const retry = await waitFor(() => screen.getAllByRole('button', { name: /^Retry$/ })[0])
    fireEvent.click(retry)
    await waitFor(() => expect(bodies.length).toBe(2))
    expect(bodies[1]).toMatchObject({ conversationId: NEW, model: 'm' })
    expect(error).not.toHaveBeenCalledWith('Select a model first')
    await waitFor(() => expect(screen.getByText('THE-ANSWER')).toBeTruthy())
  })
})

describe('a chat the Studio does not have', () => {
  it('opened at its address, says it is no longer on the Studio, not the raw answer', async () => {
    gone = true
    const error = vi.spyOn(toast, 'error')
    render(<ChatView />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 150)) })
    await waitFor(() => expect(error).toHaveBeenCalledWith(CHAT_GONE))
    for (const [said] of error.mock.calls) expect(String(said)).not.toContain('conversation not found')
    expect(document.body.textContent).not.toContain('conversation not found')
  })

  it('renamed or read from a list from before says the same', async () => {
    gone = true
    const adapter = createStudioAdapter()
    const error = vi.spyOn(toast, 'error')
    const listed = vi.fn()
    window.addEventListener('ade:chats-changed', listed)
    // Rename ends, so its dialog closes, having said so; the list is read
    // again.
    await expect(adapter.conversations.rename(OLD, 'new name')).resolves.toBeUndefined()
    window.removeEventListener('ade:chats-changed', listed)
    expect(error).toHaveBeenCalledWith(CHAT_GONE)
    expect(listed).toHaveBeenCalled()
    await expect(adapter.conversations.get(OLD)).rejects.toThrow(new Error(CHAT_GONE))
  })

  for (const action of ['Rename', 'Download'] as const) {
    it(`${action} from the list once it is gone: it says so, closes, and the chat leaves the list`, async () => {
      const error = vi.spyOn(toast, 'error')
      await show()
      const rows = () => [...document.querySelectorAll('li')].filter(li => /Old chat|new name/.test(li.textContent ?? ''))
      await waitFor(() => expect(rows().length).toBeGreaterThan(0))
      gone = true
      fireEvent.contextMenu(rows()[0])
      fireEvent.click(await screen.findByRole('menuitem', { name: new RegExp(`^${action}`) }))
      if (action === 'Rename') {
        const dialog = await screen.findByRole('dialog')
        fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'new name' } })
        fireEvent.click(within(dialog).getByRole('button', { name: 'Rename' }))
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      }
      await waitFor(() => expect(error).toHaveBeenCalledWith(CHAT_GONE))
      await waitFor(() => expect(rows()).toEqual([]))
      for (const [said] of error.mock.calls) expect(String(said)).not.toContain('conversation not found')
    })
  }

  it('any other refusal reads as before', () => {
    expect(chatRequestError(404, '{"error":"no such message"}').message).toBe('404 {"error":"no such message"}')
    expect(chatRequestError(403, '{"error":"conversation not found"}').message).toBe('403 {"error":"conversation not found"}')
    expect(chatRequestError(404, '404 page not found').message).toBe('404 404 page not found')
  })
})
