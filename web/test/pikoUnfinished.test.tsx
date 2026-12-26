import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'
import { mayBeLost, pikoKeptItSilently, unfinishedOf, unsentOf } from '../src/pwcode/session/NotSent'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
// Each test has its own session: the view keeps a session's transcript.
let n = 0
let sid = 's0'
const listed = () => ({ machineId: 'studio', id: sid, name: 'alpha', status: 'idle', workspace: '/w', createdAt: now, updatedAt: now, messageCount: 1 })
const FAILED = "piko did not finish this reply: the session's events ended before the reply did"
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, timestamp: now, ...more })

/** A session whose history is as given, idle. */
const sessionWith = (history: unknown[]) => ({
  id: sid, machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, history,
})

/** What piko 8.6.0 keeps of a turn its daemon ended mid-reply, after its first words. */
const cut = [
  { kind: 'user', text: 'alpha one', messageId: 'msg-a' },
  { kind: 'assistant', text: 'Working on it. ' },
  { kind: 'assistant', text: '[Request interrupted by the user.]', turnId: 'tn-1' },
]

/** The Studio, with the chat's record and the session as given; what the
 *  view sent the session is returned. A message sent is kept after the rest. */
function studio(messages: unknown[], detail: unknown, opened?: unknown[]) {
  const sent: string[] = []
  const dismissed: string[] = []
  // As the Studio marks a turn as the session is read on the chat's open:
  // the record read after the transcript is served is `opened`, never the
  // first read of it.
  let reads = 0
  let served = false
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const put = path.match(/^\/api\/chat\/conversations\/c1\/messages\/([^/]+)\/dismiss$/)
    if (put && req.method === 'POST') {
      dismissed.push(decodeURIComponent(put[1]!))
      return json({ dismissed: true })
    }
    if (path === `/api/code/machines/studio/sessions/${sid}/messages` && req.method === 'POST') {
      sent.push(((await req.json()) as { text: string }).text)
      return json({ turnId: 't2' })
    }
    const record = () => [
      ...(opened && served && reads > 1 ? opened : messages).map(m => (dismissed.includes((m as { id: string }).id) ? { ...(m as object), dismissed: true } : m)),
      ...sent.map((text, i) => msg(`pwu-${i}`, 'user', text, null)),
    ]
    switch (path) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listed()] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case `/api/code/machines/studio/sessions/${sid}`: return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`:
        served = true
        return json({ tail: detail, from: 0, total: (detail as { history: unknown[] }).history.length })
      case '/api/chat/conversations/c1':
        reads++
        return json({ id: 'c1', title: 't', pwcode: { session: sid }, messages: record() })
      default: return json({})
    }
  }))
  return { sent, dismissed, reads: () => reads }
}

beforeEach(() => { localStorage.clear(); forgetChat('c1'); sid = `s${++n}` })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const view = () => render(
  <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
    <PWCodeSession conversationId="c1" machine="studio" sessionId={sid} username="alex" />
  </ChatProvider>,
)

const alpha = (more = {}) => msg('u1', 'user', 'alpha one', null, { pikoMessage: 'msg-a', ...more })
const failed = () => msg('a1', 'assistant', FAILED, 'u1', { model: 'piko · m' })

describe("a piko turn whose daemon ended mid-reply", () => {
  it('kept by piko: says over the box that it did not finish, and Retry sends it again once', async () => {
    const { sent } = studio([alpha(), failed()], sessionWith(cut))
    view()
    const line = await screen.findByRole('group', { name: 'Reply not finished' }, { timeout: 5000 })
    expect(within(line).getByText(FAILED)).toBeInTheDocument()
    fireEvent.click(within(line).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(sent).toEqual(['alpha one']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Reply not finished' })).toBeNull())
    expect(sent).toEqual(['alpha one'])
  }, 15000)

  it('kept nothing of by piko: the card says piko stopped while answering it, with its words, the chat\'s words for why, Retry and Dismiss', async () => {
    const { dismissed } = studio([alpha({ unsent: true }), failed()], sessionWith([]))
    view()
    const card = await screen.findByRole('group', { name: 'Stopped while answering' }, { timeout: 5000 })
    expect(within(card).getByText('alpha one')).toBeInTheDocument()
    expect(within(card).getByText(FAILED)).toBeInTheDocument()
    expect(within(card).getByText('piko stopped while answering this and kept nothing of it. Retry sends it again at the end of this session.')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Reply not finished' })).toBeNull()
    fireEvent.click(within(card).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(dismissed).toEqual(['u1']))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Stopped while answering' })).toBeNull())
  }, 15000)

  it('marked as kept nothing of as the chat opens: the card shows at the first opening, from one more read of the record', async () => {
    const { reads } = studio([alpha(), failed()], sessionWith([]), [alpha({ unsent: true }), failed()])
    view()
    const card = await screen.findByRole('group', { name: 'Stopped while answering' }, { timeout: 5000 })
    expect(within(card).getByText(FAILED)).toBeInTheDocument()
    expect(reads()).toBe(2)
  }, 15000)

  it('reads the record once only where its last turn is finished', async () => {
    const { reads } = studio([alpha(), msg('a1', 'assistant', 'Done.', 'u1', { model: 'piko · m' })], sessionWith(cut))
    view()
    await screen.findByText('Working on it.', { exact: false }, { timeout: 5000 })
    await new Promise(r => setTimeout(r, 300))
    expect(reads()).toBe(1)
  }, 15000)

  it('a message piko kept nothing of, where piko drew an error after it: its card stays, with its one Retry, as piko\'s error offers none', async () => {
    const said = "piko did not finish this reply: model endpoint answered 500"
    studio([alpha({ unsent: true }), msg('a1', 'assistant', said, 'u1', { model: 'piko · m' })],
      sessionWith([{ kind: 'user', text: 'alpha one', messageId: 'msg-x' }, { kind: 'error', text: 'model endpoint answered 500', turnId: 'tn-1' }]))
    view()
    const card = await screen.findByRole('group', { name: 'Stopped while answering' }, { timeout: 5000 })
    expect(within(card).getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
    expect(screen.queryByRole('group', { name: 'Reply not finished' })).toBeNull()
  }, 15000)

  it('says nothing more where piko drew its own failure for the turn', async () => {
    studio([alpha(), msg('a1', 'assistant', 'piko did not finish this reply: the model failed', 'u1', { model: 'piko · m' })],
      sessionWith([{ kind: 'user', text: 'alpha one', messageId: 'msg-a' }, { kind: 'error', text: 'the model failed', turnId: 'tn-1' }]))
    view()
    await screen.findByText('the model failed', undefined, { timeout: 5000 })
    expect(screen.queryByRole('group', { name: 'Reply not finished' })).toBeNull()
  }, 15000)
})

describe('a piko chat whose message piko lost was sent again', () => {
  it('read as the server gives it, without the old one: one Not sent card, for the message still not sent, and the message sent again once', async () => {
    studio([
      msg('u0', 'user', 'first', null, { pikoMessage: 'msg-0' }),
      msg('a0', 'assistant', 'The first reply.', 'u0', { model: 'piko · m' }),
      msg('q1', 'user', 'bravo two', 'a0', { unsent: true }),
      msg('u9', 'user', 'alpha one', 'q1', { pikoMessage: 'msg-c' }),
      msg('a9', 'assistant', 'Alpha answered.', 'u9', { model: 'piko · m' }),
    ], sessionWith([
      { kind: 'user', text: 'first', messageId: 'msg-0' },
      { kind: 'assistant', text: 'The first reply.', turnId: 'tn-0' },
      { kind: 'user', text: 'alpha one', messageId: 'msg-c' },
      { kind: 'assistant', text: 'Alpha answered.', turnId: 'tn-1' },
    ]))
    view()
    await screen.findByText('Alpha answered.', undefined, { timeout: 5000 })
    const cards = await screen.findAllByRole('group', { name: 'Not sent' })
    expect(cards).toHaveLength(1)
    expect(within(cards[0]!).getByText('bravo two')).toBeInTheDocument()
    expect(screen.getAllByText('alpha one')).toHaveLength(1)
  }, 15000)
})

describe('which turns the chat says did not finish', () => {
  it('only the last, of piko, with piko\'s id, not kept as not sent', () => {
    expect(unfinishedOf([alpha(), failed()])?.id).toBe('u1')
    expect(unfinishedOf([alpha({ pikoMessage: undefined }), failed()])).toBeNull()
    expect(unfinishedOf([alpha({ unsent: true }), failed()])).toBeNull()
    expect(unfinishedOf([alpha(), msg('a1', 'assistant', 'Done.', 'u1', { model: 'piko · m' })])).toBeNull()
    expect(unfinishedOf([alpha(), msg('a1', 'assistant', FAILED, 'u1', { model: 'gpt-x' })])).toBeNull()
    expect(unfinishedOf([alpha(), failed(), msg('u2', 'user', 'next', 'a1', { pikoMessage: 'msg-b' })])).toBeNull()
    expect(unfinishedOf([])).toBeNull()
  })

  it('a message not sent carries the chat\'s words for its turn where they are piko\'s', () => {
    expect(unsentOf([alpha({ unsent: true }), failed()])[0]?.failure).toBe(FAILED)
    // piko's first words kept as the reply, its details ending with why.
    const cut = msg('a1', 'assistant', 'Working on it. ', 'u1', { model: 'piko · m', finishReason: 'unfinished', reasoning: 'piko ran 1 tool call in 2s.\n\n' + FAILED })
    expect(unsentOf([alpha({ unsent: true }), cut])[0]?.failure).toBe(FAILED)
    expect(unfinishedOf([alpha(), cut])?.failure).toBe(FAILED)
    expect(mayBeLost([alpha(), cut])).toBe('u1')
    expect(mayBeLost([alpha(), msg('a1', 'assistant', 'Working on it. ', 'u1', { model: 'piko · m', finishReason: 'stop' })])).toBeNull()
    expect(unsentOf([alpha({ unsent: true })])[0]?.failure).toBeUndefined()
  })

  it('piko kept the message where its words are the last of the person\'s, with no error of piko\'s after', () => {
    const user = { role: 'user', content: 'alpha one' }
    expect(pikoKeptItSilently([user, { role: 'assistant', content: 'Working', parts: [{ kind: 'notice' }] }], 'alpha one')).toBe(true)
    expect(pikoKeptItSilently([user, { role: 'assistant', content: '', parts: [{ kind: 'error' }] }], 'alpha one')).toBe(false)
    expect(pikoKeptItSilently([], 'alpha one')).toBe(false)
  })

  it('the record is read again on the open only where its last turn has piko\'s id and no reply but the chat\'s failure words', () => {
    expect(mayBeLost([alpha()])).toBe('u1')
    expect(mayBeLost([alpha(), failed()])).toBe('u1')
    expect(mayBeLost([alpha(), msg('a1', 'assistant', 'Done.', 'u1', { model: 'piko · m' })])).toBeNull()
    expect(mayBeLost([alpha({ unsent: true }), failed()])).toBeNull()
    expect(mayBeLost([alpha({ pikoMessage: undefined })])).toBeNull()
    expect(mayBeLost([])).toBeNull()
    expect(mayBeLost([alpha(), failed(), msg('ux', 'user', 'never sent', null, { unsent: true })])).toBe('u1')
    expect(mayBeLost([alpha(), failed(), msg('u2', 'user', 'stopped', 'a1', { pikoMessage: 'msg-s' }), msg('a2', 'assistant', 'Stopped.', 'u2', { model: 'piko · m' })])).toBe('u1')
    expect(mayBeLost([alpha(), msg('a1', 'assistant', 'Done.', 'u1', { model: 'piko · m' }), msg('u2', 'user', 'stopped', 'a1', { pikoMessage: 'msg-s' }), msg('a2', 'assistant', 'Stopped.', 'u2', { model: 'piko · m' })])).toBeNull()
  })

  it('a chat read without the message sent again (the server leaves it and its reply out): the same cards, and the same turns', () => {
    // alpha piko lost, sent again as u9; bravo still not sent.
    const whole = [
      alpha({ unsent: true, sentAgainAs: 'u9' }), failed(),
      msg('q1', 'user', 'bravo two', 'a1', { unsent: true }),
      msg('u9', 'user', 'alpha one', 'q1', { pikoMessage: 'msg-c' }),
      msg('a9', 'assistant', FAILED, 'u9', { model: 'piko · m' }),
    ]
    const read = whole.filter(m => m.id !== 'u1' && m.id !== 'a1')
    expect(unsentOf(read)).toEqual(unsentOf(whole))
    expect(unsentOf(read).map(c => c.id)).toEqual(['q1'])
    expect(unfinishedOf(read)).toEqual(unfinishedOf(whole))
    expect(unfinishedOf(read)?.id).toBe('u9')
    expect(mayBeLost(read)).toBe(mayBeLost(whole))
  })
})
