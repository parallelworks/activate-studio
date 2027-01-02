import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, useChat, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'
import { modelFound } from '../src/modelWait'

// What piko's view shows of the turn that runs: a new chat's first reply as
// the page's own stream brings it, while the session's transcript is still
// read, and a message sent meanwhile, which is said to be in the running
// turn only once piko has put it there.

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const now = new Date().toISOString()
const QUESTION = 'How deep is the north basin?'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
// piko's window keeps what it has of a session for as long as the page is,
// so each test has a session of its own.
let sid = 'r0'
let history: Record<string, unknown>[]
/** What the chat's record has. */
let record: unknown[]
let running: boolean
const detail = () => ({
  id: sid, machineId: 'studio', workspace: '/w', model: 'm', status: running ? 'running' : 'idle', turnId: running ? 't1' : undefined, turnStartedAt: now,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1, history,
})

/** The transcript's answer, held back until let go. */
let transcript: { held: boolean; release: () => void }
/** Each message sent into the running turn, with its answer. */
let directions: { text: string; taken: () => void }[]

/** The answers given to what piko asked. */
let answers: unknown[]

const feeds: FakeSocket[] = []
class FakeSocket extends EventTarget {
  static readonly CONNECTING = 0; static readonly OPEN = 1; static readonly CLOSING = 2; static readonly CLOSED = 3
  readyState = 0
  onopen: ((e: Event) => void) | null = null
  onclose: ((e: Event) => void) | null = null
  onmessage: ((e: Event) => void) | null = null
  onerror: ((e: Event) => void) | null = null
  constructor(readonly url: string) {
    super()
    feeds.push(this)
    setTimeout(() => { if (this.readyState === 0) { this.readyState = 1; this.fire(new Event('open')) } }, 5)
  }
  private fire(e: Event) {
    this.dispatchEvent(e)
    ;(this as unknown as Record<string, ((e: Event) => void) | null>)[`on${e.type}`]?.call(this, e)
  }
  say(ev: Record<string, unknown>) { this.fire(new MessageEvent('message', { data: JSON.stringify(ev) })) }
  send() {}
  close() { if (this.readyState === 3) return; this.readyState = 3; this.fire(Object.assign(new Event('close'), { code: 1000, reason: '', wasClean: true })) }
}

beforeEach(() => {
  sid = `r${Number(sid.slice(1)) + 1}`
  localStorage.clear(); forgetChat('c1'); feeds.length = 0; directions = []; running = true; record = []; answers = []
  history = [{ kind: 'user', text: QUESTION, messageId: 'm1', turnId: 't1' }]
  let release = () => {}
  const heldBack = new Promise<void>(r => { release = r })
  transcript = { held: false, release: () => release() }
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? JSON.parse(await req.text() || '{}') as Record<string, unknown> : {}
    const asked = path.match(/^\/api\/chat\/pwcode\/c1\/approvals\/(.+)$/)
    if (asked) { answers.push({ id: asked[1], ...body }); return json({}) }
    switch (path) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail(), history: undefined, messageCount: 1 }] })
      case `/api/code/machines/studio/sessions/${sid}`:
        if (transcript.held) await heldBack
        return json(detail())
      case `/api/code/machines/studio/sessions/${sid}/transcript`:
        if (transcript.held) await heldBack
        return json({ tail: detail(), from: 0, total: history.length })
      case `/api/code/machines/studio/sessions/${sid}/direction`:
        return new Promise<Response>(resolve => directions.push({ text: String(body.text), taken: () => resolve(json({ delivered: true, id: 'n1' })) }))
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: sid }, messages: record })
      case `/api/code/machines/studio/sessions/${sid}/messages`:
        // The Studio keeps it in the chat's record as it passes it on.
        record = [...record, { id: 'u-later', role: 'user', content: String(body.text), parentId: null, timestamp: now }]
        return json({ turnId: 't2', messageId: 'm2', queued: true })
      default: return json({})
    }
  }))
})
afterEach(() => { transcript.release(); cleanup(); vi.unstubAllGlobals() })

/** The page's own stream of the first reply, which the test writes. */
let stream: { write: (text: string) => void; end: () => void }
const makeAdapter = () => ({
  conversations: {
    list: async () => [],
    get: async () => ({ id: 'c1', title: 't', messages: [], activeBranchId: null }),
    create: async () => ({ id: 'c1', title: 't' }),
    rename: async () => {}, remove: async () => {},
  },
  models: { list: async () => ({ models: [{ id: 'm', name: 'm' }], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: (_req: unknown, on: { onContent: (more: string) => void }) => new Promise(res => {
    let all = ''
    stream = {
      write: text => { all += text; on.onContent(text) },
      end: () => res({ content: all, messageId: 'pwc-1', toolCalls: [], finishReason: 'stop', model: null, reasoning: '', responsesOutput: [] }),
    }
  }),
}) as unknown as ChatAdapter

let chat: ReturnType<typeof useChat>
function Grab() { chat = useChat(); return null }
const page = (adapter: ChatAdapter, view: boolean) => (
  <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
    <Grab />
    {view && <PWCodeSession conversationId="c1" machine="studio" sessionId={sid} username="alex" />}
  </ChatProvider>
)
const settle = (ms = 200) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const times = (text: string) => (document.body.textContent ?? '').split(text).length - 1

describe('a new piko chat\'s first reply while the session\'s transcript is still read', () => {
  it('is drawn as it is written, once, and then as the transcript has it', async () => {
    transcript.held = true
    const adapter = makeAdapter()
    const view = render(page(adapter, false))
    await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
    await act(async () => { void chat.sendMessage(QUESTION); await new Promise(r => setTimeout(r, 50)) })
    expect(chat.isStreaming).toBe(true)
    view.rerender(page(adapter, true))
    await settle()
    act(() => stream.write('The north basin '))
    await waitFor(() => expect(times('The north basin')).toBe(1))
    expect(times(QUESTION)).toBe(1)
    act(() => stream.write('is 41 m deep.'))
    await waitFor(() => expect(times('is 41 m deep.')).toBe(1))
    // The reply ends before the transcript is there: it stays.
    await act(async () => { stream.end(); await new Promise(r => setTimeout(r, 200)) })
    expect(times('is 41 m deep.')).toBe(1)
    expect(times(QUESTION)).toBe(1)
    running = false
    history = [...history,
      { kind: 'assistant', text: 'The north basin is 41 m deep.', replyId: 'm1', turnId: 't1' },
      { kind: 'turn_end', turnId: 't1', turnEnd: { durationMs: 1000, endedAt: now } }]
    transcript.held = false
    await act(async () => { transcript.release(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    expect(times('is 41 m deep.')).toBe(1)
    expect(times(QUESTION)).toBe(1)
  }, 20000)
})

describe('a second message while the transcript is still read', () => {
  const waiting = () => screen.queryAllByText(/^Queued ·/).length
  /** A new chat, its first reply written by the page's stream, and the
   *  session's view with no transcript yet. */
  async function firstReply(before?: () => Promise<void>) {
    transcript.held = true
    const adapter = makeAdapter()
    const view = render(page(adapter, false))
    await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
    await act(async () => { void chat.sendMessage(QUESTION); await new Promise(r => setTimeout(r, 50)) })
    record = chat.currentConversation!.messages.map(m => ({ id: m.id, role: m.role, content: m.content, parentId: null, timestamp: now }))
    await before?.()
    view.rerender(page(adapter, true))
    await settle()
    act(() => stream.write('The north basin is 41 m deep.'))
    await waitFor(() => expect(times('is 41 m deep.')).toBe(1))
  }

  it('waits under the reply where it is sent from the session\'s box, and the reply stays once it ends', async () => {
    await firstReply()
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    fireEvent.change(box(), { target: { value: 'In feet, please' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(times('In feet, please')).toBe(1))
    expect(waiting()).toBe(1)
    expect(box().value).toBe('')
    await act(async () => { stream.end(); await new Promise(r => setTimeout(r, 200)) })
    // The record has both questions and, for a moment, no reply.
    expect(times('is 41 m deep.')).toBe(1)
    expect(times('In feet, please')).toBe(1)
    const text = document.body.textContent ?? ''
    expect(text.indexOf('In feet, please')).toBeGreaterThan(text.indexOf('is 41 m deep.'))
  }, 20000)

  it('waits under the reply where it was sent before the session\'s view was there', async () => {
    await firstReply(async () => { await act(async () => { void chat.sendMessage('In feet, please'); await new Promise(r => setTimeout(r, 50)) }) })
    expect(times('In feet, please')).toBe(1)
    expect(waiting()).toBe(1)
  }, 20000)
})

describe('what the first turn waits for while the transcript is still read', () => {
  it('is asked under the reply, can be answered, and is the transcript\'s own card after', async () => {
    transcript.held = true
    const adapter = makeAdapter()
    const view = render(page(adapter, false))
    await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
    await act(async () => { void chat.sendMessage(QUESTION); await new Promise(r => setTimeout(r, 50)) })
    view.rerender(page(adapter, true))
    await settle()
    act(() => stream.write('Looking.'))
    const asks = (id: string, command: string) => act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-approval', { detail: { conversationId: 'c1', approval: { id, tool: 'Bash', command } } })) })
    asks('a1', 'sound-depth north')
    fireEvent.click(await screen.findByRole('button', { name: 'Allow' }))
    await waitFor(() => expect(answers).toEqual([{ id: 'a1', allowed: true }]))
    await waitFor(() => expect(screen.queryByText('sound-depth north')).toBeNull())
    // One that still waits as the transcript comes is there once.
    asks('a2', 'sound-depth south')
    await waitFor(() => expect(times('sound-depth south')).toBe(1))
    history = [...history, { kind: 'approval', turnId: 't1', approval: { id: 'a2', tool: 'Bash', command: 'sound-depth south' } }]
    transcript.held = false
    await act(async () => { transcript.release(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(screen.queryByText(/^piko asks to run/)).toBeNull())
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-approval-resolved', { detail: { approvalId: 'a2' } })) })
  }, 20000)
})

describe('the line over the box while piko\'s turn runs', () => {
  it('names the model that is waited for, and counts from when the message was sent', async () => {
    // Sent 40 s ago; piko had its session and began the turn just now.
    modelFound('c1', { phase: 'asked', spoke: false, beganMs: 40_000, heardMs: 40_000 })
    render(page(makeAdapter(), true))
    await waitFor(() => expect(screen.getByText(/^Waiting for m/)).toBeInTheDocument(), { timeout: 5000 })
    expect(document.body.textContent).toMatch(/\(4\d ?s/)
    const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
    await waitFor(() => expect(feed.readyState).toBe(1))
    act(() => feed.say({ turnId: 't1', seq: 2, type: 'reasoning', content: 'The basin' }))
    await waitFor(() => expect(screen.queryByText(/^Waiting for m/)).toBeNull())
    act(() => feed.say({ turnId: 't1', seq: 3, type: 'tool_start', callId: 'k1', name: 'Bash', args: '{"command":"sound-depth"}' }))
    await waitFor(() => expect(screen.getByText(/^Running a command/)).toBeInTheDocument())
  }, 20000)
})

describe('a message sent while piko\'s turn runs', () => {
  it('is queued until piko has handed it to the turn, and only then said to be sent to it', async () => {
    render(page(makeAdapter(), true))
    await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes(`/sessions/${sid}`))).toBe(true), { timeout: 5000 })
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
    const say = async (ev: Record<string, unknown>) => { act(() => feed.say({ turnId: 't1', ...ev })); await settle(60) }
    await say({ seq: 2, type: 'chunk', content: 'Looking.' })
    fireEvent.change(box(), { target: { value: 'In feet, please' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(directions).toHaveLength(1), { timeout: 5000 })
    // piko has not answered.
    expect(times('In feet, please')).toBe(1)
    expect(screen.queryByText('Sent to the running turn')).toBeNull()
    expect(screen.getByText(/^Queued · reaches the agent after its current step/)).toBeInTheDocument()
    // It has it, and its model has not read it.
    await act(async () => { directions[0].taken(); await new Promise(r => setTimeout(r, 100)) })
    expect(screen.queryByText('Sent to the running turn')).toBeNull()
    await say({ seq: 3, type: 'user_note', noteId: 'n1', content: 'In feet, please', messageId: 'm2' })
    expect(screen.getByText('Sent to the running turn')).toBeInTheDocument()
    expect(screen.queryByText(/^Queued ·/)).toBeNull()
    await say({ seq: 4, type: 'done', turnEnd: { durationMs: 900, endedAt: now } })
    expect(screen.queryByText('Sent to the running turn')).toBeNull()
    expect(times('In feet, please')).toBe(1)
  }, 20000)
})
