import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat, readChat } from '../src/chatRecord'
import { forgetLostCopies } from '../src/pwcode/session/NotSent'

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

/** What the chat's stream and its record were asked besides the session. */
interface Asked { streamed: Record<string, unknown>[]; dismissed: string[]; streamSays: string }

/** The Studio, with the chat's record as given; sent is what the view sent the session. */
function studio(messages: unknown[], asked: Asked = { streamed: [], dismissed: [], streamSays: 'event: pwcode\ndata: {}\n\nevent: delta\ndata: {"content":"Alpha."}\n\n' }) {
  const sent: string[] = []
  // What the server keeps: a message sent with F's words (and files) names F sent
  // again; one put away is marked so.
  const record = () => {
    const again = sent.includes('fail-me alpha') || (asked.streamed.length > 0 && asked.streamSays.includes('event: delta'))
    const kept = messages.map(m => {
      const x = m as { id: string }
      if (x.id === 'f1' && again) return { ...x, sentAgainAs: 'pwu-9' }
      if (asked.dismissed.includes(x.id)) return { ...x, dismissed: true }
      return m
    })
    return again ? [...kept, msg('pwu-9', 'user', 'fail-me alpha', null)] : kept
  }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    if (path === '/api/chat/stream' && req.method === 'POST') {
      asked.streamed.push(await req.json() as Record<string, unknown>)
      return new Response(asked.streamSays, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
    const put = path.match(/^\/api\/chat\/conversations\/c1\/messages\/([^/]+)\/dismiss$/)
    if (put && req.method === 'POST') {
      asked.dismissed.push(decodeURIComponent(put[1]))
      return json({ dismissed: true })
    }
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

beforeEach(() => { localStorage.clear(); forgetChat('c1'); forgetLostCopies() })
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

  it('that piko had and stopped answering, keeping nothing of it, says so, not that it was not sent', async () => {
    const sent = studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true, pikoMessage: 'pm-1' }),
      msg('pwc-0', 'assistant', 'piko did not finish this reply: the connection to piko ended.', 'f1', { model: 'piko', finishReason: 'unfinished' }),
      msg('b1', 'user', 'bravo after it', 'pwc-0'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    const card = await screen.findByRole('group', { name: 'Stopped while answering' }, { timeout: 5000 })
    expect(within(card).getByText('fail-me alpha')).toBeInTheDocument()
    expect(within(card).getByText('piko stopped while answering this and kept nothing of it. Retry sends it again at the end of this session.')).toBeInTheDocument()
    expect(within(card).queryByText(/Not sent/)).toBeNull()
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(sent).toEqual(['fail-me alpha']))
  }, 15000)

  it('that piko had, where the chat kept no unfinished reply for it, says not sent, as before', async () => {
    studio([
      msg('f1', 'user', 'fail-me alpha', null, { unsent: true, pikoMessage: 'pm-1' }),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ])
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('Not sent. Retry sends it at the end of this session.')).toBeInTheDocument()
  }, 15000)

  it('a steer piko lost whose picture the Studio did not keep says Retry sends its words without it', async () => {
    const sent = studio([
      msg('b1', 'user', 'bravo after it', null),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
      msg('s1x', 'user', 'fail-me alpha', 'pwc-1', { unsent: true, unsentIn: 's1x', picturesLeft: 1 }),
    ])
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('Not sent. The Studio did not keep its picture, so Retry sends its words without it, at the end of this session.')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(sent).toEqual(['fail-me alpha']))
  }, 15000)

  it('shows the message its Retry sends, also where the chat kept the same words as not sent', async () => {
    const sent = studio([
      msg('b1', 'user', 'bravo after it', null),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
      msg('f1', 'user', 'fail-me alpha', 'pwc-1', { unsent: true }),
    ])
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(sent).toEqual(['fail-me alpha']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull())
    await new Promise(r => setTimeout(r, 800))
    expect(screen.queryAllByText('fail-me alpha').length).toBeGreaterThan(0)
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

  it('shows where the page read the chat before the message was marked not sent', async () => {
    // As when a new chat's first message fails: the chat is read while
    // the Studio still tries to start piko, and marked not sent after.
    const messages = [
      msg('f1', 'user', 'fail-me alpha', null),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ]
    studio(messages)
    await readChat('c1')
    messages[0] = { ...messages[0], unsent: true }
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('fail-me alpha')).toBeInTheDocument()
  }, 15000)

  it('shows where the message is marked not sent while the session is open, with the next message sent', async () => {
    const messages = [
      msg('f1', 'user', 'fail-me alpha', null),
      msg('b1', 'user', 'bravo after it', 'f1'),
      msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
    ]
    const sent = studio(messages)
    view()
    await screen.findByText('Bravo answered.', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
    messages[0] = { ...messages[0], unsent: true }
    const box = screen.getByRole('textbox', { name: 'Message to this session' })
    fireEvent.change(box, { target: { value: 'charlie later' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent).toEqual(['charlie later']))
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('fail-me alpha')).toBeInTheDocument()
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

  const withFiles = () => [
    msg('f1', 'user', 'fail-me alpha', null, { unsent: true, attachments: [{ id: 'att1', filename: 'notes.txt', contentType: 'text/plain', size: 3, uploadedAt: now }] }),
    msg('b1', 'user', 'bravo after it', 'f1'),
    msg('pwc-1', 'assistant', 'Bravo answered.', 'b1', { model: 'piko' }),
  ]

  it('with files, names them, and its Retry sends it through the chat\'s stream with them, at the end, once', async () => {
    const asked: Asked = { streamed: [], dismissed: [], streamSays: 'event: pwcode\ndata: {}\n\nevent: delta\ndata: {"content":"Alpha."}\n\n' }
    const sent = studio(withFiles(), asked)
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    expect(within(card).getByText('fail-me alpha')).toBeInTheDocument()
    expect(within(within(card).getByRole('list', { name: 'Files' })).getByText('notes.txt')).toBeInTheDocument()
    expect(within(card).getByText('Not sent. Retry sends it, with its files, at the end of this session.')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(asked.streamed).toHaveLength(1))
    const body = asked.streamed[0] as { conversationId: string; parentMessageId: string; userMessageId: string; opensSession: boolean; messages: { role: string; content: string; attachment_ids: string[] }[] }
    expect(body.conversationId).toBe('c1')
    expect(body.parentMessageId).toBe('pwc-1')
    expect(body.userMessageId).toBeTruthy()
    expect(body.opensSession).toBe(true)
    expect(body.messages).toEqual([{ role: 'user', content: 'fail-me alpha', attachment_ids: ['att1'] }])
    // Not by the session's own send, which has no files.
    expect(sent).toEqual([])
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull())
    expect(asked.streamed).toHaveLength(1)
  }, 15000)

  it('with files, stays where the stream says it was not sent', async () => {
    const asked: Asked = { streamed: [], dismissed: [], streamSays: 'event: pwcode\ndata: {}\n\nevent: error\ndata: {"message":"piko could not be reached","kind":"pwcode"}\n\n' }
    studio(withFiles(), asked)
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(asked.streamed).toHaveLength(1))
    await waitFor(() => expect(within(screen.getByRole('group', { name: 'Not sent' })).getByRole('button', { name: 'Retry' })).not.toBeDisabled())
    expect(screen.getByRole('group', { name: 'Not sent' })).toBeInTheDocument()
  }, 15000)

  it('with files, stays where the stream closes with nothing said: it may never have left', async () => {
    const asked: Asked = { streamed: [], dismissed: [], streamSays: '' }
    studio(withFiles(), asked)
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    fireEvent.click(within(card).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(asked.streamed).toHaveLength(1))
    await waitFor(() => expect(within(screen.getByRole('group', { name: 'Not sent' })).getByRole('button', { name: 'Retry' })).not.toBeDisabled())
    await new Promise(r => setTimeout(r, 300))
    expect(screen.getByRole('group', { name: 'Not sent' })).toBeInTheDocument()
  }, 15000)

  it('Dismiss puts it away, kept by the chat: the chat opened again shows no card, and nothing was sent', async () => {
    const asked: Asked = { streamed: [], dismissed: [], streamSays: '' }
    const sent = studio(withFiles(), asked)
    view()
    const card = await screen.findByRole('group', { name: 'Not sent' }, { timeout: 5000 })
    fireEvent.click(within(card).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(asked.dismissed).toEqual(['f1']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull())
    // Opened again, in this browser or another: the record says it was put away.
    cleanup()
    forgetChat('c1')
    view()
    await screen.findByText('Bravo answered.', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Not sent' })).toBeNull()
    expect(sent).toEqual([])
    expect(asked.streamed).toEqual([])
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
