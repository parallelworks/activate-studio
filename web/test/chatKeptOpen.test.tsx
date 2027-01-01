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
import { pwClient } from '../src/pwcode/api'
import { showSessionOf } from '../src/pwcode/sessionChat'
import { KEPT_IN_EVENT } from '../src/chatGone'
import { readDraft } from '@parallelworks/ui/ai'
import { carryTypedOnMove } from '../src/chat/carryKept'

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
/** A reply in the new chat that the test lets end; none answers at once. */
let reply: { release: () => void } | null
let holdReply: boolean
/** How long the deleted chat's stream takes to answer (ms). */
let slow: number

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
      if (body.conversationId === NEW && holdReply) {
        const enc = new TextEncoder()
        return new Response(new ReadableStream({
          start(c) {
            c.enqueue(enc.encode('event: content\ndata: {"text":"PARTIAL-ANSWER"}\n\n'))
            reply = { release: () => { c.enqueue(enc.encode('event: done\ndata: {"finishReason":"stop","model":"m"}\n\n')); c.close() } }
          },
        }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      }
      if (body.conversationId === NEW) return new Response('event: content\ndata: {"text":"THE-ANSWER"}\n\nevent: done\ndata: {"finishReason":"stop","model":"m"}\n\n', { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      if (slow) await new Promise(r => setTimeout(r, slow))
      gone = true
      const own = body.messages?.filter(m => m.role === 'user').at(-1)
      kept = [{ id: body.userMessageId, role: 'user', content: own?.content, parentId: null, createdAt: now, unsent: true, refused: WHY, error: WHY }]
      return json({ error: SAID, keptIn: NEW }, 404)
    }
    if (path === '/api/code/machines/studio/sessions/s-old/messages') {
      // Read, not cloned: a browser gives a sent request's body once.
      const body = JSON.parse(await (req as Request).text()) as { text: string }
      await new Promise(r => setTimeout(r, 300))
      gone = true
      kept = [...kept, keptOf(body.text)]
      return json({ title: 'Not Found', status: 404, detail: SAID, error: SAID, keptIn: NEW }, 404)
    }
    if (path.startsWith('/api/tags')) return json({ tags: [] })
    if (path === '/api/me/model-key') return json({ authEnabled: false })
    if (path === '/api/extensions') return json({ personas: [] })
    return json({})
  }))
}

const keptOf = (text: string) => ({ id: `k-${text}`, role: 'user', content: text, parentId: null, createdAt: new Date().toISOString(), unsent: true, refused: WHY, error: WHY })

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
  reply = null
  holdReply = false
  slow = 0
  localStorage.clear(); forgetEngines(); forgetModels(); clearChatRecords(); forgetStarts()
  saveScope('chat', 'all')
  location.hash = `#chat=${OLD}`
  studio()
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

/** The new chat, open, holding what was kept so far. */
const openNew = async (texts: string[]) => {
  gone = true
  kept = texts.map(keptOf)
  location.hash = `#chat=${NEW}`
  render(<ChatView />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 150)) })
  await waitFor(() => expect(screen.getByText(texts[0])).toBeTruthy(), { timeout: 5000 })
}
/** Another message kept in it, as the page is told of one of its own. */
const keptMore = async (text: string) => {
  kept = [...kept, keptOf(text)]
  await act(async () => {
    window.dispatchEvent(new CustomEvent(KEPT_IN_EVENT, { detail: { from: OLD, to: NEW, said: SAID } }))
    await new Promise(r => setTimeout(r, 300))
  })
}
/** The words, in the order the page shows them. */
const inOrder = (texts: string[]) => {
  const all = document.body.textContent ?? ''
  const at = texts.map(t => all.indexOf(t))
  expect(at.every(i => i >= 0)).toBe(true)
  expect([...at].sort((a, b) => a - b)).toEqual(at)
}
const retries = () => screen.queryAllByRole('button', { name: /^Retry$/ })

describe('messages kept in a new chat that is open', () => {
  it('four sent from the session view on a slow answer: the open chat shows each as it is kept, not sent, in order', async () => {
    await show()
    const stop = showSessionOf(OLD, 'studio', 's-old')
    const four = ['first of four', 'second of four', 'third of four', 'fourth of four']
    for (const text of four) {
      await act(async () => {
        await pwClient.POST('/api/code/machines/{machine}/sessions/{id}/messages' as never, { params: { path: { machine: 'studio', id: 's-old' } }, body: { text, sendId: `snd-${text}` } } as never)
        await new Promise(r => setTimeout(r, 100))
      })
    }
    stop()
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`))
    await waitFor(() => expect(screen.getByText('fourth of four')).toBeTruthy(), { timeout: 4000 })
    inOrder(four)
    await waitFor(() => expect(retries().length).toBe(4))
    expect(screen.getAllByText(WHY, { exact: false }).length).toBeGreaterThanOrEqual(4)
  })

  it('what is typed in its box stays', async () => {
    await openNew(['one kept'])
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
    fireEvent.change(box, { target: { value: 'half typed' } })
    await keptMore('two kept')
    await waitFor(() => expect(screen.getByText('two kept')).toBeTruthy())
    expect(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!.value).toBe('half typed')
  })

  it('a reply running in it goes on, and the kept one shows once it ends', async () => {
    holdReply = true
    await openNew(['one kept'])
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    fireEvent.click(retries()[0])
    await waitFor(() => expect(screen.getByText('PARTIAL-ANSWER')).toBeTruthy())
    await keptMore('two kept')
    expect(screen.getByText('PARTIAL-ANSWER')).toBeTruthy()
    expect(screen.queryByText('two kept')).toBeNull()
    // The reply ends; the chat holds it, and the one kept meanwhile.
    kept = [{ ...keptOf('one kept'), unsent: false, refused: undefined, error: undefined }, { id: 'a1', role: 'assistant', content: 'PARTIAL-ANSWER', parentId: 'k-one kept', createdAt: new Date().toISOString() }, keptOf('two kept')]
    await act(async () => { reply!.release(); await new Promise(r => setTimeout(r, 400)) })
    await waitFor(() => expect(screen.getByText('two kept')).toBeTruthy())
    expect(screen.getByText('PARTIAL-ANSWER')).toBeTruthy()
    expect(bodies.filter(b => b.conversationId === NEW).length).toBe(1)
  })

  it('Retry on one sends it once, and those after it stay', async () => {
    await openNew(['one kept'])
    await keptMore('two kept')
    await keptMore('three kept')
    await waitFor(() => expect(retries().length).toBe(3))
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    fireEvent.click(retries()[1])
    await waitFor(() => expect(bodies.length).toBe(1))
    await act(async () => { await new Promise(r => setTimeout(r, 400)) })
    expect(bodies.length).toBe(1)
    const sentWords = (bodies[0].messages as { role: string; content: string }[]).filter(m => m.role === 'user').at(-1)?.content
    expect(sentWords).toBe('two kept')
    expect(screen.getByText('three kept')).toBeTruthy()
    expect(retries().length).toBeGreaterThanOrEqual(2)
  })

  // Typed in the deleted chat's box while its message was on its way: as the
  // page moves to the new chat, the words come along to its empty box, and
  // are not the old chat's draft any more; the kept message is not in it.
  it('what is typed in the old chat\'s box as the page moves comes along to the new chat\'s empty box', async () => {
    slow = 600
    await show()
    await send('the kept words')
    await act(async () => { await new Promise(r => setTimeout(r, 150)) })
    fireEvent.change(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!, { target: { value: 'typed meanwhile' } })
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`), { timeout: 4000 })
    await waitFor(() => expect(screen.getByText('the kept words')).toBeTruthy(), { timeout: 4000 })
    await act(async () => { await new Promise(r => setTimeout(r, 400)) })
    expect(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!.value).toBe('typed meanwhile')
    expect(readDraft(OLD)).toBe('')
  })

  it('the new chat\'s box has the focus where the old one had it, so keys typed next go there', async () => {
    slow = 600
    await show()
    await send('the kept words')
    document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!.focus()
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`), { timeout: 4000 })
    await waitFor(() => expect(screen.getByText('the kept words')).toBeTruthy(), { timeout: 4000 })
    await act(async () => { await new Promise(r => setTimeout(r, 600)) })
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!
    expect(document.activeElement).toBe(box)
  })

  it('where the person was elsewhere on the page, the focus stays there', async () => {
    slow = 600
    await show()
    await send('the kept words')
    const elsewhere = document.createElement('button')
    document.body.append(elsewhere)
    elsewhere.focus()
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`), { timeout: 4000 })
    await act(async () => { await new Promise(r => setTimeout(r, 600)) })
    expect(document.activeElement).toBe(elsewhere)
    elsewhere.remove()
  })

  it('where the new chat\'s box holds words already, they stay, and what was typed stays the old chat\'s', async () => {
    slow = 600
    localStorage.setItem(`aiChatDraft:${NEW}`, JSON.stringify({ text: 'already there', savedAt: Date.now() }))
    await show()
    await send('the kept words')
    await act(async () => { await new Promise(r => setTimeout(r, 150)) })
    fireEvent.change(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!, { target: { value: 'typed meanwhile' } })
    await waitFor(() => expect(location.hash).toBe(`#chat=${NEW}`), { timeout: 4000 })
    await waitFor(() => expect(screen.getByText('the kept words')).toBeTruthy(), { timeout: 4000 })
    await act(async () => { await new Promise(r => setTimeout(r, 400)) })
    expect(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!.value).toBe('already there')
    expect(readDraft(OLD)).toBe('typed meanwhile')
  })
})

describe('what is typed in a deleted chat\'s box, as the page moves to the new chat', () => {
  const draft = (key: string, text: string) => localStorage.setItem(`aiChatDraft:${key}`, JSON.stringify({ text, savedAt: Date.now() }))

  it('is taken from its piko session view\'s box, less the kept words put back in front of it', () => {
    draft('agents:s-old', 'the kept words\n\ntyped meanwhile')
    carryTypedOnMove({ from: OLD, to: NEW, said: SAID, text: 'the kept words' }, 's-old')
    expect(readDraft(NEW)).toBe('typed meanwhile')
    expect(readDraft('agents:s-old')).toBe('')
  })

  it('is nothing where the box holds only the kept words', () => {
    draft('agents:s-old', 'the kept words')
    carryTypedOnMove({ from: OLD, to: NEW, said: SAID, text: 'the kept words' }, 's-old')
    expect(readDraft(NEW)).toBe('')
    expect(readDraft('agents:s-old')).toBe('')
  })

  it('stays in the old box where the new box cannot be written', () => {
    draft('agents:s-old', 'typed meanwhile')
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('full', 'QuotaExceededError') })
    try {
      carryTypedOnMove({ from: OLD, to: NEW, said: SAID, text: 'the kept words' }, 's-old')
    } finally { setItem.mockRestore() }
    expect(readDraft('agents:s-old')).toBe('typed meanwhile')
    expect(readDraft(NEW)).toBe('')
  })

  it('stays in the old box where it is over what a box keeps', () => {
    const long = 'x'.repeat(10_001)
    localStorage.setItem('aiChatDraft:agents:s-old', long)
    carryTypedOnMove({ from: OLD, to: NEW, said: SAID }, 's-old')
    expect(readDraft('agents:s-old')).toBe(long)
    expect(readDraft(NEW)).toBe('')
  })

  it('is nothing from a move to another chat than the one it was sent from', () => {
    draft(OLD, 'typed meanwhile')
    carryTypedOnMove({ to: NEW, said: SAID })
    expect(readDraft(NEW)).toBe('')
    expect(readDraft(OLD)).toBe('typed meanwhile')
  })
})
