import { Activity } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { OLD_COPY, PWCodeSession } from '../src/pwcode/PWCodeSession'
import { readPikoOffer } from '../src/pwcode/pikoOffer'
import { heldAnswer, heldTry, heldWhile } from '../src/pwcode/session/heldSends'
import { KEPT_NOT_KNOWN, setKeptAsk } from '../src/pwcode/session/keptUntilAnswer'
import { forgetEngines, readEngine } from '../src/chatEngine'

// A message from a piko chat's session view is the page's alone until its
// send ends: tried again while no answer comes, or held while the Studio
// starts piko. A page reloaded or closed meanwhile lost it. Now its words
// are kept in the browser until the send ends, and the page that opens the
// chat again asks the Studio what the chat keeps of it: sent, or kept as
// not sent, it is let go; the chat having nothing, its words go back in the
// box with a line. One that may have reached piko is looked for in piko's
// transcript first. With no reload nothing changes: words a refused send
// put back in the box are there once, with no line at the next load.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

vi.setConfig({ testTimeout: 20000 })

const KEY = 'studio.pwcode.held'
/** Someone signed in, where heldByPerson.test.tsx runs these tests again as
 *  them; else no one, as on a Studio of one. */
const heldAs = (globalThis as { heldAs?: string }).heldAs
const NOT_SENT = 'This message was not sent: the page was closed before it went. It is back in the box.'
const REFUSED = 'piko did not start on this computer, so this was not sent.'
const STALL = 'piko on this computer is not answering now. It may be busy, or the computer may have just woken up. Try again in a moment.'
const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1', sendIds: true }

/** How piko's daemon answers a message: taken, refused as not running
 *  (nothing went), no answer (502, it may have landed), or none yet. */
let answer: 'take' | 'refuse' | 'lost' | 'hang' | 'took-lost' | 'silent'
/** A message the daemon takes goes in its session's transcript. */
let shows: boolean
/** Reads of the session's transcript wait for this, where set; how many wait. */
let readGate: Promise<void> | null = null
let gated = 0
/** The messages the daemon took, and the names of every try. */
let got: string[]
let tries: string[]
/** What the chat keeps of each name, as the Studio says it. */
let kept: Record<string, string>
/** The user messages of piko's transcript, besides the first. */
let inTranscript: string[]
/** Messages piko holds in its queue, the session running. */
let queuedInPiko: string[]
/** What the chat keeps of each name once it was asked (then asked again). */
let keptNext: Record<string, string>
let asked: string[]
/** How many asks the Studio fails next (it restarts, say), and which ask
 *  (by its number) it fails. */
let failAsks: number
let failAsk: number
/** From which ask (by its number) on the Studio fails every ask. */
let failFrom: number
/** piko's feeds, as the page opened them. */
let sockets: FakeSocket[] = []
/** Each test's own chat. */
let chatN = 0
let CHAT = 'c1'
/** The chat's session: another for a test whose view must not find one an earlier test drew. */
let SID = 's1'

/** piko's feed: it opens, unless piko does not answer. */
let feedOpens: boolean
/** The session's reads get no answer (502): its view cannot draw it. */
let readsFail: boolean
/** The chat bar's engine read says piko is not answering now (a stall). */
let engineStalled = false
/** Only the Studio's own endpoint answers: the account's daemon does not. */
let accountSilent = false
/** The Studio still says piko answers, as it kept, except to a fresh ask (check=1). */
let engineKept = false
/** The chat's own record of its turns, as the Studio keeps it. */
let recordMessages: unknown[] = []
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
    sockets.push(this)
    setTimeout(() => { if (feedOpens && this.readyState === 0) { this.readyState = 1; this.fire(new Event('open')) } }, 5)
  }
  private fire(e: Event) {
    this.dispatchEvent(e)
    const h = (this as unknown as Record<string, ((e: Event) => void) | null>)[`on${e.type}`]
    h?.call(this, e)
  }
  send() {}
  say(ev: Record<string, unknown>) { this.fire(new MessageEvent('message', { data: JSON.stringify(ev) })) }
  close() { if (this.readyState === 3) return; this.readyState = 3; this.fire(Object.assign(new Event('close'), { code: 1000, reason: '', wasClean: true })) }
}

/** Ends the try under way where piko had not answered yet: taken. */
let release: () => void

function studio() {
  shows = false; readGate = null; gated = 0; answer = 'take'; got = []; tries = []; kept = {}; keptNext = {}; inTranscript = []; queuedInPiko = []; asked = []; failAsks = 0; failAsk = 0; failFrom = 0; sockets = []; feedOpens = true; readsFail = false; engineStalled = false; accountSilent = false; engineKept = false; recordMessages = []; forgetEngines(); release = () => {}
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
    const url = new URL(req.url, 'http://studio.example')
    // Read as the browser's fetch reads it: the request's body is used.
    const body = req.method === 'POST' ? await req.json().catch(() => ({})) as Record<string, unknown> : {}
    const history = [{ kind: 'user', text: 'alpha one' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } },
      ...inTranscript.map(text => ({ kind: 'user', text, at: now }))]
    const detail = { id: SID, machineId: 'studio', workspace: '/w', model: 'm', status: queuedInPiko.length ? 'running' : 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: history.length, lastSeq: history.length, history,
      ...(queuedInPiko.length ? { turnId: 'tq', turnStartedAt: now, queued: queuedInPiko.map((text, i) => ({ text, turnId: `tq${i + 1}` })) } : {}) }
    if (readsFail && req.method === 'GET' && url.pathname.startsWith(`/api/code/machines/studio/sessions/${SID}`)) return json({ title: 'Bad Gateway', status: 502, detail: 'piko on this computer is not answering now.' }, 502)
    switch (url.pathname) {
      case '/api/chat/engine':
        if (engineKept && url.searchParams.get('check') !== '1') return json({ setting: 'auto', default: 'pwcode', current: 'pwcode', answered: true, pwcode: true, reason: null })
        return json({ setting: 'auto', default: 'pwcode', current: 'pwcode', answered: true, pwcode: !engineStalled, reason: engineStalled ? 'piko on this computer is not answering now.' : null, ...(engineStalled ? { stalled: true } : {}), ...(accountSilent ? { activateWhy: 'piko on this computer is not answering now.' } : {}) })
      case '/api/config': return json(heldAs ? { signIn: true, user: { id: `id-${heldAs}`, username: heldAs } } : {})
      case '/api/piko/offer': return json({ state: 'ready', signIn: 'endpoint', installed: { path: '/home/alex/.local/bin/pw', kind: 'pw', version: 'v8.5.0' }, ours: true })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail, history: undefined, messageCount: history.length }] })
      case `/api/code/machines/studio/sessions/${SID}`: return json(detail)
      case `/api/code/machines/studio/sessions/${SID}/transcript`:
        if (readGate) { gated++; await readGate }
        return json({ tail: detail, from: 0, total: history.length })
      case `/api/code/machines/studio/sessions/${SID}/messages`:
        tries.push(String(body.sendId ?? ''))
        if (answer === 'hang') return new Promise<Response>(r => { release = () => { got.push(String(body.text)); r(json({ turnId: 't9', queued: false })) } })
        if (answer === 'refuse') return json({ title: 'Service Unavailable', status: 503, detail: REFUSED, code: 'piko_not_running' }, 503)
        if (answer === 'silent') return json({ title: 'Service Unavailable', status: 503, detail: STALL }, 503)
        if (answer === 'lost') return json({ title: 'Bad Gateway', status: 502, detail: 'piko on this computer is not answering now.' }, 502)
        // Taken, and piko went silent before it answered.
        if (answer === 'took-lost') { got.push(String(body.text)); if (shows) inTranscript.push(String(body.text)); return json({ title: 'Bad Gateway', status: 502, detail: 'piko on this computer is not answering now.' }, 502) }
        got.push(String(body.text))
        if (shows) inTranscript.push(String(body.text))
        return json({ turnId: `t${got.length + 1}`, queued: false })
      case `/api/chat/pwcode/${CHAT}/sends`:
        asked.push(url.searchParams.get('ids') ?? '')
        if (failAsks > 0 || asked.length === failAsk || (failFrom > 0 && asked.length >= failFrom)) { failAsks = Math.max(0, failAsks - 1); return json({ title: 'Bad Gateway', status: 502 }, 502) }
        try { return json(Object.fromEntries((url.searchParams.get('ids') ?? '').split(',').map(id => [id, kept[id] ?? 'none']))) } finally { kept = { ...kept, ...keptNext }; keptNext = {} }
      case `/api/chat/conversations/${CHAT}`: return json({ id: CHAT, title: 't', pwcode: { session: SID }, messages: recordMessages })
      case `/api/code/machines/studio/sessions/${SID}/palette`: return json({ commands: [{ name: 'help' }], prompts: [], notListed: [] })
      default: return json({})
    }
  }))
}

const adapter = {
  conversations: {
    list: async () => [],
    get: async () => ({ id: 'c1', title: 't', messages: [], activeBranchId: null }),
    create: async () => ({ id: 'c1', title: 't' }),
    rename: async () => {}, remove: async () => {},
  },
  models: { list: async () => ({ models: [{ id: 'm', name: 'm' }], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: () => new Promise(() => {}),
} as unknown as ChatAdapter

const wrap = (view: boolean) => (
  <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
    {view && <PWCodeSession conversationId={CHAT} machine="studio" sessionId={SID} username="alex" />}
  </ChatProvider>
)
let page: ReturnType<typeof render>
const settle = (ms = 150) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const said = (text: string) => (document.body.textContent ?? '').split(text).length - 1
async function open() {
  await readPikoOffer()
  page = render(wrap(true))
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await settle(300)
}
/** The page goes, as a reload or a closed window: the view with it. */
async function close() {
  page.rerender(wrap(false))
  await settle()
  page.unmount()
}
async function send(text: string) {
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await settle()
}
const held = () => JSON.parse(localStorage.getItem(KEY) ?? '[]') as { sendId: string; text: string; landed: boolean; chat: string }[]
/** What a page that went left behind. */
function left(e: { sendId: string; text: string; landed: boolean; pictures?: number; had?: number[]; hadElse?: number }) {
  localStorage.setItem(KEY, JSON.stringify([...held(), { chat: CHAT, machine: 'studio', session: 's1', pictures: 0, at: Date.now() - 1000, page: 'gone-page', ...e }]))
}

beforeEach(() => { localStorage.clear(); sessionStorage.clear(); CHAT = `c${++chatN}`; SID = 's1'; studio() })
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('a message from a piko chat whose page goes before its send ends', () => {
  it('is kept in the browser while its send is under way, and let go of once it is sent', async () => {
    await open()
    answer = 'hang'
    await send('keep these words')
    await waitFor(() => expect(held().map(e => e.text)).toEqual(['keep these words']), { timeout: 3000 })
    expect(held()[0]).toMatchObject({ chat: CHAT, landed: true, sendId: tries[0] })
    // Its session drawn, the view shows the message: no line for it.
    expect(screen.queryByTestId('held-going')).toBeNull()
    await act(async () => { release() })
    await waitFor(() => expect(held()).toEqual([]), { timeout: 3000 })
    expect(got).toEqual(['keep these words'])
  })

  it('is let go of when its send ends with the words back in the box, and the next load says nothing', async () => {
    await open()
    answer = 'refuse'
    await send('not this time')
    await waitFor(() => expect(box().value).toBe('not this time'), { timeout: 5000 })
    await settle(300)
    expect(held()).toEqual([])
    await close()
    await open()
    await settle(500)
    expect(said(NOT_SENT)).toBe(0)
    expect(box().value).toBe('not this time')
  })

  it('that the chat has nothing of comes back in the box with a line', async () => {
    left({ sendId: 'n-1', text: 'the words of a closed page', landed: false })
    await open()
    await waitFor(() => expect(box().value).toBe('the words of a closed page'), { timeout: 5000 })
    expect(screen.getByTestId('held-not-sent').textContent).toBe(NOT_SENT)
    expect(asked).toEqual(['n-1'])
    expect(held()).toEqual([])
    // Asked once: the line dismissed, the next load has nothing to say, and
    // the words are in the box once.
    fireEvent.click(within(screen.getByTestId('held-not-sent')).getByRole('button'))
    await close()
    await open()
    await settle(500)
    expect(said(NOT_SENT)).toBe(0)
    expect(asked).toEqual(['n-1'])
    expect(box().value).toBe('the words of a closed page')
  })

  it('keeps its line when the view is drawn again, with the words once, until the chat sends', async () => {
    left({ sendId: 'n-2', text: 'once only', landed: false })
    await open()
    await waitFor(() => expect(box().value).toBe('once only'), { timeout: 5000 })
    page.rerender(wrap(false))
    await settle()
    page.rerender(wrap(true))
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await settle(500)
    expect(screen.getByTestId('held-not-sent').textContent).toBe(NOT_SENT)
    expect(box().value).toBe('once only')
    expect(asked).toEqual(['n-2'])
    await send('once only')
    await waitFor(() => expect(got).toEqual(['once only']), { timeout: 5000 })
    expect(screen.queryByTestId('held-not-sent')).toBeNull()
  })

  it('that the chat keeps as sent, or as not sent, is let go of with nothing in the box', async () => {
    left({ sendId: 's-1', text: 'it went', landed: true })
    left({ sendId: 'k-1', text: 'kept with Retry', landed: true })
    kept = { 's-1': 'sent', 'k-1': 'kept' }
    await open()
    await waitFor(() => expect(asked).toEqual(['s-1,k-1']), { timeout: 5000 })
    await settle(500)
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
    expect(held()).toEqual([])
    expect(screen.queryByTestId('held-not-sent')).toBeNull()
  })

  it('that the chat keeps as not sent is in sight while piko does not answer, not in the box', async () => {
    left({ sendId: 'k-2', text: 'kept while piko is down', landed: false })
    kept = { 'k-2': 'kept' }
    feedOpens = false
    await open()
    await waitFor(() => expect(screen.getByTestId('held-not-sent').textContent).toContain('"kept while piko is down"'), { timeout: 5000 })
    expect(screen.getByTestId('held-not-sent').textContent).toContain('once piko runs')
    expect(box().value).toBe('')
    // Kept until the session answers, so a reload meanwhile says it again.
    expect(held()).toHaveLength(1)
    fireEvent.click(within(screen.getByTestId('held-not-sent')).getByRole('button'))
    await close()
    asked = []
    await open()
    await waitFor(() => expect(screen.getByTestId('held-not-sent').textContent).toContain('"kept while piko is down"'), { timeout: 5000 })
    expect(asked).toEqual(['k-2'])
    expect(box().value).toBe('')
  })

  it('that may have reached piko is not called not sent where piko has it', async () => {
    left({ sendId: 'l-1', text: 'maybe it landed', landed: true })
    inTranscript = ['maybe it landed']
    await open()
    await waitFor(() => expect(held()).toEqual([]), { timeout: 5000 })
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
  })

  it('that may have reached piko comes back in the box where piko does not have it', async () => {
    left({ sendId: 'l-2', text: 'it did not land', landed: true })
    await open()
    await waitFor(() => expect(box().value).toBe('it did not land'), { timeout: 5000 })
    expect(said(NOT_SENT)).toBe(1)
    expect(held()).toEqual([])
  })

  it('that may have reached piko waits while piko does not answer', async () => {
    left({ sendId: 'l-3', text: 'not known yet', landed: true })
    feedOpens = false
    await open()
    await settle(1000)
    expect(asked).toEqual(['l-3'])
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
    expect(held()).toHaveLength(1)
  })

  it('says its pictures were not kept', async () => {
    left({ sendId: 'p-1', text: 'with a picture', landed: false, pictures: 1 })
    await open()
    await waitFor(() => expect(box().value).toBe('with a picture'), { timeout: 5000 })
    expect(said('Its pictures were not kept; attach them again.')).toBe(1)
  })

  it('that may have reached piko is not taken for a message that only holds its words', async () => {
    // "ok" stands in "look at the token file": piko does not have it.
    left({ sendId: 'p-1', text: 'ok', landed: true })
    inTranscript = ['look at the token file']
    await open()
    await waitFor(() => expect(box().value).toBe('ok'), { timeout: 5000 })
    expect(said(NOT_SENT)).toBe(1)
    expect(held()).toEqual([])
  })

  it('that may have reached piko is not taken for the same words sent before it', async () => {
    // "continue" was in the session at index 3 when this one was first tried.
    left({ sendId: 'p-2', text: 'continue', landed: true, had: [3] })
    inTranscript = ['continue']
    await open()
    await waitFor(() => expect(box().value).toBe('continue'), { timeout: 5000 })
    expect(said(NOT_SENT)).toBe(1)
  })

  it('that may have reached piko is found where piko has it once more than before', async () => {
    left({ sendId: 'p-3', text: 'continue', landed: true, had: [3] })
    inTranscript = ['continue', 'continue']
    await open()
    await waitFor(() => expect(held()).toEqual([]), { timeout: 5000 })
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
  })

  it('keeps, with a send, how many times the session had its words before it', async () => {
    inTranscript = ['continue']
    await open()
    answer = 'hang'
    await send('continue')
    await waitFor(() => expect(held()).toHaveLength(1), { timeout: 5000 })
    expect(held()[0]).toMatchObject({ text: 'continue', had: [3], hadElse: 0 })
    release()
    await waitFor(() => expect(held()).toEqual([]), { timeout: 5000 })
  })

  it('that piko holds in its queue is not said to be not sent', async () => {
    left({ sendId: 'q-1', text: 'after this turn', landed: true })
    queuedInPiko = ['after this turn']
    await open()
    await waitFor(() => expect(held()).toEqual([]), { timeout: 5000 })
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
  })

  it('that may have reached piko is in sight while piko does not answer, not said to be not sent', async () => {
    left({ sendId: 'u-1', text: 'did it get this', landed: true })
    feedOpens = false
    await open()
    await waitFor(() => expect(screen.getByTestId('held-not-sent').textContent).toContain('"did it get this"'), { timeout: 5000 })
    expect(screen.getByTestId('held-not-sent').textContent).toContain('comes back to the box')
    expect(said(NOT_SENT)).toBe(0)
    expect(box().value).toBe('')
    expect(held()).toHaveLength(1)
  })

  it('is asked about again before its words go back', async () => {
    // Kept as not sent by the time piko answers: the card has it, not the box.
    left({ sendId: 'a-1', text: 'kept meanwhile', landed: true })
    keptNext = { 'a-1': 'kept' }
    await open()
    await waitFor(() => expect(asked).toEqual(['a-1', 'a-1']), { timeout: 5000 })
    await settle(300)
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
    expect(held()).toEqual([])
  })

  it('waits while the Studio still sends it', async () => {
    left({ sendId: 'g-1', text: 'still going', landed: false })
    kept = { 'g-1': 'going' }
    keptNext = { 'g-1': 'none' }
    await open()
    await settle(500)
    expect(box().value).toBe('')
    expect(screen.getByTestId('held-not-sent').textContent).toContain('"still going"')
    expect(said(NOT_SENT)).toBe(0)
    await waitFor(() => expect(box().value).toBe('still going'), { timeout: 8000 })
    expect(asked).toEqual(['g-1', 'g-1'])
  })

  it('that was still on its way is looked for in piko again before its words go back', async () => {
    // Asked: nothing; piko looked at, asked again: on its way; then nothing,
    // and piko is looked at once more before the words go back.
    left({ sendId: 'r-1', text: 'look again', landed: true })
    keptNext = { 'r-1': 'going' }
    await open()
    await waitFor(() => expect(asked.length).toBeGreaterThanOrEqual(2), { timeout: 5000 })
    keptNext = {}
    kept = {}
    await waitFor(() => expect(box().value).toBe('look again'), { timeout: 8000 })
    expect(asked).toEqual(['r-1', 'r-1', 'r-1', 'r-1'])
  })

  it('comes back once when the chat is left and opened again while it waits', async () => {
    // Chats stay drawn, hidden, while another is open (Activity): the wait
    // from before the switch does not give the words back beside the new one.
    const shown = (mode: 'visible' | 'hidden') => (
      <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
        <Activity mode={mode}><PWCodeSession conversationId={CHAT} machine="studio" sessionId="s1" username="alex" /></Activity>
      </ChatProvider>
    )
    left({ sendId: 'v-1', text: 'only once please', landed: true })
    kept = { 'v-1': 'going' }
    await readPikoOffer()
    page = render(shown('visible'))
    await waitFor(() => expect(asked.length).toBeGreaterThan(0), { timeout: 5000 })
    await settle(300)
    page.rerender(shown('hidden')); await settle(200)
    page.rerender(shown('visible')); await settle(600)
    kept = {}
    await waitFor(() => expect(box().value).toContain('only once please'), { timeout: 10000 })
    await settle(4000)
    expect(box().value).toBe('only once please')
    expect(said(NOT_SENT)).toBe(1)
    page.unmount()
  })

  it('is asked about again, a while later, where the ask before its words go back fails', async () => {
    // Nothing kept; piko looked at, then the ask before the words go back
    // fails (the Studio restarting): asked again by itself.
    left({ sendId: 'f-1', text: 'ask me again', landed: true })
    failAsk = 2
    await open()
    await waitFor(() => expect(box().value).toBe('ask me again'), { timeout: 10000 })
    expect(said(NOT_SENT)).toBe(1)
    expect(asked.length).toBe(3)
  })

  it('is looked for in piko again where the ask before its words go back fails, and let go of where piko has it by then', async () => {
    left({ sendId: 'h-1', text: 'reached piko meanwhile', landed: true })
    failAsk = 2
    await open()
    await waitFor(() => expect(asked.length).toBe(2), { timeout: 5000 })
    // piko took it while the Studio did not answer; the view reads it again.
    inTranscript = ['reached piko meanwhile']
    await act(async () => { sockets.at(-1)?.say({ type: 'history_changed', seq: 1000 }) })
    await settle(6000)
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
    expect(screen.queryByTestId('held-not-sent')).toBeNull()
    expect(held()).toEqual([])
  })

  it('is looked for in piko’s queue again where the ask before its words go back fails', async () => {
    left({ sendId: 'h-2', text: 'queued meanwhile', landed: true })
    failAsk = 2
    await open()
    await waitFor(() => expect(asked.length).toBe(2), { timeout: 5000 })
    queuedInPiko = ['queued meanwhile']
    await act(async () => { sockets.at(-1)?.say({ type: 'history_changed', seq: 1000 }) })
    await settle(6000)
    expect(box().value).toBe('')
    expect(said(NOT_SENT)).toBe(0)
    expect(held()).toEqual([])
  })

  it('stops asking where only the ask before its words go back fails, and leaves no line nothing takes away', async () => {
    left({ sendId: 'h-3', text: 'only that ask fails', landed: true })
    failFrom = 2
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      await open()
      for (let i = 0; i < 40; i++) await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
      const n = asked.length
      expect(n).toBeGreaterThan(3)
      expect(n).toBeLessThan(10)
      for (let i = 0; i < 20; i++) await act(async () => { await vi.advanceTimersByTimeAsync(60_000) })
      expect(asked.length).toBe(n)
      expect(box().value).toBe('')
      expect(screen.queryByTestId('held-not-sent')).toBeNull()
      expect(held()).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('leaves no line of a send waiting to be asked again once the chat is hidden', async () => {
    const shown = (mode: 'visible' | 'hidden') => (
      <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
        <Activity mode={mode}><PWCodeSession conversationId={CHAT} machine="studio" sessionId="s1" username="alex" /></Activity>
      </ChatProvider>
    )
    left({ sendId: 'h-4', text: 'hidden while waiting', landed: true })
    failFrom = 2
    await readPikoOffer()
    page = render(shown('visible'))
    await waitFor(() => expect(asked.length).toBe(2), { timeout: 5000 })
    page.rerender(shown('hidden')); await settle(200)
    page.unmount()
    page = render(wrap(true))
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    failFrom = 0
    await waitFor(() => expect(box().value).toBe('hidden while waiting'), { timeout: 8000 })
    expect(said(NOT_SENT)).toBe(1)
    expect(document.body.textContent).not.toContain('not known yet')
  })

  it('stops asking a while after the Studio does not answer, and keeps the words in the line', async () => {
    left({ sendId: 'f-2', text: 'never answered', landed: false })
    failAsks = 1000
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      await open()
      for (let i = 0; i < 40; i++) await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
      const n = asked.length
      expect(n).toBeGreaterThan(2)
      expect(n).toBeLessThan(10)
      for (let i = 0; i < 20; i++) await act(async () => { await vi.advanceTimersByTimeAsync(60_000) })
      expect(asked.length).toBe(n)
      expect(box().value).toBe('')
      expect(held()).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('of another chat is left for that chat', async () => {
    left({ sendId: 'o-1', text: 'another chat', landed: false })
    localStorage.setItem(KEY, JSON.stringify(held().map(e => ({ ...e, chat: 'another' }))))
    await open()
    await settle(500)
    expect(asked).toEqual([])
    expect(box().value).toBe('')
    expect(held()).toHaveLength(1)
  })

  it('of a window still open is left for that window, and taken up once that window went', async () => {
    // No locks in the browser: a window says it is open with its beat.
    left({ sendId: 'w-1', text: 'still going in another window', landed: true })
    localStorage.setItem(KEY, JSON.stringify(held().map(e => ({ ...e, page: 'open-page', beat: Date.now() }))))
    await open()
    await settle(500)
    expect(asked).toEqual([])
    expect(box().value).toBe('')
    expect(held()).toHaveLength(1)
    await close()
    // That window went (its pagehide), with nothing of the send kept.
    localStorage.setItem(KEY, JSON.stringify(held().map(e => ({ ...e, beat: 0, landed: false }))))
    await open()
    await waitFor(() => expect(box().value).toBe('still going in another window'), { timeout: 5000 })
    expect(asked).toEqual(['w-1'])
  })

  it('of a window that holds its lock is left for that window', async () => {
    Object.defineProperty(navigator, 'locks', { configurable: true, value: {
      request: () => new Promise(() => {}),
      query: async () => ({ held: [{ name: 'studio-page-open-page' }] }),
    } })
    try {
      left({ sendId: 'w-2', text: 'held by an open window', landed: false })
      left({ sendId: 'w-3', text: 'left by a closed window', landed: false })
      localStorage.setItem(KEY, JSON.stringify(held().map(e => (e.sendId === 'w-2' ? { ...e, page: 'open-page' } : e))))
      await open()
      await waitFor(() => expect(box().value).toBe('left by a closed window'), { timeout: 5000 })
      expect(asked).toEqual(['w-3'])
      expect(held().map(e => e.sendId)).toEqual(['w-2'])
    } finally {
      delete (navigator as unknown as Record<string, unknown>).locks
    }
  })
})

describe('the tries of a held send', () => {
  const tryOf = (sendId: string) => new Request('http://studio.example/api/code/machines/studio/sessions/s1/messages', { method: 'POST', body: JSON.stringify({ text: 'tried words', sendId }) })
  const problem = (status: number, v: Record<string, unknown>) => new Response(JSON.stringify({ status, ...v }), { status, headers: { 'Content-Type': 'application/problem+json' } })

  it('says whether its last try may have reached piko, read once the request has gone', async () => {
    let end!: () => void
    const send = heldWhile(CHAT, 'studio', 's1', () => new Promise<void>(r => { end = r }))
    const first = tryOf('t-1')
    await heldTry(first)
    await first.text()
    expect(held()).toMatchObject([{ sendId: 't-1', text: 'tried words', landed: true }])
    // Refused with nothing gone: not landed.
    await heldAnswer(first, problem(503, { detail: REFUSED, code: 'piko_not_running' }))
    expect(held()[0].landed).toBe(false)
    // Tried again, and no answer: it may have landed.
    const again = tryOf('t-1')
    await heldTry(again)
    await again.text()
    await heldAnswer(again, problem(502, { title: 'Bad Gateway', detail: 'no answer' }))
    expect(held()).toMatchObject([{ sendId: 't-1', landed: true }])
    end(); await send
    expect(held()).toEqual([])
  })

  it('keeps nothing of a send from no chat', async () => {
    const req = tryOf('t-2')
    await heldTry(req)
    expect(held()).toEqual([])
  })
})

describe.runIf(heldAs)('held while a person is signed in', () => {
  const own = () => (Storage.prototype as unknown as Record<symbol, Pick<Storage, 'getItem'>>)[Symbol.for('studio.storage.own')]

  it('is kept under their name, and goes out once', async () => {
    await open()
    answer = 'hang'
    await send('keep these words')
    await waitFor(() => expect(held().map(e => e.text)).toEqual(['keep these words']), { timeout: 3000 })
    expect(own().getItem.call(localStorage, KEY)).toBeNull()
    expect(own().getItem.call(localStorage, `studio.person:id-${heldAs}:${KEY}`)).toContain('keep these words')
    await act(async () => { release() })
    await waitFor(() => expect(held()).toEqual([]), { timeout: 3000 })
    expect(got).toEqual(['keep these words'])
  })
})

describe('a message sent while piko does not answer and its session cannot be drawn', () => {
  const GOING = 'Kept. It is sent when piko answers.'
  it('shows its words with a line until it is sent, once', async () => {
    SID = 's-silent'; readsFail = true; feedOpens = false
    await open()
    await waitFor(() => expect(screen.getByText('Try again')).toBeTruthy(), { timeout: 5000 })
    answer = 'hang'
    await send('words kept meanwhile')
    const line = await screen.findByTestId('held-going', {}, { timeout: 3000 })
    expect(line.textContent).toBe(`words kept meanwhile ${GOING}`)
    expect(box().value).toBe('')
    expect(said('words kept meanwhile')).toBe(1)
    // piko answers again: the send goes, and the session is read at once,
    // its words there in place of the line.
    readsFail = false; feedOpens = true; inTranscript = ['words kept meanwhile']
    await act(async () => { release() })
    await waitFor(() => expect(screen.queryByTestId('held-going')).toBeNull(), { timeout: 3000 })
    await waitFor(() => expect(screen.queryByText('Try again')).toBeNull(), { timeout: 1500 })
    expect(said('words kept meanwhile')).toBeGreaterThanOrEqual(1)
    expect(got).toEqual(['words kept meanwhile'])
  })

  it('is drawn by itself once the chat bar finds piko answering again', async () => {
    SID = 's-stalled'; readsFail = true; feedOpens = false; engineStalled = true
    await open()
    await act(async () => { await readEngine(CHAT) })
    await waitFor(() => expect(screen.getByText('Try again')).toBeTruthy(), { timeout: 5000 })
    await settle(500)
    // Both daemons answer again: the chat bar's next ask finds it, and the
    // session is read then, not at its next try seconds later, though the
    // Studio still keeps the account's daemon as not answering a while.
    readsFail = false; feedOpens = true; engineStalled = false; accountSilent = true
    await act(async () => { await readEngine(CHAT) })
    await waitFor(() => expect(screen.queryByText('Try again')).toBeNull(), { timeout: 1500 })
    expect(screen.getByText('It says hello.')).toBeTruthy()
  })
})

describe('a message to piko on this computer while piko gives it no answer', () => {
  const GOING = 'Kept. It is sent when piko answers.'
  let restore = () => {}
  beforeEach(() => { restore = setKeptAsk(50) })
  afterEach(() => restore())
  const sameName = () => expect(new Set(tries).size).toBe(1)

  it('is held, not handed back, and goes once under its name when piko answers', async () => {
    SID = 's-kept'; readsFail = true; feedOpens = false
    await open()
    answer = 'lost'
    await send('kept until piko answers')
    expect((await screen.findByTestId('held-going', {}, { timeout: 3000 })).textContent).toBe(`kept until piko answers ${GOING}`)
    // piko still gives no answer: the try is held; nothing more is sent.
    await settle(600)
    expect(tries).toHaveLength(1)
    expect(box().value).toBe('')
    expect(screen.getByTestId('held-going')).toBeTruthy()
    // piko answers again: the same request goes once more, and is taken.
    answer = 'take'; shows = true; readsFail = false; feedOpens = true
    await waitFor(() => expect(got).toEqual(['kept until piko answers']), { timeout: 3000 })
    expect(tries).toHaveLength(2)
    sameName()
    await waitFor(() => expect(screen.queryByTestId('held-going')).toBeNull(), { timeout: 3000 })
    await settle(300)
    expect(box().value).toBe('')
    expect(got).toEqual(['kept until piko answers'])
  })

  it('stays held while piko reads but gives the message no answer, under the one name', async () => {
    SID = 's-kept-2'; readsFail = true; feedOpens = false
    await open()
    answer = 'lost'
    await send('still no answer')
    await screen.findByTestId('held-going', {}, { timeout: 3000 })
    readsFail = false
    await waitFor(() => expect(tries.length).toBeGreaterThan(2), { timeout: 3000 })
    expect(got).toEqual([])
    expect(box().value).toBe('')
    answer = 'take'; shows = true; feedOpens = true
    await waitFor(() => expect(got).toEqual(['still no answer']), { timeout: 3000 })
    sameName()
    await settle(300)
    expect(got).toEqual(['still no answer'])
  })

  // piko restarted while the message was held (Restart piko, pw, a new
  // sign-in) has forgotten its name: a repeat would be taken as new.
  // Each repeat the mock takes, as a restarted piko would.
  async function restartedWhileHeld(text: string, took: boolean) {
    shows = true
    await open()
    const before = said(text)
    readsFail = true; feedOpens = false
    answer = took ? 'took-lost' : 'lost'
    await send(text)
    await waitFor(() => expect(tries).toHaveLength(1), { timeout: 3000 })
    await settle(300)
    expect(tries).toHaveLength(1)
    // Held: the view says so, its words in their bubble or in the line.
    expect((screen.queryByTestId('held-kept') ?? screen.getByTestId('held-going')).textContent).toContain(GOING)
    answer = 'take'; readsFail = false; feedOpens = true
    await waitFor(() => expect(got).toEqual([text]), { timeout: 3000 })
    await waitFor(() => expect(said(text)).toBe(before + 1), { timeout: 5000 })
    await settle(400)
    expect(screen.queryByTestId('held-kept')).toBeNull()
    expect(got).toEqual([text])
    expect(tries).toHaveLength(took ? 1 : 2)
    sameName()
    expect(box().value).toBe('')
    expect(said(text)).toBe(before + 1)
  }

  it('that piko took before it went silent, then restarted with it in its session, is shown once and not sent again', async () => {
    SID = 's-kept-5'
    await restartedWhileHeld('taken, then piko restarted', true)
  })

  it('that never reached piko, then restarted without it, goes once', async () => {
    SID = 's-kept-6'
    await restartedWhileHeld('lost, then piko restarted', false)
  })

  it('with the same words sent earlier in the chat: taken, then restarted, is not sent again', async () => {
    SID = 's-kept-7'; inTranscript = ['yes, go on']
    await restartedWhileHeld('yes, go on', true)
  })

  it('with the same words sent earlier in the chat: never reached piko, then restarted, goes once', async () => {
    SID = 's-kept-8'; inTranscript = ['yes, go on']
    await restartedWhileHeld('yes, go on', false)
  })

  it('whose session its view had not drawn, and piko has its words: comes back in the box with a line, not sent again', async () => {
    SID = 's-kept-9'; shows = true; readsFail = true; feedOpens = false
    await open()
    answer = 'took-lost'
    await send('cannot tell whose')
    await screen.findByTestId('held-going', {}, { timeout: 3000 })
    answer = 'take'; readsFail = false; feedOpens = true
    await waitFor(() => expect(box().value).toBe('cannot tell whose'), { timeout: 5000 })
    await waitFor(() => expect(document.body.textContent).toContain(KEPT_NOT_KNOWN), { timeout: 3000 })
    await settle(400)
    expect(got).toEqual(['cannot tell whose'])
    expect(tries).toHaveLength(1)
  })

  it('ends at Stop: the words come back in the box, and nothing goes when piko answers', async () => {
    // Its session drawn, piko reads, and gives the message no answer.
    SID = 's-kept-3'
    await open()
    answer = 'lost'
    await send('stopped while held')
    await waitFor(() => expect(tries.length).toBeGreaterThan(2), { timeout: 3000 })
    expect(box().value).toBe('')
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /stop/i })) })
    await waitFor(() => expect(box().value).toBe('stopped while held'), { timeout: 3000 })
    const n = tries.length
    answer = 'take'
    await settle(400)
    expect(tries).toHaveLength(n)
    expect(got).toEqual([])
  })

  it('sends nothing after a Stop pressed while its read of the session is under way', async () => {
    SID = 's-kept-10'
    await open()
    answer = 'lost'
    let open_ = () => {}
    readGate = new Promise<void>(r => { open_ = r })
    await send('stopped during the read')
    // The hold's read waits; Stop comes meanwhile, and piko then answers
    // without the words.
    await waitFor(() => expect(gated).toBeGreaterThan(0), { timeout: 3000 })
    expect(tries).toHaveLength(1)
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: /stop/i })) })
    answer = 'take'
    await act(async () => { readGate = null; open_() })
    await waitFor(() => expect(box().value).toBe('stopped during the read'), { timeout: 3000 })
    await settle(400)
    expect(tries).toHaveLength(1)
    expect(got).toEqual([])
  })
})

describe('a notice that piko on this computer is not answering', () => {
  /** A message sent while the session cannot be drawn, refused as piko does not answer. */
  async function refused() {
    SID = `s-n${chatN}`; readsFail = true; feedOpens = false; engineStalled = true
    await open()
    await act(async () => { await readEngine(CHAT) })
    await waitFor(() => expect(screen.getByText('Try again')).toBeTruthy(), { timeout: 5000 })
    answer = 'silent'
    await send('first try')
    await waitFor(() => expect(said(STALL)).toBeGreaterThanOrEqual(1), { timeout: 3000 })
  }

  it('goes once a later message is taken', async () => {
    await refused()
    answer = 'take'
    await send('second try')
    await waitFor(() => expect(said(STALL)).toBe(0), { timeout: 3000 })
    expect(got).toEqual(['second try'])
  })

  it('stays while piko still does not answer', async () => {
    await refused()
    await send('second try')
    await settle(1000)
    expect(said(STALL)).toBeGreaterThanOrEqual(1)
    expect(got).toEqual([])
  })

  it('goes once the session is drawn again', async () => {
    await refused()
    readsFail = false; feedOpens = true; engineStalled = false
    await act(async () => { await readEngine(CHAT) })
    await waitFor(() => expect(screen.queryByText('Try again')).toBeNull(), { timeout: 3000 })
    await waitFor(() => expect(said(STALL)).toBe(0), { timeout: 3000 })
  })
})

describe('a chat drawn from the copy the Studio kept while piko on this computer does not answer', () => {
  for (const [which, silent] of [['both its daemons', () => { engineStalled = true }], ['the account\'s daemon', () => { accountSilent = true }]] as const) {
    it(`says so with ${which} silent, and is read once piko answers`, async () => {
      SID = `s-old${chatN}`
      await open()
      expect(screen.queryByTestId('pwcode-old-copy')).toBeNull()
      await close()
      // piko took a turn the kept copy does not have, then went silent.
      inTranscript = ['the newest turn']
      readsFail = true; feedOpens = false; silent()
      await act(async () => { await readEngine(CHAT) })
      page = render(wrap(true))
      const line = await screen.findByTestId('pwcode-old-copy', {}, { timeout: 5000 })
      expect(line.textContent).toBe(OLD_COPY)
      expect(screen.getByText('It says hello.')).toBeTruthy()
      expect(said('the newest turn')).toBe(0)
      readsFail = false; feedOpens = true; engineStalled = false; accountSilent = false
      // Still so once the visit's read failed.
      await settle(1000)
      expect(screen.getByTestId('pwcode-old-copy')).toBeTruthy()
      await act(async () => { await readEngine(CHAT) })
      await waitFor(() => expect(said('the newest turn')).toBe(1), { timeout: 3000 })
      expect(screen.queryByTestId('pwcode-old-copy')).toBeNull()
    })
  }
})

describe('a chat opened in a fresh page while piko on this computer does not answer', () => {
  for (const [which, silent] of [['both its daemons', () => { engineStalled = true }], ['the account\'s daemon', () => { accountSilent = true }]] as const) {
    it(`with ${which} silent, keeps its own record on screen with the line, whatever the read says, and is read once piko answers`, async () => {
      // A session this page has never read: only the chat's record has its turns.
      SID = `s-fresh${chatN}`
      recordMessages = [
        { id: 'r1', role: 'user', content: 'alpha one', createdAt: now },
        { id: 'r2', role: 'assistant', content: 'It says hello.', createdAt: now },
      ]
      inTranscript = ['the newest turn']
      readsFail = true; feedOpens = false; silent()
      await act(async () => { await readEngine(CHAT) })
      await readPikoOffer()
      page = render(wrap(true))
      const line = await screen.findByTestId('pwcode-old-copy', {}, { timeout: 5000 })
      expect(line.textContent).toBe(OLD_COPY)
      // The session's read has failed by now; the turns stay, and no bare error takes their place.
      await settle(3000)
      expect(screen.getByText('It says hello.')).toBeTruthy()
      expect(screen.getByTestId('pwcode-old-copy')).toBeTruthy()
      expect(screen.queryByText('Try again')).toBeNull()
      readsFail = false; feedOpens = true; engineStalled = false; accountSilent = false
      await act(async () => { await readEngine(CHAT) })
      await waitFor(() => expect(said('the newest turn')).toBe(1), { timeout: 5000 })
      expect(screen.queryByTestId('pwcode-old-copy')).toBeNull()
    })
  }

  it('where only the session\'s read says piko does not answer (a chat on the endpoint), keeps its record with the line and Try again', async () => {
    SID = `s-ep${chatN}`
    recordMessages = [
      { id: 'r1', role: 'user', content: 'alpha one', createdAt: now },
      { id: 'r2', role: 'assistant', content: 'It says hello.', createdAt: now },
    ]
    inTranscript = ['the newest turn']
    readsFail = true; feedOpens = false
    await act(async () => { await readEngine(CHAT) })
    await readPikoOffer()
    page = render(wrap(true))
    const line = await screen.findByTestId('pwcode-old-copy', {}, { timeout: 8000 })
    expect(line.textContent).toContain(OLD_COPY)
    await screen.findByText('It says hello.', {}, { timeout: 3000 })
    readsFail = false; feedOpens = true
    fireEvent.click(within(line).getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(said('the newest turn')).toBe(1), { timeout: 5000 })
    expect(screen.queryByTestId('pwcode-old-copy')).toBeNull()
  })

  it('with nothing to draw, says piko does not answer, with Try again', async () => {
    SID = `s-none${chatN}`
    readsFail = true; feedOpens = false; accountSilent = true
    await act(async () => { await readEngine(CHAT) })
    await readPikoOffer()
    page = render(wrap(true))
    await screen.findByText('Try again', {}, { timeout: 8000 })
    expect(screen.queryByTestId('pwcode-old-copy')).toBeNull()
  })
})

describe('a chat drawn from the kept copy while the Studio still says piko answers', () => {
  it('says so from the read\'s words, with Try again, and asks the Studio afresh once its read takes a few seconds', async () => {
    SID = `s-kept-ask${chatN}`
    await open()
    await close()
    inTranscript = ['the newest turn']
    readsFail = true; feedOpens = false; accountSilent = true; engineKept = true
    page = render(wrap(true))
    const line = await screen.findByTestId('pwcode-old-copy', {}, { timeout: 3000 })
    expect(within(line).getByRole('button', { name: 'Try again' })).toBeTruthy()
    const askedAfresh = () => vi.mocked(fetch).mock.calls.some(([u]) => String(u instanceof Request ? u.url : u).includes('/api/chat/engine?') && String(u instanceof Request ? u.url : u).includes('check=1'))
    await waitFor(() => expect(askedAfresh()).toBe(true), { timeout: 6000 })
    // The Studio now says it, and the chat bar reads again by itself.
    await waitFor(() => expect(within(screen.getByTestId('pwcode-old-copy')).queryByRole('button', { name: 'Try again' })).toBeNull(), { timeout: 5000 })
  })
})
