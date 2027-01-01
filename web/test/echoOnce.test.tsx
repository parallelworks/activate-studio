import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

const HEAD = '\n\nFrom ACTIVATE Studio, for this session (the person did not type this):\n\n'
const NOTE = 'The person changed this chat\'s Scope. The user has scoped this conversation to one library: Field notes.'

// A message sent from piko's view is drawn once. piko's package keeps its
// own copy of the message and takes piko's echo of it as that copy: by the
// turn the send's answer names, or, where the echo comes first, by its
// words. The Studio sends a session its own words after what the person
// typed, behind a head (relayInstructionsHead), and passes the echo on
// without them (server-go chat/toldcut.go). An echo with them, as the
// Studio passed it on before, is drawn a second time where it comes before
// the send's answer: that is what the server must never send.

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
/** Held back until let go: the send's answer comes after the echo. */
let answerHeld: Promise<void> | null = null
const posts: string[] = []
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
    if (req.method === 'POST') posts.push(path.replace(/.*\/sessions\/[^/]+/, ''))
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    switch (path) {
      case '/api/piko/models': return json({ models: [{ id: MODEL, endpoint: 'stand', host: '127.0.0.1:7790', ours: true }], failed: [] })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listedOf()] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case `/api/code/machines/studio/sessions/${sid}`: return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`: return json({ tail: detail, from: 0, total: detail.history.length })
      case `/api/code/machines/studio/sessions/${sid}/messages`:
        sent.push(String(body.text ?? body.content ?? ''))
        if (answerHeld) await answerHeld
        return json(answer)
      case '/api/chat/conversations/c1': return recordDown ? json({ error: 'The Studio is not answering.' }, 503) : json({ id: 'c1', title: 't', pwcode: { session: sid }, messages: record })
    }
    return json({})
  }))
}

beforeEach(() => { sid = `s${Number(sid.slice(1)) + 1}`; localStorage.clear(); forgetChat('c1'); feeds.length = 0; detail = idle(); record = [...FIRST]; sent = []; answer = { turnId: 't2', messageId: 'm2' }; answerHeld = null; recordDown = false; studio() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
/** How many times the words show, and "Stopped.". */
const shown = (text: string) => screen.queryAllByText(text).length
/** Anything of the message left waiting: a queued row, or a steer. */
const waiting = () => screen.queryAllByText(/Queued|Sent to the running turn|Press ↑ to edit/).length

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

describe('a message sent from piko\'s view', () => {
  // piko answers a send with its turn, or with the turn it queued it for,
  // where it took the message as a turn ended.
  for (const queued of [false, true]) {
    for (const echoFirst of [true, false]) {
      for (const note of [false, true]) {
        const when = echoFirst ? 'before' : 'after'
        const words = note ? 'with the Studio\'s words after it' : 'as typed'
        const stale = note && echoFirst
        const answered = queued ? 'queued' : 'taken'
        it(`${stale ? 'is drawn twice and left waiting' : 'is drawn once, and nothing of it is left waiting'} where piko's echo, ${words}, comes ${when} the answer (${answered})`, async () => {
          const say = await open()
          let letGo = () => {}
          if (echoFirst) answerHeld = new Promise<void>(r => { letGo = r })
          answer = { turnId: 't2', messageId: 'm2', ...(queued ? { queued: true } : {}) }
          const typed = 'And the older survey?'
          fireEvent.change(box(), { target: { value: typed } })
          fireEvent.keyDown(box(), { key: 'Enter' })
          await waitFor(() => expect(sent).toContain(typed), { timeout: 5000 })
          record = [...FIRST, msg('u2', 'user', typed, 'pwc-1', { pikoMessage: 'm2' })]
          if (!echoFirst) await settle(100)
          await say({ type: 'turn_start' })
          await say({ type: 'user_message', content: note ? typed + HEAD + NOTE : typed, messageId: 'm2' })
          await settle(200)
          letGo()
          await settle(300)
          await say({ type: 'chunk', content: 'Found it.' })
          await say({ type: 'done', turnEnd: { durationMs: 900, endedAt: now } })
          await settle(500)
          // The next message, and its turn.
          answer = { turnId: 't3', messageId: 'm3' }
          posts.length = 0
          fireEvent.change(box(), { target: { value: 'Next one' } })
          fireEvent.keyDown(box(), { key: 'Enter' })
          await settle(800)
          await say({ type: 'turn_start', turnId: 't3' })
          await say({ type: 'user_message', content: 'Next one', messageId: 'm3', turnId: 't3' })
          await say({ type: 'done', turnId: 't3', turnEnd: { durationMs: 900, endedAt: now } })
          await settle(500)
          expect(screen.queryAllByText(NOTE, { exact: false })).toHaveLength(0)
          if (stale) {
            expect(shown(typed)).toBe(2)
            if (queued) expect(screen.queryAllByText(/Queued · sends when this reply finishes/)).toHaveLength(1)
            return
          }
          expect(shown(typed)).toBe(1)
          expect(waiting()).toBe(0)
          expect(box().value).toBe('')
          expect(posts).toEqual(['/messages'])
        }, 20000)
      }
    }
  }
})
