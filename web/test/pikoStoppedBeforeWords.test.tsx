import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// A piko turn stopped before piko's first word: piko keeps nothing of it,
// and its view drops the message; the chat keeps it with "Stopped.". The
// session's view shows it once, with a quiet "Stopped.", in the window
// that stopped it, in another window of the chat, and opened again, and
// the message does not come back into the box.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const now = new Date().toISOString()
const MODEL = 'inference-server/stand/bed-coder'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
let sid = 's0'
const listedOf = () => ({ machineId: 'studio', id: sid, name: 'notes', status: 'idle', workspace: '/w', model: MODEL, createdAt: now, updatedAt: now, messageCount: 2 })
const HISTORY = [
  { kind: 'user', text: 'What is in notes.txt?', messageId: 'm1', turnId: 't1' },
  { kind: 'assistant', text: 'It says hello.', replyId: 'm1', turnId: 't1' },
  { kind: 'turn_end', turnId: 't1', turnEnd: { durationMs: 1000, endedAt: now } },
]
const idle = () => ({
  id: sid, machineId: 'studio', workspace: '/w', model: MODEL, status: 'idle', turnId: undefined as string | undefined,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 2, lastSeq: 3, history: [...HISTORY] as Record<string, unknown>[],
})
let detail = idle()

const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more })
const PIKO = `piko · ${MODEL}`
const FIRST = [msg('u1', 'user', 'What is in notes.txt?', null, { pikoMessage: 'm1' }), msg('pwc-1', 'assistant', 'It says hello.', 'u1', { model: PIKO })]
/** The chat's record of a turn stopped before piko's first word. */
const stoppedTurn = (text: string, id = 'u2', pikoMessage = 'm2') => [msg(id, 'user', text, 'pwc-1', { pikoMessage }), msg(`pwc-${id}`, 'assistant', 'Stopped.', id, { model: PIKO, finishReason: 'stop' })]
let record: unknown[]
let sent: string[]
/** What piko answers a send. */
let answer: Record<string, unknown>
/** The chat's record cannot be read. */
let recordDown = false

const feeds: FakeSocket[] = []
class FakeSocket extends EventTarget {
  static readonly CONNECTING = 0; static readonly OPEN = 1; static readonly CLOSING = 2; static readonly CLOSED = 3
  readyState = 0
  url: string
  onopen: ((e: Event) => void) | null = null
  onclose: ((e: Event) => void) | null = null
  onmessage: ((e: Event) => void) | null = null
  onerror: ((e: Event) => void) | null = null
  constructor(url: string) {
    super()
    this.url = url
    feeds.push(this)
    setTimeout(() => { if (this.readyState === 0) { this.readyState = 1; this.fire(new Event('open')) } }, 5)
  }
  private fire(e: Event) {
    this.dispatchEvent(e)
    const h = (this as unknown as Record<string, ((e: Event) => void) | null>)[`on${e.type}`]
    h?.call(this, e)
  }
  say(ev: Record<string, unknown>) { this.fire(new MessageEvent('message', { data: JSON.stringify(ev) })) }
  send() {}
  close() { if (this.readyState === 3) return; this.readyState = 3; this.fire(Object.assign(new Event('close'), { code: 1000, reason: '', wasClean: true })) }
}

function studio() {
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    switch (path) {
      case '/api/piko/models': return json({ models: [{ id: MODEL, endpoint: 'stand', host: '127.0.0.1:7790', ours: true }], failed: [] })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listedOf()] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case `/api/code/machines/studio/sessions/${sid}`: return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`: return json({ tail: detail, from: 0, total: detail.history.length })
      case `/api/code/machines/studio/sessions/${sid}/messages`:
        sent.push(String(body.text ?? body.content ?? ''))
        return json(answer)
      case '/api/chat/conversations/c1': return recordDown ? json({ error: 'The Studio is not answering.' }, 503) : json({ id: 'c1', title: 't', pwcode: { session: sid }, messages: record })
    }
    return json({})
  }))
}

beforeEach(() => { sid = `s${Number(sid.slice(1)) + 1}`; localStorage.clear(); forgetChat('c1'); feeds.length = 0; detail = idle(); record = [...FIRST]; sent = []; answer = { turnId: 't2', messageId: 'm2' }; recordDown = false; studio() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
/** How many times the words show, and "Stopped.". */
const shown = (text: string) => ({ times: screen.queryAllByText(text).length, stopped: screen.queryAllByText('Stopped.').length })

// The session view open on the session as it is read (detail), with its
// feed: say sends one event of piko's as the daemon does.
const view = (conv: string | null = 'c1') => (
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId={conv ?? undefined} machine="studio" sessionId={sid} username="alex" />
  </ChatProvider>
)
async function open(conv: string | null = 'c1') {
  render(view(conv))
  await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
  await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes(`/sessions/${sid}`))).toBe(true), { timeout: 5000 })
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
  let seq = detail.lastSeq
  return async (ev: Record<string, unknown>) => {
    await act(async () => { feed.say({ seq: ++seq, turnId: 't2', ...ev }); await new Promise(r => setTimeout(r, 40)) })
  }
}

describe('a piko turn stopped before its first word', () => {
  it('stays in the chat once, with "Stopped.", and not in the box, in the window that sent and stopped it', async () => {
    const say = await open()
    fireEvent.change(box(), { target: { value: 'Count the lines slowly' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(sent).toContain('Count the lines slowly'), { timeout: 5000 })
    record = [...FIRST, msg('u2', 'user', 'Count the lines slowly', 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'Count the lines slowly', messageId: 'm2' })
    await waitFor(() => expect(shown('Count the lines slowly').times).toBe(1))
    // Stopped before piko's first word, as piko 0.17.0 sends it; the chat
    // keeps the turn's reply.
    record = [...FIRST, ...stoppedTurn('Count the lines slowly')]
    await say({ type: 'done', interrupted: true })
    await settle()
    expect(box().value).toBe('')
    await waitFor(() => expect(shown('Count the lines slowly')).toEqual({ times: 1, stopped: 1 }), { timeout: 5000 })
    expect(box().value).toBe('')
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
  }, 20000)

  it('stays in the chat once, with "Stopped.", in a window of the chat that did not send it', async () => {
    const say = await open()
    // Sent from another window.
    record = [...FIRST, msg('u2', 'user', 'Count the lines slowly', 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'Count the lines slowly', messageId: 'm2' })
    await waitFor(() => expect(shown('Count the lines slowly').times).toBe(1))
    record = [...FIRST, ...stoppedTurn('Count the lines slowly')]
    await say({ type: 'done', interrupted: true })
    await waitFor(() => expect(shown('Count the lines slowly')).toEqual({ times: 1, stopped: 1 }), { timeout: 5000 })
    await settle()
    expect(box().value).toBe('')
  }, 20000)

  it("comes with the chat's reply the record has only after the turn ended", async () => {
    const say = await open()
    record = [...FIRST, msg('u2', 'user', 'Count the lines slowly', 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'Count the lines slowly', messageId: 'm2' })
    await say({ type: 'done', interrupted: true })
    await settle(500)
    record = [...FIRST, ...stoppedTurn('Count the lines slowly')]
    await waitFor(() => expect(shown('Count the lines slowly')).toEqual({ times: 1, stopped: 1 }), { timeout: 5000 })
  }, 20000)

  it('shows once, with "Stopped.", where it was sent, in the chat opened again, and the same words sent again after it as their own', async () => {
    record = [...FIRST, ...stoppedTurn('Count the lines slowly'),
      msg('u3', 'user', 'Count the lines slowly', 'pwc-u2', { pikoMessage: 'm3' }), msg('pwc-3', 'assistant', 'There are three.', 'u3', { model: PIKO })]
    detail.history.push(
      { kind: 'user', text: 'Count the lines slowly', messageId: 'm3', turnId: 't3' },
      { kind: 'assistant', text: 'There are three.', replyId: 'm3', turnId: 't3' },
      { kind: 'turn_end', turnId: 't3', turnEnd: { durationMs: 1000, endedAt: now } },
    )
    await open()
    await waitFor(() => expect(shown('Count the lines slowly')).toEqual({ times: 2, stopped: 1 }), { timeout: 5000 })
    const all = document.body.textContent ?? ''
    expect(all.indexOf('It says hello.')).toBeLessThan(all.indexOf('Count the lines slowly'))
    expect(all.indexOf('Stopped.')).toBeLessThan(all.indexOf('There are three.'))
    expect(all.indexOf('Count the lines slowly')).toBeLessThan(all.indexOf('Stopped.'))
    expect(all.lastIndexOf('Count the lines slowly')).toBeGreaterThan(all.indexOf('Stopped.'))
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
  }, 20000)

  // The message goes back into the box, as before, wherever the chat does
  // not keep it with "Stopped.": it is held aside only while that is asked.
  async function sendAndStop(text: string, { conv = 'c1' as string | null, said = text, kept = () => {} } = {}) {
    const say = await open(conv)
    fireEvent.change(box(), { target: { value: text } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(sent.length).toBe(1), { timeout: 5000 })
    record = [...FIRST, msg('u2', 'user', said, 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: said, messageId: 'm2' })
    kept()
    await say({ type: 'done', interrupted: true })
    return say
  }

  it('goes back into the box for a session open in no chat', async () => {
    await sendAndStop('Count the lines slowly', { conv: null })
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 3000 })
  }, 20000)

  it('goes back into the box where the record never gets the turn', async () => {
    await sendAndStop('Count the lines slowly', { kept: () => { record = [...FIRST] } })
    await settle(500)
    // Held aside while the record is read again.
    expect(box().value).toBe('')
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 8000 })
    expect(shown('Count the lines slowly').stopped).toBe(0)
  }, 20000)

  it('goes back into the box where the record keeps the turn with another reply than "Stopped."', async () => {
    await sendAndStop('Count the lines slowly', { kept: () => { const [u, a] = stoppedTurn('Count the lines slowly'); record = [...FIRST, u, { ...(a as object), content: 'piko is not signed in to ACTIVATE.' }] } })
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 8000 })
    expect(shown('Count the lines slowly').stopped).toBe(0)
  }, 20000)

  it('goes back into the box at once, and is not drawn from the record, where it holds a picture', async () => {
    // The words name the picture as piko sends it; the record keeps the words only.
    await sendAndStop('Look at this [Image #1]', { kept: () => { record = [...FIRST, ...stoppedTurn('Look at this [Image #1]')] } })
    await waitFor(() => expect(box().value).toContain('Look at this'), { timeout: 1500 })
    await settle(1500)
    expect(shown('Look at this [Image #1]').stopped).toBe(0)
  }, 20000)

  it('goes back into the box at once, and is not drawn from the record, where it is a picture alone', async () => {
    await sendAndStop('[Image #1]', { kept: () => { record = [...FIRST, ...stoppedTurn('[Image #1]')] } })
    await waitFor(() => expect(box().value).toBe('[Image #1]'), { timeout: 1500 })
    await settle(1500)
    expect(screen.queryAllByText('Stopped.')).toHaveLength(0)
  }, 20000)

  it('goes back into the box at once, and is not drawn from the record, where it was sent with a paste', async () => {
    // As piko's composer sends a paste saved with the session: the words,
    // then the paste's placeholder.
    const say = await open()
    fireEvent.change(box(), { target: { value: 'Read it\n\n[Pasted text #1 +400 lines]' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(sent.length).toBe(1), { timeout: 5000 })
    const said = sent[0]!
    expect(said).toMatch(/\[Pasted text #1/)
    record = [...FIRST, msg('u2', 'user', said, 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: said, messageId: 'm2' })
    record = [...FIRST, ...stoppedTurn(said)]
    await say({ type: 'done', interrupted: true })
    await waitFor(() => expect(box().value).toContain('Read it'), { timeout: 1500 })
    await settle(1500)
    expect(screen.queryAllByText('Stopped.')).toHaveLength(0)
  }, 20000)

  it('comes back into the box where the view closed while it was held aside', async () => {
    const say = await open()
    fireEvent.change(box(), { target: { value: 'Count the lines slowly' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(sent.length).toBe(1), { timeout: 5000 })
    record = [...FIRST]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'Count the lines slowly', messageId: 'm2' })
    await say({ type: 'done', interrupted: true })
    await settle(300)
    expect(box().value).toBe('')
    cleanup()
    render(view())
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 5000 })
  }, 20000)

  it('keeps its words where the page is left while it is held aside, back in the box as the chat opens again unless the record draws it', async () => {
    const say = await open()
    fireEvent.change(box(), { target: { value: 'Count the lines slowly' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(sent.length).toBe(1), { timeout: 5000 })
    record = [...FIRST]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'Count the lines slowly', messageId: 'm2' })
    await say({ type: 'done', interrupted: true })
    await settle(300)
    act(() => { window.dispatchEvent(new Event('pagehide')) })
    expect(JSON.parse(localStorage.getItem(`ade-piko-held:${sid}`) ?? '{}')).toMatchObject({ id: 'u:m2', words: 'Count the lines slowly' })
  }, 20000)

  it('comes back into the box as the chat opens after a page was left with it held aside, where the record does not draw it', async () => {
    localStorage.setItem(`ade-piko-held:${sid}`, JSON.stringify({ id: 'u:m2', words: 'Count the lines slowly', carries: false, at: Date.now() }))
    await open()
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 5000 })
    expect(localStorage.getItem(`ade-piko-held:${sid}`)).toBeNull()
  }, 20000)

  it('does not come back into the box as the chat opens after a page was left with it held aside, where the record draws it', async () => {
    localStorage.setItem(`ade-piko-held:${sid}`, JSON.stringify({ id: 'u:m2', words: 'Count the lines slowly', carries: false, at: Date.now() }))
    record = [...FIRST, ...stoppedTurn('Count the lines slowly')]
    await open()
    await waitFor(() => expect(shown('Count the lines slowly')).toEqual({ times: 1, stopped: 1 }), { timeout: 5000 })
    await settle(500)
    expect(box().value).toBe('')
    expect(localStorage.getItem(`ade-piko-held:${sid}`)).toBeNull()
  }, 20000)

  it('keeps the words a page left held aside while the record cannot be read as the chat opens, for a page left again', async () => {
    localStorage.setItem(`ade-piko-held:${sid}`, JSON.stringify({ id: 'u:m2', words: 'Count the lines slowly', carries: false, at: Date.now() }))
    recordDown = true
    await open()
    await settle(1500)
    expect(box().value).toBe('')
    expect(JSON.parse(localStorage.getItem(`ade-piko-held:${sid}`) ?? '{}')).toMatchObject({ words: 'Count the lines slowly' })
    // Left again, and opened once the record can be read: the words come back.
    cleanup()
    recordDown = false
    render(view())
    await waitFor(() => expect(box().value).toBe('Count the lines slowly'), { timeout: 5000 })
    expect(localStorage.getItem(`ade-piko-held:${sid}`)).toBeNull()
  }, 20000)

  it("leaves a message sent with the running turn's words where it was, where that turn is stopped after piko's first words in a window that did not stop it", async () => {
    const say = await open()
    // Another window's turn, with its first words.
    record = [...FIRST, msg('u2', 'user', 'continue', 'pwc-1', { pikoMessage: 'm2' })]
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'continue', messageId: 'm2' })
    await say({ type: 'chunk', content: 'Going on with it' })
    await waitFor(() => expect(screen.getByText(/Going on with it/)).toBeInTheDocument())
    // The same words sent here while it runs, queued behind it.
    answer = { turnId: 't3', messageId: 'm3', queued: true }
    fireEvent.change(box(), { target: { value: 'continue' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await settle(500)
    expect(screen.queryAllByText('continue')).toHaveLength(2)
    record = [...FIRST, msg('u2', 'user', 'continue', 'pwc-1', { pikoMessage: 'm2' }), msg('pwc-u2', 'assistant', 'Going on with it', 'u2', { model: PIKO })]
    await say({ type: 'done', interrupted: true })
    await settle(6500)
    // piko's view drops the other window's stopped message, as before; the
    // one queued here stays where it waits, and the box as it was.
    expect(screen.queryAllByText('continue')).toHaveLength(1)
    expect(box().value).toBe('')
    expect(sent).toEqual(['continue'])
  }, 30000)
})
