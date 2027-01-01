import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, useChat, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'
import { readPikoOffer } from '../src/pwcode/pikoOffer'
import { notSentAsNotRunning, saysNotAnswering } from '../src/pwcode/pikoStarting'

// A notice over the box that a message was not sent, as piko was not
// running then (server-go chat, pwcodesendstart.go), speaks of that
// message: once a later one goes, it is gone. piko's view keeps a
// session's turn as running after a send that went, so each file has one.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const WHY = 'Not sent: the wait for piko to start was ended.'
const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const detail = { id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 2, lastSeq: 2, history: [{ kind: 'user', text: 'alpha one' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } }] }

/** What piko was given, in order. */
let got: string[]
/** The next message is not sent, with these words. */
let notRunning: string

beforeEach(() => {
  localStorage.clear(); forgetChat('c1')
  got = []; notRunning = ''
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    switch (path) {
      case '/api/piko/offer': return json({ state: 'ready', signIn: 'endpoint', installed: { path: '/home/alex/.local/bin/pw', kind: 'pw', version: 'v8.5.0' }, ours: true })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail, history: undefined, messageCount: 1 }] })
      case '/api/code/machines/studio/sessions/s1': return json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: detail.history.length })
      case '/api/code/machines/studio/sessions/s1/messages':
        if (notRunning) {
          const why = notRunning
          notRunning = ''
          return json({ title: 'Service Unavailable', status: 503, detail: why, code: 'piko_not_running' }, 503)
        }
        got.push(String(body.text))
        return json({ turnId: `t${got.length + 1}`, queued: false })
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1' }, messages: [] })
      case '/api/code/machines/studio/sessions/s1/palette': return json({ commands: [{ name: 'help' }], prompts: [], notListed: [] })
      default: return json({})
    }
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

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

let chat: ReturnType<typeof useChat>
function Grab() { chat = useChat(); return null }
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
const settle = (ms = 150) => act(async () => { await new Promise(r => setTimeout(r, ms)) })

describe('a notice that a message was not sent as piko was not running', () => {
  it('goes once a later message goes', async () => {
    await readPikoOffer()
    render(
      <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
        <Grab />
        <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
      </ChatProvider>,
    )
    await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await settle(300)
    notRunning = WHY
    fireEvent.change(box(), { target: { value: 'the first try' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    expect(await screen.findByText(WHY, {}, { timeout: 5000 })).toBeInTheDocument()
    await waitFor(() => expect(box().value).toBe('the first try'), { timeout: 5000 })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(got).toEqual(['the first try']), { timeout: 5000 })
    await waitFor(() => expect(screen.queryByText(WHY)).toBeNull(), { timeout: 5000 })
  }, 20000)

  it('is each of the server\'s lines for it, and no other', () => {
    for (const why of [
      WHY,
      'piko did not start within 45s, so this was not sent. Send it again to try once more.',
      'piko did not start on this computer, so this was not sent. Check that pw runs in a terminal, then try again; the Studio\'s log has what pw said.',
      'piko started and stopped again before it took this message, so it was not sent.',
    ]) expect(notSentAsNotRunning(why)).toBe(true)
    for (const other of ['piko is not on this computer any more.', 'piko did not answer.', 'This message was not sent: the page was closed before it went. It is back in the box.', undefined]) expect(notSentAsNotRunning(other)).toBe(false)
  })

  it('that piko does not answer is each of the server\'s lines for that, and no other', () => {
    for (const why of [
      'piko on this computer is not answering now. It may be busy, or the computer may have just woken up. Try again in a moment.',
      'piko does not answer for you on this Studio\'s machine now. Try again in a moment; if it goes on, tell the Studio\'s administrator.',
      'piko on node1 does not answer for you now. Check that it runs there, then try again.',
    ]) expect(saysNotAnswering(why)).toBe(true)
    for (const other of [WHY, 'piko is not on this computer any more.', 'piko did not start on this computer. Check that pw runs in a terminal, then try again; the Studio\'s log has what pw said.', undefined]) expect(saysNotAnswering(other)).toBe(false)
  })
})
