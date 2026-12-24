import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'
import { PIKO_OFFER_EVENT, PIKO_SETUP_EVENT } from '../src/pwcode/pikoOffer'
import { feedClosed, forgetPikoGone, saysPikoGone, usePikoGoneMark } from '../src/pwcode/pikoGoneMark'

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
function studio(state: { offer: Record<string, unknown>; reads: 'ok' | 'gone' }) {
  const asked: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
    const url = new URL(req.url, 'http://studio.example')
    const path = url.pathname
    if (path === '/api/piko/offer') return json(state.offer)
    if (path === '/api/chat/conversations/c1') return json({ id: 'c1', title: 'notes chat', pwcode: { session: 's1' }, messages: record })
    if (path.startsWith('/api/code/') || path.startsWith('/api/chat/pwcode/')) {
      asked.push(`${req.method} ${path}`)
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

beforeEach(() => { localStorage.clear(); forgetChat('c1'); forgetPikoGone() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const view = (on = 'studio') => render(
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine={on} sessionId="s1" username="alex" />
  </ChatProvider>,
)
const MISSING = { state: 'missing', byHand: { command: 'curl -fsSL https://activate.example/cli/install.sh | bash' } }
const INSTALLED = { state: 'ready', signIn: 'endpoint', installed: { path: '/home/alex/.local/bin/pw', kind: 'pw', version: 'v8.5.0' }, ours: true }

describe('a piko chat once piko is not on this computer', () => {
  it('says so in one line with Install piko, keeps the chat and the words typed, asks piko nothing, and goes on once piko is back', async () => {
    const state: { offer: Record<string, unknown>; reads: 'ok' | 'gone' } = { offer: MISSING, reads: 'gone' }
    const asked = studio(state)
    view()
    const line = await screen.findByTestId('piko-gone', {}, { timeout: 5000 })
    expect(line).toHaveTextContent(GONE)
    // What the chat held stays in view.
    expect(await screen.findByText('It says hello.', {}, { timeout: 5000 })).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent(/Reconnecting|ENOENT|spawn/)
    // Nothing more is asked of piko while it is gone.
    const before = asked.length
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(asked.slice(before)).toEqual([])
    // A message typed stays in the box when sent, and nothing goes.
    const box = screen.getByRole('textbox', { name: 'Message to this session' })
    fireEvent.change(box, { target: { value: 'hello after remove' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(box).toHaveValue('hello after remove'))
    expect(asked.slice(before)).toEqual([])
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

  it("marks piko gone when a session's feed closes and the offer says pw is not here, and not where it is", async () => {
    const Mark = () => <span data-testid="mark">{String(usePikoGoneMark())}</span>
    const state: { offer: Record<string, unknown>; reads: 'ok' | 'gone' } = { offer: INSTALLED, reads: 'ok' }
    studio(state)
    render(<Mark />)
    feedClosed()
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(screen.getByTestId('mark')).toHaveTextContent('false')
    state.offer = MISSING
    feedClosed()
    await waitFor(() => expect(screen.getByTestId('mark')).toHaveTextContent('true'))
  })

  it('reads the flag from a problem or a stream error, and nothing else', () => {
    expect(saysPikoGone({ detail: GONE, pikoGone: true })).toBe(true)
    expect(saysPikoGone({ message: GONE, kind: 'pwcode', pikoGone: true })).toBe(true)
    expect(saysPikoGone({ message: GONE })).toBe(false)
    expect(saysPikoGone(null)).toBe(false)
  })
})
