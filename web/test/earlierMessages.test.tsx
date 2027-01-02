import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'

// A long piko chat is read from its end (its last 200 items); what came
// before is read a page at a time as the person scrolls up, finds or
// copies (session/earlierMessages.tsx). Before, nothing on the page asked
// for it and the Studio did not pass the daemon's routes on.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const turn = (n: number, asked = `Question ${n}`) => [
  { kind: 'user', text: asked, messageId: `m${n}`, turnId: `t${n}` },
  { kind: 'assistant', text: `Answer ${n}`, replyId: `m${n}`, turnId: `t${n}` },
  { kind: 'turn_end', turnId: `t${n}`, turnEnd: { durationMs: 1000, endedAt: now } },
]
/** The whole chat: pages of two turns, the last one the end that is read. */
const PAGES = [[...turn(1, 'Question 1 on the marmot'), ...turn(2)], [...turn(3), ...turn(4)], [...turn(5), ...turn(6)]]
const START = 12

let sid = 'e0'
let asked: string[]
let posts: { path: string; body: Record<string, unknown> }[]
/** What a read of a page answers in place of it. */
let refuse: { status: number; body: unknown } | null
const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })

class QuietSocket extends EventTarget {
  static readonly CONNECTING = 0; static readonly OPEN = 1; static readonly CLOSING = 2; static readonly CLOSED = 3
  readyState = 0
  onopen: ((e: Event) => void) | null = null
  constructor(readonly url: string) { super(); setTimeout(() => { this.readyState = 1; const e = new Event('open'); this.dispatchEvent(e); this.onopen?.(e) }, 5) }
  send() {}
  close() { this.readyState = 3 }
}

function studio() {
  vi.stubGlobal('WebSocket', QuietSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const url = new URL(req.url, 'http://studio.example')
    const base = `/api/code/machines/studio/sessions/${sid}`
    const session = {
      id: sid, machineId: 'studio', workspace: '/w', model: 'lab/coder', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 6, lastSeq: 3,
      history: PAGES[2], historyStart: START, historyPrefix: 'p12', earlier: { prompts: ['Question 1 on the marmot', 'Question 2', 'Question 3', 'Question 4'], imageSeq: 4 },
    }
    if (req.method === 'POST') posts.push({ path: url.pathname, body: JSON.parse(await req.text() || '{}') as Record<string, unknown> })
    switch (url.pathname) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...session, history: undefined }] })
      case base: return json(session)
      case `${base}/transcript`: return json({ tail: session, older: [] })
      case `${base}/images`: return json({ ref: 'img-1', mime: 'image/png' })
      case `${base}/history`: {
        asked.push(`history ${url.searchParams.get('before')} ${url.searchParams.get('prefix')}`)
        if (refuse) return json(refuse.body, refuse.status)
        const before = Number(url.searchParams.get('before'))
        return json({ items: PAGES[before / 6 - 1], start: before - 6, prefix: before > 6 ? `p${before - 6}` : '' })
      }
      case `${base}/search`:
        asked.push(`search ${url.searchParams.get('q')}`)
        return refuse ? json(refuse.body, refuse.status) : json({ matches: [0], truncated: false })
    }
    return json({})
  }))
}

beforeEach(() => {
  sid = `e${Number(sid.slice(1)) + 1}`; asked = []; posts = []; refuse = null; localStorage.clear(); studio()
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600)
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
async function open() {
  const v = render(
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ push: () => {}, replace: () => {} } as never}>
      <PWCodeSession machine="studio" sessionId={sid} username="alex" />
    </ChatProvider>)
  await waitFor(() => expect(screen.getByText('Answer 6')).toBeInTheDocument(), { timeout: 5000 })
  await settle()
  return v
}
/** The reader scrolls, at the top of what is drawn (jsdom lays nothing out). */
async function scrollUp(v: { container: HTMLElement }) {
  for (const e of v.container.querySelectorAll('.pwcode-main div')) fireEvent.scroll(e)
  await settle()
}
const FAILED = 'Earlier messages could not be read'

describe('the first messages of a long piko chat', () => {
  it('are read a page at a time as the person scrolls up, to the first', async () => {
    const v = await open()
    for (let i = 0; i < 4; i++) await scrollUp(v)
    expect(screen.getByText('Question 1 on the marmot')).toBeInTheDocument()
    const at = (t: string) => v.container.textContent!.indexOf(t)
    expect(['Question 1 on', 'Answer 2', 'Question 3', 'Answer 4', 'Question 5'].map(at)).toEqual(['Question 1 on', 'Answer 2', 'Question 3', 'Answer 4', 'Question 5'].map(at).sort((a, b) => a - b))
    // Each page once, and none past the first message.
    expect(asked).toEqual(['history 12 p12', 'history 6 p6'])
  }, 20000)

  for (const [status, who] of [[404, 'machine that does not know the route'], [501, 'platform that does not relay it']] as const) {
    it(`are left out as before on a ${who}, with no word of a failure`, async () => {
      refuse = { status, body: { title: 'No', status, detail: 'Not here.' } }
      const v = await open()
      await scrollUp(v)
      await scrollUp(v)
      expect(asked).toEqual(['history 12 p12'])
      expect(screen.queryByText(FAILED)).toBeNull()
      expect(screen.queryByText(/Not here/)).toBeNull()
      expect(screen.getByText('Question 5')).toBeInTheDocument()
    }, 20000)
  }

  it('say so where a page could not be read, and Try again reads it', async () => {
    refuse = { status: 502, body: { title: 'Bad Gateway', status: 502, detail: 'The machine did not answer.' } }
    const v = await open()
    await scrollUp(v)
    expect(screen.getByText(FAILED)).toBeInTheDocument()
    expect(screen.getByText(/The machine did not answer/)).toBeInTheDocument()
    refuse = null
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    await settle()
    expect(screen.queryByText(FAILED)).toBeNull()
    expect(screen.getByText('Question 3')).toBeInTheDocument()
  }, 20000)
})

it('numbers a new picture after those before the end that is read', async () => {
  vi.stubGlobal('createImageBitmap', async () => ({ width: 8, height: 8, close() {} }))
  URL.createObjectURL ??= () => 'blob:x'
  URL.revokeObjectURL ??= () => {}
  refuse = { status: 404, body: { status: 404 } }
  const v = await open()
  const input = v.container.querySelector<HTMLInputElement>('input[type=file]')!
  fireEvent.change(input, { target: { files: [new File([new Uint8Array([1, 2, 3])], 'seal.png', { type: 'image/png' })] } })
  await settle(600)
  const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
  fireEvent.change(box, { target: { value: 'And this one?' } })
  fireEvent.keyDown(box, { key: 'Enter' })
  await waitFor(() => expect(posts.some(p => p.path.endsWith('/messages'))).toBe(true), { timeout: 5000 })
  expect(String(posts.find(p => p.path.endsWith('/messages'))!.body.text)).toBe('And this one? [Image #5]')
}, 20000)
