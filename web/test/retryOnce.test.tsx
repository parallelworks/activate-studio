import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { ChatProvider, ChatThread, type ChatAdapter, type ChatMessage } from '@parallelworks/ui/ai'
import { afterEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})

const now = new Date().toISOString()
const navigation = { toConversation: () => {}, toNewChat: () => {} }
const user = { id: 'alex', username: 'alex', name: 'Alex' }
interface Sent { messages: { role: string; content: string | null; attachment_ids?: string[]; history_id?: string }[]; userMessageId: string; parentMessageId: string | null; retryOf?: string }

/** A chat whose model answers every turn; sent is each turn's request. */
function chat(messages: ChatMessage[]) {
  const sent: Sent[] = []
  const c = { id: 'c1', title: 't', activeBranchId: messages[messages.length - 1].id, createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true, messages }
  const adapter = {
    conversations: {
      list: async () => [{ id: 'c1', title: 't', createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true }],
      get: async () => c, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
    },
    models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
    streamCompletion: async (req: Sent) => {
      sent.push(req)
      return { content: 'answered', messageId: `r${sent.length}`, toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] }
    },
  } as unknown as ChatAdapter
  render(
    <ChatProvider adapter={adapter} currentUser={user} navigation={navigation} activeConversationId="c1">
      <ChatThread conversationId="c1" />
    </ChatProvider>,
  )
  return sent
}

const failed = 'model-a cannot be called right now.'
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more }) as unknown as ChatMessage
const theirs = (s: Sent) => s.messages.filter(m => m.role === 'user').map(m => m.content)
/** The ids the history's messages of the person's go with (the turn's own has none). */
const ids = (s: Sent) => s.messages.filter(m => m.role === 'user').map(m => m.history_id)

afterEach(cleanup)

describe('Retry of a message that was not sent', () => {
  it('with messages after it: sends it once at the end, as the copy that stands for it, and it leaves its place', async () => {
    const sent = chat([
      msg('f', 'user', 'fail-me alpha', null, { error: failed }),
      msg('b', 'user', 'bravo after it', 'f'),
      msg('rb', 'assistant', 'bravo answered', 'b', { model: 'm' }),
    ])
    fireEvent.click(await screen.findByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(1))
    // The server keeps that the copy stands for it, by its id.
    expect(theirs(sent[0])).toEqual(['bravo after it', 'fail-me alpha'])
    expect(ids(sent[0])).toEqual(['b', undefined])
    expect(sent[0].retryOf).toBe('f')
    expect(sent[0].userMessageId).not.toBe('f')
    expect(sent[0].parentMessageId).toBe('rb')
    // Shown once, at the end, as the chat read again shows it.
    await waitFor(() => expect(screen.getAllByText('fail-me alpha')).toHaveLength(1))
    const texts = screen.getAllByText(/fail-me alpha|bravo after it/).map(e => e.textContent)
    expect(texts).toEqual(['bravo after it', 'fail-me alpha'])
    expect(screen.queryByRole('note')).toBeNull()
    expect(screen.queryByRole('button', { name: /Retry/ })).toBeNull()
    expect(screen.queryByText(failed)).toBeNull()
  })

  it('with nothing after it: sends it in its place, with its id, parent and attachment, once', async () => {
    const sent = chat([
      msg('h', 'user', 'hello first', null),
      msg('rh', 'assistant', 'hello answered', 'h', { model: 'm' }),
      msg('f', 'user', 'fail-me alpha', 'rh', { error: failed, attachments: [{ id: 'att1', filename: 'notes.txt', contentType: 'text/plain', size: 3, uploadedAt: now }] }),
    ])
    fireEvent.click(await screen.findByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(theirs(sent[0])).toEqual(['hello first', 'fail-me alpha'])
    expect(ids(sent[0])).toEqual(['h', undefined])
    expect(sent[0].messages[sent[0].messages.length - 1].attachment_ids).toEqual(['att1'])
    expect(sent[0].userMessageId).toBe('f')
    expect(sent[0].parentMessageId).toBe('rh')
    await waitFor(() => expect(screen.getAllByText('fail-me alpha')).toHaveLength(1))
    expect(screen.queryByRole('note')).toBeNull()
  })

  it('an edit of it, with nothing after it, goes in its place with its id and attachment, once', async () => {
    const sent = chat([
      msg('h', 'user', 'hello first', null),
      msg('rh', 'assistant', 'hello answered', 'h', { model: 'm' }),
      msg('f', 'user', 'fail-me alpha', 'rh', { error: failed, attachments: [{ id: 'att1', filename: 'notes.txt', contentType: 'text/plain', size: 3, uploadedAt: now }] }),
    ])
    fireEvent.click((await screen.findAllByRole('button', { name: 'Edit message' })).at(-1)!)
    const edit = await screen.findByDisplayValue('fail-me alpha')
    fireEvent.change(edit, { target: { value: 'fail-me beta' } })
    fireEvent.keyDown(edit, { key: 'Enter' })
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(theirs(sent[0])).toEqual(['hello first', 'fail-me beta'])
    expect(sent[0].messages[sent[0].messages.length - 1].attachment_ids).toEqual(['att1'])
    expect(sent[0].userMessageId).toBe('f')
    expect(sent[0].parentMessageId).toBe('rh')
    await waitFor(() => expect(screen.getAllByText('fail-me beta')).toHaveLength(1))
    expect(screen.queryByText('fail-me alpha')).toBeNull()
  })

  it('the chat\'s first message, with nothing after it, stays the first: no parent', async () => {
    const sent = chat([msg('f', 'user', 'fail-me alpha', null, { error: failed })])
    fireEvent.click(await screen.findByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(theirs(sent[0])).toEqual(['fail-me alpha'])
    expect(sent[0].userMessageId).toBe('f')
    expect(sent[0].parentMessageId).toBeNull()
  })

  it('a message read back as not sent, sent again already, shows the mark, and goes with its id for the server to leave out', async () => {
    const sent = chat([
      msg('f', 'user', 'fail-me alpha', null, { notSent: true }),
      msg('b', 'user', 'bravo after it', 'f'),
      msg('rb', 'assistant', 'bravo answered', 'b', { model: 'm' }),
      msg('f2', 'user', 'fail-me alpha', 'rb'),
      msg('rf', 'assistant', 'fail-me answered', 'f2', { model: 'm' }),
    ])
    const mark = await screen.findByRole('note')
    expect(within(mark).getByText(/Not sent/)).toBeTruthy()
    const box = screen.getAllByRole('textbox').at(-1)!
    fireEvent.change(box, { target: { value: 'charlie' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(theirs(sent[0])).toEqual(['fail-me alpha', 'bravo after it', 'fail-me alpha', 'charlie'])
    expect(ids(sent[0])).toEqual(['f', 'b', 'f2', undefined])
  })

  it('a message whose reply was stopped before its first word goes as history, as before', async () => {
    const sent = chat([
      msg('h', 'user', 'hello first', null),
      msg('rh', 'assistant', 'hello answered', 'h', { model: 'm' }),
      msg('s', 'user', 'stopped one', 'rh', { error: 'No reply was saved for this message.' }),
    ])
    await screen.findByText('stopped one')
    const box = screen.getAllByRole('textbox').at(-1)!
    fireEvent.change(box, { target: { value: 'charlie' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(theirs(sent[0])).toEqual(['hello first', 'stopped one', 'charlie'])
    expect(ids(sent[0])).toEqual(['h', 's', undefined])
  })
})

type Handlers = { onContent: (t: string) => void; onPart?: (d: unknown) => void }
type Stream = (req: Sent, h: Handlers) => Promise<unknown>
const answered = (n: number) => ({ content: 'answered', messageId: `r${n}`, toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] })

/** A chat whose turns stream reads; read is what the server gives it. */
function chatOver(messages: ChatMessage[], stream: Stream, read?: () => ChatMessage[]) {
  const sent: Sent[] = []
  const conv = (ms: ChatMessage[]) => ({ id: 'c1', title: 't', activeBranchId: ms[ms.length - 1].id, createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true, messages: ms })
  const reads = { n: 0 }
  const adapter = {
    conversations: {
      list: async () => [{ id: 'c1', title: 't', createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true }],
      get: async () => { reads.n++; return conv(read?.() ?? messages) }, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
    },
    models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
    streamCompletion: async (req: Sent, h: Handlers) => { sent.push(req); return stream(req, h) },
  } as unknown as ChatAdapter
  render(
    <ChatProvider adapter={adapter} currentUser={user} navigation={navigation} activeConversationId="c1">
      <ChatThread conversationId="c1" />
    </ChatProvider>,
  )
  return { sent, reads }
}

const type = async (text: string) => {
  const box = screen.getAllByRole('textbox').at(-1)!
  fireEvent.change(box, { target: { value: text } })
  fireEvent.keyDown(box, { key: 'Enter' })
}
const shownTheirs = () => screen.getAllByText(/^(fail-me alpha|bravo after it|write the note|charlie)$/).map(e => e.textContent)

describe('Retry of a message that was not sent, with messages after it', () => {
  it('where its failed reply took steps, it stays where it is, with no failure and no Retry; the copy goes at the end', async () => {
    const { sent, reads } = chatOver([msg('h', 'user', 'hello first', null), msg('rh', 'assistant', 'hello answered', 'h', { model: 'm' })], async (req, h) => {
      if (req.messages.at(-1)?.content === 'write the note' && !req.retryOf) {
        h.onPart?.({ type: 'tool_start', id: 't1', name: 'kb_write', args: '{}' })
        throw new Error('the provider failed this one')
      }
      return answered(sent.length)
    })
    await screen.findByText('hello answered')
    await type('write the note')
    await screen.findByRole('button', { name: /Retry/ })
    await type('bravo after it')
    await waitFor(() => expect(sent).toHaveLength(2))
    await screen.findAllByText('answered')
    const f = sent[0].userMessageId
    const before = reads.n
    fireEvent.click(screen.getByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(3))
    expect(sent[2].retryOf).toBe(f)
    await waitFor(() => expect(shownTheirs()).toEqual(['write the note', 'bravo after it', 'write the note']))
    expect(screen.queryByRole('button', { name: /Retry/ })).toBeNull()
    expect(screen.queryByText('the provider failed this one')).toBeNull()
    // Nothing is read in place of the thread.
    expect(reads.n).toBe(before)
  })

  it('where its failed reply took steps, a message after it that never reached the Studio keeps its place and its Retry', async () => {
    const { sent } = chatOver([msg('h', 'user', 'hello first', null), msg('rh', 'assistant', 'hello answered', 'h', { model: 'm' })], async (req, h) => {
      const last = req.messages.at(-1)?.content
      if (last === 'write the note' && !req.retryOf) {
        h.onPart?.({ type: 'tool_start', id: 't1', name: 'kb_write', args: '{}' })
        throw new Error('the provider failed this one')
      }
      if (last === 'bravo after it') throw new TypeError('Failed to fetch')
      return answered(sent.length)
    })
    await screen.findByText('hello answered')
    await type('write the note')
    await screen.findByRole('button', { name: /Retry/ })
    await type('bravo after it')
    await waitFor(() => expect(screen.getAllByRole('button', { name: /Retry/ })).toHaveLength(2))
    fireEvent.click(screen.getAllByRole('button', { name: /Retry/ })[0])
    await waitFor(() => expect(sent).toHaveLength(3))
    await waitFor(() => expect(shownTheirs()).toEqual(['write the note', 'bravo after it', 'write the note']))
    expect(screen.getAllByRole('button', { name: /Retry/ })).toHaveLength(1)
    expect(screen.getByText('Failed to fetch')).toBeTruthy()
  })

  it('a copy whose request failed keeps what it stands for: its own Retry says so again', async () => {
    const { sent } = chatOver([
      msg('f', 'user', 'fail-me alpha', null, { error: failed }),
      msg('b', 'user', 'bravo after it', 'f'),
      msg('rb', 'assistant', 'bravo answered', 'b', { model: 'm' }),
    ], async () => {
      if (sent.length === 1) throw new TypeError('Failed to fetch')
      return answered(sent.length)
    })
    fireEvent.click(await screen.findByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(1))
    expect(sent[0].retryOf).toBe('f')
    fireEvent.click(await screen.findByRole('button', { name: /Retry/ }))
    await waitFor(() => expect(sent).toHaveLength(2))
    expect(sent[1].retryOf).toBe('f')
    expect(sent[1].userMessageId).toBe(sent[0].userMessageId)
    await waitFor(() => expect(shownTheirs()).toEqual(['bravo after it', 'fail-me alpha']))
  })

  it('pressed while a reply is written: it waits in the queue with what it stands for, and leaves its place once queued', async () => {
    let release = () => {}
    const { sent } = chatOver([
      msg('f', 'user', 'fail-me alpha', null, { error: failed }),
      msg('b', 'user', 'bravo after it', 'f'),
      msg('rb', 'assistant', 'bravo answered', 'b', { model: 'm' }),
    ], async () => {
      if (sent.length === 1) await new Promise<void>(r => { release = r })
      return answered(sent.length)
    })
    await screen.findByText('bravo answered')
    await type('charlie')
    await waitFor(() => expect(sent).toHaveLength(1))
    fireEvent.click(screen.getByRole('button', { name: /Retry/ }))
    // Queued, so taken: it leaves its place, and shows once, in the queue.
    await waitFor(() => expect(screen.queryByRole('button', { name: /Retry/ })).toBeNull())
    expect(screen.getAllByText('fail-me alpha')).toHaveLength(1)
    release()
    await waitFor(() => expect(sent).toHaveLength(2))
    expect(sent[1].retryOf).toBe('f')
    expect(theirs(sent[1]).at(-1)).toBe('fail-me alpha')
  })

  it('pressed with the queue full: nothing is sent, and it stays where it was, with its Retry', async () => {
    const { sent } = chatOver([
      msg('f', 'user', 'fail-me alpha', null, { error: failed }),
      msg('b', 'user', 'bravo after it', 'f'),
      msg('rb', 'assistant', 'bravo answered', 'b', { model: 'm' }),
    ], () => new Promise(() => {}))
    await screen.findByText('bravo answered')
    await type('charlie')
    await waitFor(() => expect(sent).toHaveLength(1))
    for (let i = 0; i < 10; i++) await type(`queued ${i}`)
    await screen.findByText('queued 9')
    fireEvent.click(screen.getByRole('button', { name: /Retry/ }))
    await new Promise(r => setTimeout(r, 100))
    expect(screen.getByRole('button', { name: /Retry/ })).toBeTruthy()
    expect(screen.getByText(failed)).toBeTruthy()
    expect(sent).toHaveLength(1)
  })
})
