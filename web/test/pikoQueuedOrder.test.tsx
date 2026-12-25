import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, useChat, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { SteerBridge } from '../src/views/SteerBridge'
import { forgetChat } from '../src/chatRecord'

// A new chat's first reply is written by piko. Messages sent during it wait
// in the chat's queue; the chat's piko session view takes over before the
// reply ends, and what is sent from its box goes to piko at once. Every
// message reaches piko once, in the order sent.

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
/** The session, in the middle of the first reply's turn. */
const detail = {
  id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'running', turnId: 't1', turnStartedAt: now,
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [{ kind: 'user', text: 'alpha one' }],
}

/** What piko was given, in order: from the session view (as direction or a
 *  message), and from the chat's stream after the first reply. */
let got: string[]
/** How a direction is answered; a held one waits for `let go`. */
let direction: 'taken' | 'hold'
let held: { text: string; answer: (delivered: boolean) => void }[]
/** Messages and direction waiting to be refused, where the test holds
 *  them: text, and the refusal. */
let refusing: { text: string; refuse: () => void }[] | null
/** The first reply's stream, which ends when the test says. */
let endFirst: () => void
/** The session's list of commands, answered at once or when let go. */
let palette: { held: boolean; release: () => void }

function studio() {
  got = []; direction = 'taken'; held = []; refusing = null
  let answer = () => {}
  const listed = new Promise<void>(r => { answer = r })
  palette = { held: false, release: () => answer() }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    if (refusing && /\/sessions\/s1\/(messages|direction)$/.test(path)) {
      const waiting = refusing
      return new Promise<Response>(resolve => waiting.push({
        text: String(body.text),
        refuse: () => resolve(new Response(JSON.stringify({ title: 'Bad Gateway', status: 502, detail: 'piko did not answer.' }), { status: 502, headers: { 'Content-Type': 'application/problem+json' } })),
      }))
    }
    switch (path) {
      // The Studio holds a steer for a piko chat's reply, which never takes it.
      case '/api/chat/steer': return json(body.withdraw ? { withdrawn: false } : { queued: true })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail, history: undefined, messageCount: 1 }] })
      case '/api/code/machines/studio/sessions/s1': return json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: 1 })
      case '/api/code/machines/studio/sessions/s1/messages':
        got.push(String(body.text))
        return json({ turnId: `t${got.length + 1}`, queued: true })
      case '/api/code/machines/studio/sessions/s1/direction': {
        const text = String(body.text)
        if (direction === 'taken') { got.push(text); return json({ delivered: true, id: `n${got.length}` }) }
        return new Promise<Response>(resolve => held.push({
          text,
          answer: delivered => { if (delivered) got.push(text); resolve(json({ delivered })) },
        }))
      }
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1' }, messages: [] })
      case '/api/code/machines/studio/sessions/s1/images': return json({ path: '/cache/s1/image-1.png' })
      case '/api/code/machines/studio/sessions/s1/palette':
        if (palette.held) await listed
        return json({ commands: [{ name: 'help' }], prompts: [], notListed: [] })
      default: return json({})
    }
  }))
}

const reply = (n: number) => ({ content: 'ok', messageId: `r${n}`, toolCalls: [], finishReason: 'stop', model: null, reasoning: '', responsesOutput: [] })
function makeAdapter() {
  let n = 0
  return {
    conversations: {
      list: async () => [],
      get: async () => ({ id: 'c1', title: 't', messages: [], activeBranchId: null }),
      create: async () => ({ id: 'c1', title: 't' }),
      rename: async () => {}, remove: async () => {},
    },
    models: { list: async () => ({ models: [{ id: 'm', name: 'm' }], unreachableSessions: [], providerIssues: [] }) },
    // The first reply runs until the test ends it; a later stream is a turn
    // piko is given, with the messages that wait for it in order.
    streamCompletion: (req: { messages: { role: string; content: unknown }[] }) => {
      n++
      if (n === 1) return new Promise(res => { endFirst = () => res(reply(1)) })
      const mine = req.messages.filter(m => m.role === 'user').map(m => String(m.content)).filter(t => t !== 'alpha one')
      got.push(...mine)
      return Promise.resolve(reply(n))
    },
  } as unknown as ChatAdapter
}

type Chat = ReturnType<typeof useChat>
let chat: Chat
function Grab() { chat = useChat(); return null }
function Page({ view }: { view: boolean }) {
  return <>
    <Grab />
    <SteerBridge />
    {view && <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />}
  </>
}
let page: ReturnType<typeof render>
let adapter: ChatAdapter
const show = (view: boolean) => page.rerender(
  <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
    <Page view={view} />
  </ChatProvider>,
)
const settle = (ms = 150) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })

/** A new chat, its first message sent and its reply running. */
async function firstReplyRunning() {
  adapter = makeAdapter()
  page = render(
    <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
      <Page view={false} />
    </ChatProvider>,
  )
  await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
  await act(async () => { void chat.sendMessage('alpha one'); await new Promise(r => setTimeout(r, 50)) })
  expect(chat.isStreaming).toBe(true)
}
/** Sent from the Studio's thread, while the reply runs: it waits in the queue. */
async function queue(text: string, attachmentIds?: string[]) {
  await act(async () => { void chat.sendMessage(text, attachmentIds); await new Promise(r => setTimeout(r, 30)) })
}
/** The session view takes the thread's place, and its box takes messages. */
async function sessionView() {
  show(true)
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await settle()
}
async function typeInView(text: string) {
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await settle()
}
async function firstReplyEnds() {
  await act(async () => { endFirst(); await new Promise(r => setTimeout(r, 200)) })
}

beforeEach(() => {
  localStorage.clear(); forgetChat('c1'); studio()
  vi.stubGlobal('createImageBitmap', async () => ({ width: 10, height: 10, close: () => {} }))
  URL.createObjectURL = () => 'blob:preview'
  URL.revokeObjectURL = () => {}
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe('messages sent during a new piko chat’s first reply', () => {
  it('reach piko in the order sent where the second is sent from the session view', async () => {
    await firstReplyRunning()
    await queue('bravo two')
    await sessionView()
    await typeInView('charlie three')
    await firstReplyEnds()
    expect(got).toEqual(['bravo two', 'charlie three'])
  })

  it('reach piko in order with three, and with four', async () => {
    await firstReplyRunning()
    await queue('bravo two')
    await queue('charlie three')
    await sessionView()
    await typeInView('delta four')
    await typeInView('echo five')
    await firstReplyEnds()
    expect(got).toEqual(['bravo two', 'charlie three', 'delta four', 'echo five'])
  })

  it('reach piko in order with one with a file between them, which goes after the reply with those after it', async () => {
    await firstReplyRunning()
    await queue('bravo two')
    await queue('charlie with a file', ['f1'])
    await sessionView()
    await typeInView('delta four')
    // bravo is given to the running turn; the one with the file waits for
    // the reply's end, and delta behind it.
    expect(got).toEqual(['bravo two'])
    await firstReplyEnds()
    expect(got).toEqual(['bravo two', 'charlie with a file', 'delta four'])
  })

  it('leave out one taken back from the queue, the others in order', async () => {
    await firstReplyRunning()
    await queue('bravo two')
    await queue('charlie three')
    act(() => { chat.removeQueuedMessage(chat.queuedMessages[0].id) })
    await sessionView()
    await typeInView('delta four')
    await firstReplyEnds()
    expect(got).toEqual(['charlie three', 'delta four'])
  })

  it('reach piko in order where the reply ends while one goes as direction', async () => {
    direction = 'hold'
    await firstReplyRunning()
    await queue('bravo two')
    await sessionView()
    await typeInView('charlie three')
    await firstReplyEnds()
    // The turn ended before it took bravo: it is sent as a message, and
    // charlie after it.
    expect(held.map(h => h.text)).toEqual(['bravo two'])
    await act(async () => { held[0].answer(false); await new Promise(r => setTimeout(r, 200)) })
    direction = 'taken'
    await settle(300)
    expect(got.filter(t => t === 'bravo two')).toHaveLength(1)
    expect(got.indexOf('bravo two')).toBeLessThan(got.indexOf('charlie three'))
  })

  it('keep words with a picture in the session’s box, with the picture, behind one with a file', async () => {
    await firstReplyRunning()
    await queue('bravo with a file', ['f1'])
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: /\[Image #\d\]/ }, { timeout: 5000 })).toHaveLength(1)
    await typeInView('look at this')
    expect(screen.getByText(/has a picture, so it stays in the box/)).toBeInTheDocument()
    await firstReplyEnds()
    // The words did not go without their picture: both are in the box.
    expect(got).toEqual(['bravo with a file'])
    expect(box().value).toBe('look at this')
    expect(screen.getAllByRole('img', { name: /\[Image #\d\]/ })).toHaveLength(1)
    // The queue has gone, and the line with it.
    await waitFor(() => expect(screen.queryByText(/has a picture, so it stays in the box/)).toBeNull())
  })

  it('reach piko in order where a command goes first and the session’s commands are listed late', async () => {
    palette.held = true
    await firstReplyRunning()
    await queue('/something plain')
    await queue('charlie three')
    await sessionView()
    await settle(300)
    await act(async () => { palette.release(); await new Promise(r => setTimeout(r, 300)) })
    await firstReplyEnds()
    expect(got).toEqual(['/something plain', 'charlie three'])
  })

  it('keep one the session refuses after another chat was opened: its words are in the box as the chat opens again', async () => {
    const waiting: { text: string; refuse: () => void }[] = []
    refusing = waiting
    await firstReplyRunning()
    await queue('bravo two')
    await sessionView()
    await waitFor(() => expect(waiting.map(w => w.text)).toEqual(['bravo two']), { timeout: 5000 })
    // Another chat opened: the session's view closes before the answer.
    show(false)
    await settle()
    refusing = null
    await act(async () => { waiting[0].refuse(); await new Promise(r => setTimeout(r, 300)) })
    expect(got).toEqual([])
    await sessionView()
    await waitFor(() => expect(box().value).toBe('bravo two'), { timeout: 5000 })
    expect(screen.getByText(/did not reach piko, so it is back in the box/)).toBeInTheDocument()
  }, 20000)

  it('go after the reply in order where the session view does not take over', async () => {
    await firstReplyRunning()
    await queue('bravo two')
    await queue('charlie three')
    await firstReplyEnds()
    expect(got).toEqual(['bravo two', 'charlie three'])
  })
})
