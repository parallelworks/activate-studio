import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const listed = { machineId: 'studio', id: 's1', name: 'bravo', status: 'idle', workspace: '/w', createdAt: now, updatedAt: now, messageCount: 1 }
const detail = {
  id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [
    { kind: 'user', text: 'bravo after it' },
    { kind: 'assistant', text: 'Bravo answered.' },
    { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } },
  ],
}
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more })

/** The Studio, with the chat's record as given; sent is what the view sent the session. */
function studio(messages: unknown[]) {
  const sent: string[] = []
  // What the server keeps: a message sent from the view with F's words names F sent again.
  const record = () => sent.includes('fail-me alpha')
    ? [...messages.map(m => ((m as { id: string }).id === 'f1' ? { ...(m as object), sentAgainAs: 'pwu-9' } : m)), msg('pwu-9', 'user', 'fail-me alpha', null)]
    : messages
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    if (path === '/api/code/machines/studio/sessions/s1/messages' && req.method === 'POST') {
      sent.push(((await req.json()) as { text: string }).text)
      return json({ turnId: 't2' })
    }
    switch (path) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listed] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case '/api/code/machines/studio/sessions/s1': return json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: detail.history.length })
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1' }, messages: record() })
      default: return json({})
    }
  }))
  return sent
}

beforeEach(() => { localStorage.clear(); forgetChat('c1') })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const view = () => render(
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
  </ChatProvider>,
)

describe("a piko chat's message that did not reach piko", () => {
  it('shows in the session view as not sent, and its Retry sends it at the end, once', async () => {
    const sent = studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true }),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('fail-me alpha')).toBeInTheDocument()
    expect(within(card).getByText('Not sent. Retry sends it at the end of this session.')).toBeInTheDocument()
    const retry = within(card).getByRole('button', { name: 'Retry' })
    retry.focus()
    expect(document.activeElement).toBe(retry)
    fireEvent.click(retry)
    await waitFor(() => expect(sent).toEqual(['fail-me alpha']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull())
  }, 15000)

  it('goes once its words are sent from the message box too', async () => {
    const sent = studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true }),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    const box = screen.getByRole('textbox', { name: 'Message to this session' })
    fireEvent.change(box, { target: { value: 'fail-me alpha' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent).toEqual(['fail-me alpha']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull())
  }, 15000)

  it('is not offered once sent again, nor where nothing was unsent', async () => {
    studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true, sentAgainAs: 'pwu-2' }),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
      msg('pwu-2', 'user', 'fail-me alpha', 'pwc-1'),
    ])
    view()
    await screen.findByText('Bravo answered.', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
  }, 15000)

  it('is not offered, for now, where it had files: the view sends words only', async () => {
    studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true, attachments: [{ id: 'att1', filename: 'notes.txt', contentType: 'text/plain', size: 3, uploadedAt: now }] }),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    await screen.findByText('Bravo answered.', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
  }, 15000)

  it('is not offered where the record already holds it sent after it (a chat from before sentAgainAs)', async () => {
    studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true }),
      msg('f2', 'user', 'fail-me alpha', 'f1'),
      msg('pwc-1', 'assistant', 'Alpha answered.', 'f2', { model: 'piko' }),
      msg('b1', 'user', 'bravo after it', 'pwc-1'),
      msg('pwc-2', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    await screen.findByText('Bravo answered.', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
  }, 15000)
})
