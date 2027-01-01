import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { PikoSetupDialog } from '../src/components/PikoSetup'
import { forgetChat } from '../src/chatRecord'
import { PIKO_OFFER_EVENT, PIKO_SETUP_EVENT, readPikoOffer } from '../src/pwcode/pikoOffer'
import { forgetPikoGone, markPikoGone, saysPikoGone } from '../src/pwcode/pikoGoneMark'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const GONE = 'piko is not on this computer any more.'
const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const listed = { machineId: 'studio', id: 's1', name: 'notes', status: 'idle', workspace: '/w', createdAt: now, updatedAt: now, messageCount: 2 }
const detail = {
  id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 2, lastSeq: 2,
  history: [{ kind: 'user', text: 'What is in notes.txt?' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } }],
}
const record = [
  { id: 'u1', role: 'user', content: 'What is in notes.txt?', parentId: null, timestamp: now },
  { id: 'pwc-1', role: 'assistant', content: 'It says hello.', parentId: 'u1', timestamp: now, model: 'piko' },
]

/** The Studio: the offer as `offer` says now, the session's reads as
 *  `reads` says (ok, or piko gone); every ask of piko counted. */
/** A live feed that opens and stays open until closed (a daemon that
 *  answers), each kept to close as a dropped feed does. */
const feeds: FakeSocket[] = []
/** This computer's session feeds never open (the daemon stopped): each
 *  closes unopened. */
let refuse = false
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
    setTimeout(() => {
      if (this.readyState !== 0) return
      if (refuse && this.url.includes('/machines/studio/sessions/')) { this.readyState = 3; this.fire('close'); return }
      this.readyState = 1; this.fire('open')
    }, 5)
  }
  private fire(type: string) {
    const e = type === 'close' ? Object.assign(new Event('close'), { code: 1006, reason: '', wasClean: false }) : new Event(type)
    this.dispatchEvent(e)
    const h = (this as unknown as Record<string, ((e: Event) => void) | null>)[`on${type}`]
    h?.call(this, e)
  }
  send() {}
  close() { if (this.readyState === 3) return; this.readyState = 3; this.fire('close') }
}
/** The open feed of this computer's session s1 drops. */
function dropFeed() {
  const f = feeds.filter(f => f.readyState === 1 && f.url.includes('/machines/studio/sessions/s1/events')).pop()
  expect(f, 'an open feed of s1').toBeTruthy()
  f!.close()
}

type State = { offer: Record<string, unknown>; reads: 'ok' | 'gone'; sends?: 'ok' | 'gone'; offerReads?: number }
function studio(state: State) {
  const asked: string[] = []
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
    const url = new URL(req.url, 'http://studio.example')
    const path = url.pathname
    if (path === '/api/piko/offer') { state.offerReads = (state.offerReads ?? 0) + 1; return json(state.offer) }
    if (path === '/api/piko/install') return json(req.method === 'POST' ? { phase: 'download' } : { phase: 'done', version: 'v8.5.0' })
    if (path === '/api/chat/conversations/c1') return json({ id: 'c1', title: 'notes chat', pwcode: { session: 's1' }, messages: record })
    if (path.startsWith('/api/code/') || path.startsWith('/api/chat/pwcode/')) {
      asked.push(`${req.method} ${path}`)
      if (req.method === 'POST' && path === '/api/code/machines/studio/sessions/s1/messages') {
        if ((state.sends ?? state.reads) === 'gone') return json({ title: 'Service Unavailable', status: 503, detail: GONE, pikoGone: true }, 503)
        return json({ turnId: `t${asked.length}` })
      }
      // What only the session's view reads beside it says nothing of piko.
      if (state.reads === 'gone' && /\/(subagents|shells)$/.test(path)) return json({ title: 'Service Unavailable', status: 503 }, 503)
      if (state.reads === 'gone') return json({ title: 'Service Unavailable', status: 503, detail: GONE, pikoGone: true }, 503)
      switch (path) {
        case '/api/code/sessions': return json({ machines: [machine], sessions: [listed] })
        case '/api/code/machines/studio/sessions/s1': return json(detail)
        case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: detail.history.length })
      }
    }
    return json({})
  }))
  return asked
}

beforeEach(() => { localStorage.clear(); forgetChat('c1'); forgetPikoGone(); feeds.length = 0; refuse = false })

/** Whether "Reconnecting", or a raw error, ever showed while it ran. */
function watchFlash() {
  let seen = ''
  const look = () => { const m = /Reconnecting|ENOENT|spawn|daemon unreachable/.exec(document.body.textContent ?? ''); if (m && !seen) seen = m[0] }
  const o = new MutationObserver(look)
  o.observe(document.body, { subtree: true, childList: true, characterData: true })
  return () => { look(); o.disconnect(); return seen }
}
/** The chat's session shown, settled. */
async function settled() {
  await act(async () => { await new Promise(r => setTimeout(r, 600)) })
  await waitFor(() => expect(screen.getByText('It says hello.')).toBeInTheDocument(), { timeout: 5000 })
}
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const view = (on = 'studio', session = 's1') => render(
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine={on} sessionId={session} username="alex" />
  </ChatProvider>,
)
const MISSING = { state: 'missing', byHand: { command: 'curl -fsSL https://activate.example/cli/install.sh | bash' } }
const INSTALLED = { state: 'ready', signIn: 'endpoint', installed: { path: '/home/alex/.local/bin/pw', kind: 'pw', version: 'v8.5.0' }, ours: true }

describe('a piko chat once piko is not on this computer', () => {
  it('says so in one line with Install piko, keeps the chat and the words typed, asks piko nothing, and goes on once piko is back', async () => {
    const state: { offer: Record<string, unknown>; reads: 'ok' | 'gone' } = { offer: MISSING, reads: 'gone' }
    const asked = studio(state)
    await readPikoOffer()
    const flash = watchFlash()
    view()
    const line = await screen.findByTestId('piko-gone', {}, { timeout: 5000 })
    expect(line).toHaveTextContent(GONE)
    expect(flash()).toBe('')
    // What the chat held stays in view.
    expect(await screen.findByText('It says hello.', {}, { timeout: 5000 })).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent(/Reconnecting|ENOENT|spawn/)
    // Nothing more is asked of piko while it is gone.
    const before = asked.length
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(asked.slice(before)).toEqual([])
    // A message typed stays in the box when sent, nothing goes, and the
    // session is asked once more whether it answers.
    const box = screen.getByRole('textbox', { name: 'Message to this session' })
    fireEvent.change(box, { target: { value: 'hello after remove' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(asked.slice(before)).toEqual(['GET /api/code/machines/studio/sessions/s1']))
    await act(async () => { await new Promise(r => setTimeout(r, 300)) })
    expect(box).toHaveValue('hello after remove')
    expect(screen.getByTestId('piko-gone')).toBeInTheDocument()
    expect(asked.slice(before)).toHaveLength(1)
    // Install piko opens the install dialog, as everywhere.
    const opened = vi.fn()
    window.addEventListener(PIKO_SETUP_EVENT, opened)
    fireEvent.click(screen.getByRole('button', { name: 'Install piko' }))
    expect(opened).toHaveBeenCalledTimes(1)
    window.removeEventListener(PIKO_SETUP_EVENT, opened)
    // Installed: the same chat reads its session again, with the words
    // still in its box, and the line goes.
    state.offer = INSTALLED
    state.reads = 'ok'
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    await waitFor(() => expect(asked.slice(before).some(a => a.startsWith('GET /api/code/machines/studio/sessions/s1'))).toBe(true), { timeout: 5000 })
    expect(screen.getByRole('textbox', { name: 'Message to this session' })).toHaveValue('hello after remove')
  }, 20000)

  it('with the offer off, learns it from the server and says the line alone', async () => {
    const asked = studio({ offer: { state: 'hidden' }, reads: 'gone' })
    view()
    const line = await screen.findByTestId('piko-gone', {}, { timeout: 5000 })
    expect(line).toHaveTextContent(GONE)
    expect(screen.queryByRole('button', { name: 'Install piko' })).toBeNull()
    const before = asked.length
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(asked.slice(before)).toEqual([])
  }, 15000)

  it('says nothing of it for a session on another machine, which has its own piko', async () => {
    studio({ offer: MISSING, reads: 'ok' })
    view('cluster-a')
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    expect(screen.queryByTestId('piko-gone')).toBeNull()
  })

  it('goes on where pw is not found and its piko answers: one ask, no line, no flash', async () => {
    const asked = studio({ offer: MISSING, reads: 'ok' })
    await readPikoOffer()
    const flash = watchFlash()
    view()
    await settled()
    await act(async () => { await new Promise(r => setTimeout(r, 1000)) })
    expect(screen.queryByTestId('piko-gone')).toBeNull()
    expect(asked.filter(a => a === 'GET /api/code/machines/studio/sessions/s1').length).toBeGreaterThan(0)
    expect(flash()).toBe('')
  }, 15000)

  it('goes on when its feed closes where pw is not found and its piko answers', async () => {
    const asked = studio({ offer: MISSING, reads: 'ok' })
    await readPikoOffer()
    view()
    await settled()
    const before = asked.length
    const flash = watchFlash()
    act(() => { dropFeed() })
    await waitFor(() => expect(asked.slice(before)).toContain('GET /api/code/machines/studio/sessions/s1'))
    await act(async () => { await new Promise(r => setTimeout(r, 1000)) })
    expect(screen.queryByTestId('piko-gone')).toBeNull()
    await settled()
    expect(flash()).toBe('')
    // One ask for that close, and no more by itself.
    await act(async () => { await new Promise(r => setTimeout(r, 1000)) })
    expect(asked.slice(before).filter(a => a === 'GET /api/code/machines/studio/sessions/s1').length).toBeLessThanOrEqual(2)
  }, 15000)

  it('says the line when its feed closes and the session read says piko is gone, with nothing between', async () => {
    const state: { offer: Record<string, unknown>; reads: 'ok' | 'gone' } = { offer: MISSING, reads: 'ok' }
    studio(state)
    await readPikoOffer()
    view()
    await settled()
    state.reads = 'gone'
    const flash = watchFlash()
    act(() => { dropFeed() })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toHaveTextContent(GONE)
    expect(screen.getByRole('button', { name: 'Install piko' })).toBeInTheDocument()
    expect(flash()).toBe('')
  }, 15000)

  it("is of the chat the server said it for: a session on the other daemon goes on", async () => {
    studio({ offer: MISSING, reads: 'ok' })
    act(() => { markPikoGone({ session: 'other' }) })
    view()
    await settled()
    expect(screen.queryByTestId('piko-gone')).toBeNull()
  }, 15000)

  it("goes on at once where the chat's stream said piko is gone, and a send then finds it answers", async () => {
    const asked = studio({ offer: MISSING, reads: 'ok' })
    await readPikoOffer()
    view()
    await settled()
    // The chat's stream said so (adapter.ts), with its session asked already.
    act(() => { markPikoGone({ conversation: 'c1' }) })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toBeInTheDocument()
    const before = asked.length
    send('are you there?')
    await waitFor(() => expect(asked.slice(before)).toContain('GET /api/code/machines/studio/sessions/s1'))
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 2000 })
  }, 15000)

  it('reads the flag from a problem or a stream error, and nothing else', () => {
    expect(saysPikoGone({ detail: GONE, pikoGone: true })).toBe(true)
    expect(saysPikoGone({ message: GONE, kind: 'pwcode', pikoGone: true })).toBe(true)
    expect(saysPikoGone({ message: GONE })).toBe(false)
    expect(saysPikoGone(null)).toBe(false)
  })
})

/** How often the words that piko is gone show on the page. */
const goneSaid = () => (document.body.textContent ?? '').split(GONE).length - 1
/** Types words in the session's box and sends them. */
function send(words: string) {
  const box = screen.getByRole('textbox', { name: 'Message to this session' })
  fireEvent.change(box, { target: { value: words } })
  fireEvent.keyDown(box, { key: 'Enter' })
}

describe('a piko chat in view as piko goes, with the offer the page read before', () => {
  it('Remove piko with the chat open: its feed closes, the offer turns missing, and it shows the line with Install piko and no "Reconnecting"', async () => {
    const state: State = { offer: INSTALLED, reads: 'ok' }
    const asked = studio(state)
    await readPikoOffer()
    view()
    await settled()
    // Remove: piko stops, and its feed closes while the page's offer still
    // says installed; the reconnects never open.
    state.reads = 'gone'
    refuse = true
    act(() => { dropFeed() })
    await act(async () => { await new Promise(r => setTimeout(r, 500)) })
    // Settings reads the offer again: piko is not here.
    state.offer = MISSING
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toHaveTextContent(GONE)
    expect(screen.getByRole('button', { name: 'Install piko' })).toBeInTheDocument()
    const flash = watchFlash()
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(flash()).toBe('')
    expect(document.body).not.toHaveTextContent(/Reconnecting/)
    expect(screen.getByText('It says hello.')).toBeInTheDocument()
  }, 20000)

  it('pw deleted by hand and its daemon stopped: a send refused with pikoGone reads the offer once and shows the line with Install piko, the words kept, no other notice; and nothing is left once piko is back', async () => {
    const state: State = { offer: INSTALLED, reads: 'ok' }
    studio(state)
    await readPikoOffer()
    view()
    await settled()
    // pw goes by hand, then its daemon stops: the page is not told.
    state.offer = MISSING
    state.reads = 'gone'
    refuse = true
    act(() => { dropFeed() })
    await act(async () => { await new Promise(r => setTimeout(r, 500)) })
    const reads = state.offerReads ?? 0
    send('And the shipment notes?')
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toHaveTextContent(GONE)
    expect(await screen.findByRole('button', { name: 'Install piko' }, { timeout: 5000 })).toBeInTheDocument()
    const flash = watchFlash()
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(state.offerReads).toBe(reads + 1)
    expect(goneSaid()).toBe(1)
    expect(screen.getByRole('textbox', { name: 'Message to this session' })).toHaveValue('And the shipment notes?')
    expect(flash()).toBe('')
    expect(document.body).not.toHaveTextContent(/Reconnecting/)
    // Installed again: the line goes, nothing is left, and piko answers.
    state.offer = INSTALLED
    state.reads = 'ok'
    refuse = false
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    await settled()
    send('Still there?')
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    expect(goneSaid()).toBe(0)
  }, 25000)

  it('pw deleted by hand while its daemon answers: a send goes, and no line', async () => {
    const state: State = { offer: INSTALLED, reads: 'ok' }
    const asked = studio(state)
    await readPikoOffer()
    view()
    await settled()
    state.offer = MISSING
    send('And the shipment notes?')
    await waitFor(() => expect(asked).toContain('POST /api/code/machines/studio/sessions/s1/messages'))
    await act(async () => { await new Promise(r => setTimeout(r, 1000)) })
    expect(screen.queryByTestId('piko-gone')).toBeNull()
    expect(goneSaid()).toBe(0)
  }, 15000)
})

describe('Install piko from the line', () => {
  const OFFERED = { ...MISSING, install: { version: 'v8.5.0', size: 1000, from: 'https://activate.example/cli/pw', to: '/home/alex/.local/bin/pw', kind: 'pw' } }
  const page = () => render(
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
      <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
      <PikoSetupDialog />
    </ChatProvider>,
  )
  const box = () => screen.getByRole('textbox', { name: 'Message to this session' })

  it("gives the chat's box the focus again once Done closes the dialog, with what was typed in it", async () => {
    const state: State = { offer: OFFERED, reads: 'gone' }
    studio(state)
    await readPikoOffer()
    page()
    await screen.findByTestId('piko-gone', {}, { timeout: 5000 })
    fireEvent.change(box(), { target: { value: 'still typed' } })
    fireEvent.click(screen.getByRole('button', { name: 'Install piko' }))
    const dialog = await screen.findByTestId('piko-setup-dialog', {}, { timeout: 5000 })
    state.offer = INSTALLED
    state.reads = 'ok'
    fireEvent.click(await within(dialog).findByRole('button', { name: /^Install/ }, { timeout: 5000 }))
    fireEvent.click(await screen.findByRole('button', { name: 'Done' }, { timeout: 5000 }))
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    await waitFor(() => expect(document.activeElement).toBe(box()), { timeout: 5000 })
    expect(box()).toHaveValue('still typed')
  }, 20000)

  it("gives it back where the dialog is closed with Escape, piko still gone", async () => {
    studio({ offer: OFFERED, reads: 'gone' })
    await readPikoOffer()
    page()
    await screen.findByTestId('piko-gone', {}, { timeout: 5000 })
    fireEvent.click(screen.getByRole('button', { name: 'Install piko' }))
    const dialog = await screen.findByTestId('piko-setup-dialog', {}, { timeout: 5000 })
    fireEvent.keyDown(dialog, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByTestId('piko-setup-dialog')).toBeNull(), { timeout: 5000 })
    await waitFor(() => expect(document.activeElement).toBe(box()), { timeout: 5000 })
  }, 15000)
})

describe('where the server says piko is gone and the offer goes on naming pw', () => {
  /** Offer and session reads over 2.5 s, once the first 1.5 s are past. */
  // Plain timers, not act, which never ends while the page asks without end.
  async function readsWhileStill(state: State, asked: string[]) {
    await new Promise(r => setTimeout(r, 1500))
    const offer = state.offerReads ?? 0
    const session = asked.length
    await new Promise(r => setTimeout(r, 2500))
    expect({ offer: (state.offerReads ?? 0) - offer, session: asked.length - session }).toEqual({ offer: 0, session: 0 })
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
  }

  it('ends where the offer names a pw.exe the Studio does not run (Windows), with the line and the way to choose it', async () => {
    const NOT_USED = { state: 'no-model', activateOnly: true, notUsed: true, installed: { path: 'C:\\Users\\alex\\AppData\\Local\\Programs\\pw\\pw.exe', kind: 'pw', version: 'v8.5.0' } }
    const state: State = { offer: NOT_USED, reads: 'gone' }
    const asked = studio(state)
    await readPikoOffer()
    view()
    await readsWhileStill(state, asked)
    expect(screen.getByTestId('piko-gone')).toHaveTextContent(GONE)
    fireEvent.click(screen.getByRole('button', { name: 'Choose it in Settings' }))
    expect(location.hash).toBe('#view=settings:accounts?open=activate')
  }, 15000)

  it('ends where pw is found and will not start (its interpreter gone), with the line alone', async () => {
    const state: State = { offer: INSTALLED, reads: 'gone' }
    const asked = studio(state)
    await readPikoOffer()
    view()
    await readsWhileStill(state, asked)
    expect(screen.getByTestId('piko-gone')).toHaveTextContent(GONE)
    expect(screen.queryByRole('button', { name: /Install piko|Choose it/ })).toBeNull()
    // A send asks once, and the chat stays as it is.
    const before = asked.length
    send('anyone?')
    await act(async () => { await new Promise(r => setTimeout(r, 800)) })
    expect(asked.slice(before)).toEqual(['GET /api/code/machines/studio/sessions/s1'])
    expect(screen.getByTestId('piko-gone')).toBeInTheDocument()
    // Opened again: asked once, and as it was.
    cleanup()
    const reopened = asked.length
    view()
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toBeInTheDocument()
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(asked.slice(reopened)).toEqual(['GET /api/code/machines/studio/sessions/s1'])
    // Another pw named (installed again, a new version): the session again.
    state.offer = { ...INSTALLED, installed: { ...INSTALLED.installed, version: 'v8.6.0' } }
    state.reads = 'ok'
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    await settled()
  }, 20000)
})
