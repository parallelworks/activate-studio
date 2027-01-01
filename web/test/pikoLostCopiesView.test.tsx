import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat, readChat } from '../src/chatRecord'
import { forgetLostCopies } from '../src/pwcode/session/NotSent'

// A steer piko's daemon lost is the chat's Not sent card's; the session
// view's own copy of it is not shown beside the card, whenever the chat's
// record says so and whenever the view's copies arrive.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
/** The session, in a turn that does not end while the test runs. */
const detail = {
  id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'running', turnId: 't1', turnStartedAt: now,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [{ kind: 'user', text: 'look at the build' }],
}
const listed = { ...detail, history: undefined, messageCount: 1 }
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more })
const asked = msg('u1', 'user', 'look at the build', null)
/** A steer the chat keeps as not sent. */
const lost = (id: string, text: string) => msg(id, 'user', text, 'u1', { unsent: true, unsentIn: id })

/** The chat's record as the Studio has it now; the session's detail, held where `detailHeld`. */
let record: unknown[]
let steered: string[]
let detailHeld: Promise<void> | null
function studio() {
  record = [asked]; steered = []; detailHeld = null
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    switch (path) {
      case '/api/chat/steer': return json({ queued: false })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listed] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case '/api/code/machines/studio/sessions/s1':
      case '/api/code/machines/studio/sessions/s1/transcript':
        if (detailHeld) await detailHeld
        return json(path.endsWith('/transcript') ? { tail: detail, from: 0, total: 1 } : detail)
      case '/api/code/machines/studio/sessions/s1/direction':
        steered.push(String(body.text))
        return json({ delivered: true, id: `note-${steered.length}` })
      case '/api/chat/conversations/c1/messages/z1/dismiss':
      case '/api/chat/conversations/c1/messages/y1/dismiss':
        return json({ dismissed: true })
      case '/api/code/machines/studio/sessions/s1/messages':
        return json({ turnId: 't9', queued: true })
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1' }, messages: record })
      default: return json({})
    }
  }))
}

beforeEach(() => { localStorage.clear(); forgetChat('c1'); forgetLostCopies(); studio() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const session = () => (
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
  </ChatProvider>
)
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
// piko's view keeps what it sent by session for as long as the page is, so
// each test here steers words of its own.
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
async function steer(text: string) {
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await waitFor(() => expect(steered).toContain(text), { timeout: 5000 })
  await settle()
}
const cardOf = (text: string) => screen.getAllByRole('group', { name: 'Not sent' }).find(c => within(c).queryByText(text)) as HTMLElement
/** Where the words show: in a Not sent card, and anywhere else. */
function shown(text: string) {
  const cards = screen.queryAllByRole('group', { name: 'Not sent' }).filter(c => within(c).queryByText(text))
  return { inCards: cards.length, all: screen.queryAllByText(text).length }
}

describe("a steer piko's daemon lost, kept by the chat as not sent", () => {
  it('shows once, as its card, where its card comes with a later read of the record than an earlier card', async () => {
    // Two cards of the chat's from before, which this view has no copy of.
    record = [asked, lost('z1', 'zulu words'), lost('y1', 'yankee words')]
    render(session())
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await waitFor(() => expect(shown('yankee words').inCards).toBe(1), { timeout: 5000 })
    await steer('alpha words')
    await steer('bravo words')
    expect(shown('alpha words').all).toBe(1)
    expect(shown('bravo words').all).toBe(1)

    // alpha's card comes with the record read after zulu's is put away,
    // which changes nothing in the session's view.
    record = [asked, lost('y1', 'yankee words'), lost('a1', 'alpha words')]
    fireEvent.click(within(cardOf('zulu words')).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(shown('alpha words').inCards).toBe(1), { timeout: 5000 })
    await settle()
    expect(shown('alpha words').all).toBe(1)
    expect(shown('bravo words').all).toBe(1)

    // bravo's with the next.
    record = [asked, lost('a1', 'alpha words'), lost('b1', 'bravo words')]
    fireEvent.click(within(cardOf('yankee words')).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(shown('bravo words').inCards).toBe(1), { timeout: 5000 })
    await settle()
    expect(shown('alpha words').all).toBe(1)
    expect(shown('bravo words').all).toBe(1)
  }, 30000)

  it('shows once, as its card, in the chat opened again in the same page, where the view\'s copies come after the card', async () => {
    const first = render(session())
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await steer('echo words')
    first.unmount()

    // While the chat is away the daemon ends and echo is kept as not sent;
    // the record is read before the view opens again, and the session is slow.
    record = [asked, lost('a1', 'echo words')]
    await readChat('c1')
    let letGo = () => {}
    detailHeld = new Promise(r => { letGo = r })
    render(session())
    await settle()
    await act(async () => { letGo(); await new Promise(r => setTimeout(r, 300)) })
    await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
    await waitFor(() => expect(shown('echo words').inCards).toBe(1), { timeout: 5000 })
    await settle()
    expect(shown('echo words').all).toBe(1)
  }, 30000)
})
