import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// The mode chip shows the mode piko runs the session in: the newer of the
// newest state frame on the feed and the session as last read. A frame the
// package takes as seen, where a read already counted it, still moves the
// chip; a mode changed while the feed was down shows once the session is
// read; and a frame of another numbering or another session does not win.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const now = new Date().toISOString()
const MODEL = 'inference-server/stand/bed-coder'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1',
  permissionModes: ['read-only', 'accept-edits', 'auto', 'plan'], remoteMaxPermissionMode: 'auto' }
let sid = 's0'
const listedOf = () => ({ machineId: 'studio', id: sid, name: 'notes', status: 'idle', workspace: '/w', model: MODEL, createdAt: now, updatedAt: now, messageCount: 2 })
const HISTORY = [
  { kind: 'user', text: 'What is in notes.txt?', messageId: 'm1', turnId: 't1' },
  { kind: 'assistant', text: 'It says hello.', replyId: 'm1', turnId: 't1' },
  { kind: 'turn_end', turnId: 't1', turnEnd: { durationMs: 1000, endedAt: now } },
]
const idle = () => ({
  id: sid, machineId: 'studio', workspace: '/w', model: MODEL, status: 'idle', turnId: undefined as string | undefined,
  permissionMode: 'accept-edits', createdAt: now, updatedAt: now, messages: 2, lastSeq: 3, history: [...HISTORY] as Record<string, unknown>[],
})
let detail: ReturnType<typeof idle> & Record<string, unknown> = idle()
/** How many times the session was read. */
let reads = 0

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
      case `/api/code/machines/studio/sessions/${sid}`: reads++; return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`: reads++; return json({ tail: detail, from: 0, total: detail.history.length })
      case `/api/code/machines/studio/sessions/${sid}/messages`:
        sent.push(String(body.text ?? body.content ?? ''))
        return json(answer)
      case '/api/chat/conversations/c1': return recordDown ? json({ error: 'The Studio is not answering.' }, 503) : json({ id: 'c1', title: 't', pwcode: { session: sid }, messages: record })
    }
    return json({})
  }))
}

beforeEach(() => { sid = `s${Number(sid.slice(1)) + 1}`; reads = 0; localStorage.clear(); forgetChat('c1'); feeds.length = 0; detail = idle(); record = [...FIRST]; sent = []; answer = { turnId: 't2', messageId: 'm2' }; recordDown = false; studio() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const effort = () => screen.getByRole('button', { name: /^Effort: / }).getAttribute('aria-label')
const chip = () => screen.getByRole('combobox', { name: 'Choose what the agent may do' }).textContent?.trim()
const view = (id = sid) => (
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine="studio" sessionId={id} username="alex" />
  </ChatProvider>
)
/** The view open on the session; say sends one event of piko's, with its seq. */
async function open() {
  const r = render(view())
  await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
  await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes(`/sessions/${sid}`))).toBe(true), { timeout: 5000 })
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await waitFor(() => expect(chip()).toBe('Accept edits'))
  const say = async (seq: number, ev: Record<string, unknown>) => {
    const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
    await act(async () => { feed.say({ seq, ...ev }); await new Promise(r => setTimeout(r, 40)) })
  }
  return { say, rerender: r.rerender }
}
const state = (permissionMode: string, more: Record<string, unknown> = {}) => ({ type: 'state', state: { id: sid, model: MODEL, status: 'idle', permissionMode, remoteControl: true, ...more } })
/** The session is read again, as after a settings change: history_changed asks for it. */
async function readAgain(say: (seq: number, ev: Record<string, unknown>) => Promise<void>, seq: number) {
  const before = reads
  await say(seq, { type: 'history_changed' })
  await waitFor(() => expect(reads).toBeGreaterThan(before))
  await settle()
}

describe('the mode chip of an open piko session', () => {
  it('follows a state frame that a read made just before had already counted', async () => {
    const { say } = await open()
    await say(4, state('auto'))
    await waitFor(() => expect(chip()).toBe('Auto'))
    // The read counts the change to Read only (lastSeq 6) before its frame comes.
    detail = { ...idle(), permissionMode: 'read-only', lastSeq: 6 }
    await readAgain(say, 5)
    await say(6, state('read-only'))
    await waitFor(() => expect(chip()).toBe('Read only'))
  })

  it('shows a mode changed while the feed was down once the session is read', async () => {
    const { say } = await open()
    await say(4, state('auto'))
    await waitFor(() => expect(chip()).toBe('Auto'))
    // Changed in a terminal: the read knows it, no frame on this feed does.
    detail = { ...idle(), permissionMode: 'accept-edits', lastSeq: 9 }
    await readAgain(say, 5)
  await waitFor(() => expect(chip()).toBe('Accept edits'))
  })

  it('keeps an effort picked during a turn when a read made after it says the running one', async () => {
    detail = { ...idle(), effort: 'medium' }
    const { say } = await open()
    // Picked during a turn: piko holds high for the next turn and says so.
    await say(4, state('accept-edits', { effort: 'high' }))
    await waitFor(() => expect(effort()).toBe('Effort: high'))
    // The read made after it gives the running turn's effort.
    detail = { ...idle(), effort: 'medium', lastSeq: 6 }
    await readAgain(say, 5)
    expect(effort()).toBe('Effort: high')
  })

  it('leaves the mode where a read gives none, as an older pw', async () => {
    const { say } = await open()
    await say(4, state('auto'))
    await waitFor(() => expect(chip()).toBe('Auto'))
    const { permissionMode: _, ...older } = { ...idle(), lastSeq: 9 }
    detail = older as typeof detail
    await readAgain(say, 5)
    expect(chip()).toBe('Auto')
  })

  it('lets go of a frame when piko numbers the session again', async () => {
    const { say } = await open()
    await say(1000, state('auto'))
    await waitFor(() => expect(chip()).toBe('Auto'))
    // The daemon started again: a lower numbering, which piko marks.
    detail = { ...idle(), permissionMode: 'read-only', lastSeq: 50 }
    const before = reads
    await say(1001, { type: 'replay_truncated' })
    await waitFor(() => expect(reads).toBeGreaterThan(before))
    await settle()
    await waitFor(() => expect(chip()).toBe('Read only'))
    await say(51, state('accept-edits'))
  await waitFor(() => expect(chip()).toBe('Accept edits'))
  })

  it('does not carry a frame over to another session in the same view', async () => {
    const { say, rerender } = await open()
    await say(1000, state('auto'))
    await waitFor(() => expect(chip()).toBe('Auto'))
    sid = `${sid}b`
    detail = { ...idle(), permissionMode: 'read-only', lastSeq: 3 }
    rerender(view(sid))
    await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
    await settle()
    await waitFor(() => expect(chip()).toBe('Read only'))
  })
})
