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
const REFUSED = 'executing request: Post "http://127.0.0.1:7790/v1/chat/completions": dial tcp 127.0.0.1:7790: connect: connection refused'
const tryAgain = (n: number) => `\nConnection interrupted (${REFUSED}).\nRetrying in about ${n}s… (attempt ${n}/10)\n\n`
const tryOn = (m: number) => `Connection interrupted (${REFUSED}) again. Trying again in about ${m}m. Stop the turn to cancel.`

const now = new Date().toISOString()
const MODEL = 'inference-server/stand/bed-coder'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const listed = { machineId: 'studio', id: 's1', name: 'notes', status: 'running', workspace: '/w', model: MODEL, createdAt: now, updatedAt: now, messageCount: 3 }
const detail = {
  id: 's1', machineId: 'studio', workspace: '/w', model: MODEL, status: 'running', turnId: 't2', turnStartedAt: now,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 3, lastSeq: 4,
  history: [{ kind: 'user', text: 'What is in notes.txt?' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } }, { kind: 'user', text: 'Tell it slowly please' }],
}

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

beforeEach(() => { localStorage.clear(); forgetChat('c1'); feeds.length = 0 })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const text = () => document.body.textContent ?? ''

describe('the endpoint goes away in a reply, in the session view', () => {
  it('keeps the words streamed, says one line in place of piko\'s tries, and the line goes when the reply lands', async () => {
    studio()
    render(
      <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
        <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
      </ChatProvider>,
    )
    await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
    await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes('/sessions/s1'))).toBe(true), { timeout: 5000 })
    const feed = feeds.filter(f => f.url.includes('/sessions/s1')).at(-1)!
    let seq = 4
    const say = async (ev: Record<string, unknown>) => {
      await act(async () => { feed.say({ seq: ++seq, turnId: 't2', ...ev }); await new Promise(r => setTimeout(r, 40)) })
    }
    for (const w of ['Hello ', 'from ', 'the ', 'model, ']) await say({ type: 'chunk', content: w })
    await waitFor(() => expect(text()).toContain('Hello from the model,'))

    // The endpoint goes: the words taken back, and piko's tries.
    await say({ type: 'retract' })
    for (const n of [1, 2, 3]) await say({ type: 'notice', content: tryAgain(n), recorded: true })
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
})
