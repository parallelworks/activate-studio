import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// A piko chat on an endpoint, its reply streaming when the endpoint goes
// away: piko takes back the words of the try (retract) and tries again by
// itself, with a line before each try, then a warning each minute or two.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const AWAY = 'The endpoint cannot be reached. piko tries again by itself. Stop ends the turn.'
const WAS_AWAY = 'The endpoint could not be reached.'
const REFUSED = 'executing request: Post "http://127.0.0.1:7790/v1/chat/completions": dial tcp 127.0.0.1:7790: connect: connection refused'
const tryAgain = (n: number) => `\nConnection interrupted (${REFUSED}).\nRetrying in about ${n}s… (attempt ${n}/10)\n\n`
const tryOn = (m: number) => `Connection interrupted (${REFUSED}) again. Trying again in about ${m}m. Stop the turn to cancel.`

const now = new Date().toISOString()
const MODEL = 'inference-server/stand/bed-coder'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const listed = { machineId: 'studio', id: 's1', name: 'notes', status: 'running', workspace: '/w', model: MODEL, createdAt: now, updatedAt: now, messageCount: 3 }
const HISTORY = [{ kind: 'user', text: 'What is in notes.txt?' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } }, { kind: 'user', text: 'Tell it slowly please' }]
const running = () => ({
  id: 's1', machineId: 'studio', workspace: '/w', model: MODEL, status: 'running', turnId: 't2' as string | undefined, turnStartedAt: now as string | undefined,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 3, lastSeq: 4, history: [...HISTORY] as Record<string, unknown>[],
})
let detail = running()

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
  /** One event of piko's feed, as the daemon sends it. */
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
    switch (path) {
      case '/api/piko/models': return json({ models: [{ id: MODEL, endpoint: 'stand', host: '127.0.0.1:7790', ours: true }], failed: [] })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listed] })
      case '/api/code/machines/studio/sessions/s1': return json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: detail.history.length })
    }
    return json({})
  }))
}

beforeEach(() => { localStorage.clear(); forgetChat('c1'); feeds.length = 0; detail = running() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const text = () => document.body.textContent ?? ''

// The session view open on the session as it is read (detail), with its
// feed: say sends one event of piko's as the daemon does.
async function open() {
  studio()
  render(
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
      <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
    </ChatProvider>,
  )
  await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
  await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes('/sessions/s1'))).toBe(true), { timeout: 5000 })
  const feed = feeds.filter(f => f.url.includes('/sessions/s1')).at(-1)!
  let seq = detail.lastSeq
  return async (ev: Record<string, unknown>) => {
    await act(async () => { feed.say({ seq: ++seq, turnId: 't2', ...ev }); await new Promise(r => setTimeout(r, 40)) })
  }
}

// The endpoint goes 4 words into the reply: the words taken back, and piko's tries.
async function cut(say: (ev: Record<string, unknown>) => Promise<void>) {
  for (const w of ['Hello ', 'from ', 'the ', 'model, ']) await say({ type: 'chunk', content: w })
  await waitFor(() => expect(text()).toContain('Hello from the model,'))
  await say({ type: 'retract' })
  for (const n of [1, 2, 3]) await say({ type: 'notice', content: tryAgain(n), recorded: true })
}

describe('the endpoint goes away in a reply, in the session view', () => {
  it('keeps the words streamed, says one line in place of piko\'s tries, and the line goes when the reply lands', async () => {
    const say = await open()
    await cut(say)
    await say({ type: 'warning', content: tryOn(1), recorded: true })
    await say({ type: 'warning', content: tryOn(2), recorded: true })
    expect(text()).toContain('Hello from the model,')
    await waitFor(() => expect(text()).toContain(AWAY))
    expect(screen.getAllByText(AWAY)).toHaveLength(1)
    expect(text()).not.toContain('Retrying in about')
    expect(text()).not.toContain('Stop the turn to cancel')

    // It is back: the next try streams its reply, and the line goes.
    for (const w of ['Hello ', 'from ', 'the ', 'model, ', 'all of it.']) await say({ type: 'chunk', content: w })
    await say({ type: 'done', content: 'Hello from the model, all of it.' })
    await waitFor(() => expect(text()).toContain('Hello from the model, all of it.'))
    expect(text()).not.toContain(AWAY)
    expect(text()).not.toContain('Connection interrupted')
    expect(text().split('Hello from the model,').length - 1).toBe(1)
  })

  it("says the endpoint could not be reached, not that piko tries again, in a session read again idle with piko's tries last", async () => {
    // piko's daemon ended during its tries (killed, or the computer restarted):
    // its history ends with them, and the session is idle.
    Object.assign(detail, { status: 'idle', turnId: undefined, turnStartedAt: undefined, lastSeq: 6, history: [...HISTORY, { kind: 'notice', text: tryAgain(1) }, { kind: 'notice', text: tryAgain(2) }] })
    await open()
    await waitFor(() => expect(text()).toContain(WAS_AWAY))
    expect(text()).not.toContain(AWAY)
    expect(text()).not.toContain('Retrying in about')
  })

  it("says the endpoint could not be reached once the turn is over with piko's tries last", async () => {
    const say = await open()
    await cut(say)
    await waitFor(() => expect(text()).toContain(AWAY))
    // piko's daemon ends: the session, read again, is idle with the tries last.
    Object.assign(detail, { status: 'idle', turnId: undefined, turnStartedAt: undefined, lastSeq: 11, history: [...HISTORY, ...[1, 2, 3].map(n => ({ kind: 'notice', text: tryAgain(n) }))] })
    await say({ type: 'replay_truncated' })
    await waitFor(() => expect(text()).toContain(WAS_AWAY))
    expect(text()).not.toContain(AWAY)
  })

  it('keeps the words on that reply at a Stop during the tries, in the order piko 0.17.0 sends it, also once another turn follows', async () => {
    const say = await open()
    await cut(say)
    await waitFor(() => expect(text()).toContain(AWAY))
    // A Stop during the tries, as recorded from piko 0.17.0 (pw v8.6.0):
    // one error, nothing after it.
    await say({ type: 'error', content: 'stream error: context canceled', interrupted: true })
    await waitFor(() => expect(text()).not.toContain(AWAY))
    expect(text()).toContain('Hello from the model,')
    expect(text()).not.toContain('Retrying in about')
    // The next message and its reply: the words stay on the reply that was stopped.
    await act(async () => { await new Promise(r => setTimeout(r, 40)) })
    await say({ type: 'user_message', content: 'Go on', messageId: 'm3', turnId: 't3' })
    for (const w of ['All ', 'of ', 'it.']) await say({ type: 'chunk', content: w, turnId: 't3' })
    await say({ type: 'done', content: 'All of it.', turnId: 't3' })
    await waitFor(() => expect(text()).toContain('All of it.'))
    const all = text()
    expect(all).toContain('Hello from the model,')
    expect(all.indexOf('Hello from the model,')).toBeLessThan(all.indexOf('Go on'))
  })

  it("draws the words on no other reply where piko did not keep the one they were of (its daemon ended during the tries)", async () => {
    const say = await open()
    await cut(say)
    await waitFor(() => expect(text()).toContain(AWAY))
    // As recorded from piko 0.17.0 with its daemon killed during the tries:
    // the daemon started again holds the session idle, without the turn.
    Object.assign(detail, { status: 'idle', turnId: undefined, turnStartedAt: undefined, lastSeq: undefined, history: HISTORY.slice(0, 3) })
    await say({ type: 'replay_truncated' })
    await waitFor(() => expect(text()).not.toContain(AWAY))
    expect(text()).toContain('It says hello.')
    expect(text()).not.toContain('Hello from the model,')
  })
})
