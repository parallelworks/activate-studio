import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, useChat, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { SteerBridge } from '../src/views/SteerBridge'
import { forgetChat } from '../src/chatRecord'
import { PIKO_OFFER_EVENT, readPikoOffer } from '../src/pwcode/pikoOffer'
import { forgetPikoGone, markPikoGone, pikoGoneImages } from '../src/pwcode/pikoGoneMark'
import { useChatLink } from '../src/pwcode/useChatLink'
import { PWCodeToolsNote } from '../src/pwcode/ToolsNote'

// A message piko never got, as piko went from this computer while the chat
// was open: the server refuses it with pikoGone, the chat shows the line,
// and the words are in the box of the chat that shows it, whole. Sent
// again once piko is back, piko gets them once.

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const GONE = 'piko is not on this computer any more.'
const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const MISSING = { state: 'missing', byHand: { command: 'curl -fsSL https://activate.example/cli/install.sh | bash' } }
const INSTALLED = { state: 'ready', signIn: 'endpoint', installed: { path: '/home/alex/.local/bin/pw', kind: 'pw', version: 'v8.5.0' }, ours: true }

/** A picture's name. Its number goes past every picture sent from this page
 *  to the session before, which the tests here share. */
const IMAGE = /^\[Image #\d+\]$/

/** What piko was given, in order, as a message or as direction. */
let got: string[]
/** The pictures each message piko was given went with. */
let gotImages: number[]
/** piko gone: what is sent to it is refused with pikoGone, after `late` ms
 *  (the Studio tries to start it first). */
let gone: boolean | 'plain'
let late: number
/** The session's own read says piko is gone too, while gone (as the
 *  server does once its start found pw nowhere). */
let readGone: boolean
/** Why the chat's session lacks the Studio's tools, as the chat's record
 *  keeps it (none: ''). */
let toolsError: string
let offer: Record<string, unknown>
/** The session: idle, or running the chat's first reply. */
let running: boolean

function studio() {
  got = []; gotImages = []; gone = false; readGone = false; toolsError = ''; late = 150; offer = MISSING; running = false
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    const detail = running
      ? { id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'running', turnId: 't1', turnStartedAt: now, permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1, history: [{ kind: 'user', text: 'alpha one' }] }
      : { id: 's1', machineId: 'studio', workspace: '/w', model: 'm', status: 'idle', permissionMode: 'default', createdAt: now, updatedAt: now, messages: 2, lastSeq: 2, history: [{ kind: 'user', text: 'alpha one' }, { kind: 'assistant', text: 'It says hello.' }, { kind: 'turn_end', turnEnd: { durationMs: 1000, endedAt: now } }] }
    const refused = async () => {
      await new Promise(r => setTimeout(r, late))
      if (gone === 'plain') return json({ title: 'Bad Gateway', status: 502, detail: 'piko did not answer.' }, 502)
      return json({ title: 'Service Unavailable', status: 503, detail: GONE, pikoGone: true }, 503)
    }
    switch (path) {
      case '/api/piko/offer': return json(offer)
      case '/api/chat/steer': return json(body.withdraw ? { withdrawn: false } : { queued: true })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail, history: undefined, messageCount: 1 }] })
      case '/api/code/machines/studio/sessions/s1': return gone && readGone ? json({ title: 'Service Unavailable', status: 503, detail: GONE, pikoGone: true }, 503) : json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, from: 0, total: detail.history.length })
      case '/api/code/machines/studio/sessions/s1/messages':
        if (gone) return refused()
        got.push(String(body.text))
        gotImages.push((body.images as unknown[] | undefined)?.length ?? 0)
        return json({ turnId: `t${got.length + 1}`, queued: running })
      case '/api/code/machines/studio/sessions/s1/direction':
        if (gone) return refused()
        got.push(String(body.text))
        gotImages.push((body.images as unknown[] | undefined)?.length ?? 0)
        return json({ delivered: true, id: `n${got.length}` })
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1', ...(toolsError ? { toolsError } : {}) }, messages: [] })
      case '/api/code/machines/studio/sessions/s1/images': return json({ path: '/cache/s1/image-1.png' })
      case '/api/code/machines/studio/sessions/s1/palette': return json({ commands: [{ name: 'help' }], prompts: [], notListed: [] })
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
    // The first reply runs until the test ends; a later stream is a turn
    // piko is given.
    streamCompletion: (req: { messages: { role: string; content: unknown }[] }) => {
      n++
      if (n === 1) return new Promise(() => {})
      got.push(...req.messages.filter(m => m.role === 'user').map(m => String(m.content)).filter(t => t !== 'alpha one'))
      return Promise.resolve(reply(n))
    },
  } as unknown as ChatAdapter
}

type Chat = ReturnType<typeof useChat>
let chat: Chat
function Grab() { chat = useChat(); return null }
/** The chat's notes, as the chat page gives them: its tools line. */
function Notes() {
  const { link } = useChatLink('c1')
  return link ? <PWCodeToolsNote conversationId="c1" link={link} /> : null
}
function Page({ view }: { view: boolean }) {
  return <>
    <Grab />
    <SteerBridge />
    {view && <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" notes={<Notes />} />}
  </>
}
let page: ReturnType<typeof render>
let adapter: ChatAdapter
const wrap = (view: boolean) => (
  <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
    <Page view={view} />
  </ChatProvider>
)
const settle = (ms = 150) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
async function send(text: string) {
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await settle()
}
const goneSaid = () => (document.body.textContent ?? '').split(GONE).length - 1

/** The chat, its session view open where the offer last said pw is not
 *  here, and its piko still answering. */
async function chatOpen() {
  adapter = makeAdapter()
  await readPikoOffer()
  page = render(wrap(false))
  await waitFor(() => expect(chat.selectedProvider).toBeTruthy(), { timeout: 5000 })
}
async function sessionView() {
  page.rerender(wrap(true))
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await settle(300)
}
/** A new chat, its first message sent and its reply (piko's) running. */
async function firstReplyRunning() {
  running = true
  await chatOpen()
  await act(async () => { void chat.sendMessage('alpha one'); await new Promise(r => setTimeout(r, 50)) })
  expect(chat.isStreaming).toBe(true)
}
/** The line, with Install piko, and the words in its box, whole. */
async function lineWith(words: string) {
  expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toHaveTextContent(GONE)
  expect(screen.getByRole('button', { name: 'Install piko' })).toBeInTheDocument()
  await settle(300)
  expect(box().value).toBe(words)
  expect(goneSaid()).toBe(1)
}
/** piko installed again: the chat goes on, its words still in the box;
 *  sent, piko gets them once. */
async function backAndSent(words: string) {
  gone = false
  offer = INSTALLED
  act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
  await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await settle(300)
  expect(box().value).toBe(words)
  fireEvent.keyDown(box(), { key: 'Enter' })
  await waitFor(() => expect(got).toContain(words), { timeout: 5000 })
  await settle(500)
  expect(got.filter(t => t === words)).toHaveLength(1)
  expect(goneSaid()).toBe(0)
}

beforeEach(() => {
  localStorage.clear(); forgetChat('c1'); forgetPikoGone(); pikoGoneImages.clear(); studio()
  vi.stubGlobal('createImageBitmap', async () => ({ width: 10, height: 10, close: () => {} }))
  URL.createObjectURL = () => 'blob:preview'
  URL.revokeObjectURL = () => {}
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe('a message refused as piko is gone from this computer', () => {
  it('is in the box of the chat that shows the line, and piko gets it once after Install', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    await send('And the shipment notes?')
    await lineWith('And the shipment notes?')
    await backAndSent('And the shipment notes?')
  }, 20000)

  // pw back on this computer before the page reads the offer again: Enter
  // under the line asks the session, which answers, and the words go then,
  // once, as the session's view opens (not only on a second Enter).
  it('sent from under the line once pw is back, before the offer says so, goes once as piko answers', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    await send('the words after pw')
    await lineWith('the words after pw')
    gone = false
    fireEvent.keyDown(box(), { key: 'Enter' })
    await waitFor(() => expect(got).toContain('the words after pw'), { timeout: 5000 })
    await settle(500)
    expect(got.filter(t => t === 'the words after pw')).toHaveLength(1)
    expect(goneSaid()).toBe(0)
    expect(box().value).toBe('')
  }, 20000)

  // The line says piko is gone, with Install: a note on the session's
  // tools, which no piko can take now, is not beside it (one the Studio
  // kept from a check just before the refusal).
  it('shows the line without a note on the session\'s tools', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    toolsError = 'piko did not answer: piko daemon unreachable: ENOENT'
    await send('the pump curve')
    await lineWith('the pump curve')
    await settle(300)
    expect(document.body.textContent).not.toContain("does not have the Studio's tools")
  }, 20000)

  // A note on the tools the next message's check cleared goes as that
  // message is answered, not only once the chat is opened again.
  it('a note on the session\'s tools that the next message cleared goes with it', async () => {
    toolsError = 'piko did not answer: piko daemon unreachable: ENOENT'
    await chatOpen()
    await sessionView()
    expect(await screen.findByText(/does not have the Studio's tools/, {}, { timeout: 5000 })).toBeInTheDocument()
    toolsError = ''
    await send('and the valve sizes?')
    await waitFor(() => expect(got).toContain('and the valve sizes?'), { timeout: 5000 })
    await waitFor(() => expect(screen.queryByText(/does not have the Studio's tools/)).toBeNull(), { timeout: 5000 })
  }, 20000)

  // Still gone: the words stay in the box under the line, as before.
  it('sent from under the line while piko is still gone, stays in the box', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    await send('still not there')
    await lineWith('still not there')
    readGone = true
    fireEvent.keyDown(box(), { key: 'Enter' })
    await settle(800)
    await lineWith('still not there')
    expect(got).toEqual([])
  }, 20000)

  it('is in the box where the refusal comes at once, as where it comes late', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    late = 0
    await send('the first words')
    await lineWith('the first words')
  }, 15000)

  it('is in the box where the server says piko is gone for the chat while the send waits', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    late = 1000
    await send('said while it waits')
    act(() => { markPikoGone({ session: 's1' }) })
    await settle(200)
    await lineWith('said while it waits')
  }, 15000)

  it('is in the box where it was refused before the server said piko is gone', async () => {
    await chatOpen()
    await sessionView()
    gone = 'plain'
    await send('refused first')
    await settle(300)
    act(() => { markPikoGone({ session: 's1' }) })
    await lineWith('refused first')
  }, 15000)

  it('two refused, each comes back on its own lines, not run together', async () => {
    await chatOpen()
    await sessionView()
    gone = true
    late = 600
    fireEvent.change(box(), { target: { value: 'the first words' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    await settle(50)
    fireEvent.change(box(), { target: { value: 'the second words' } })
    fireEvent.keyDown(box(), { key: 'Enter' })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toBeInTheDocument()
    await settle(1000)
    // Each as sent, apart (the composer puts one refused ahead of what the
    // box holds).
    expect(box().value.split('\n\n').sort()).toEqual(['the first words', 'the second words'])
  }, 15000)

  it('sent as direction to a running turn, is in the box of the chat that shows the line, and piko gets it once after Install', async () => {
    await firstReplyRunning()
    await sessionView()
    gone = true
    await send('charlie three')
    await lineWith('charlie three')
    await backAndSent('charlie three')
  }, 20000)

  it('queued in the chat and handed to the session as it opens, is in the box of the chat that shows the line', async () => {
    await firstReplyRunning()
    await act(async () => { void chat.sendMessage('bravo two'); await new Promise(r => setTimeout(r, 30)) })
    gone = true
    page.rerender(wrap(true))
    await lineWith('bravo two')
    await backAndSent('bravo two')
  }, 20000)

  it('keeps the picture that went with it, which is back in the box once piko is', async () => {
    await chatOpen()
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: /\[Image #\d\]/ }, { timeout: 5000 })).toHaveLength(1)
    gone = true
    await send('look at this')
    await lineWith('look at this')
    gone = false
    offer = INSTALLED
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    expect(await screen.findAllByRole('img', { name: /\[Image #\d\]/ }, { timeout: 5000 })).toHaveLength(1)
    expect(box().value).toBe('look at this')
  }, 20000)

  it('waiting in the box as the server says piko is gone for the chat, is kept, and back once piko is', async () => {
    await chatOpen()
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
    await settle(300)
    act(() => { markPikoGone({ session: 's1' }) })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toBeInTheDocument()
    await settle(300)
    expect(screen.getAllByRole('img', { name: IMAGE })).toHaveLength(1)
    offer = INSTALLED
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
    expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
  }, 20000)

  it('put back by a refusal and taken out in a box that stays open, does not come back as the box closes', async () => {
    await chatOpen()
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
    // Refused without piko said gone: the session's view stays, the
    // picture back in its box.
    gone = 'plain'
    await send('look at this')
    await settle(500)
    expect(screen.queryByTestId('piko-gone')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /^Remove \[Image #\d+\]$/ }))
    await settle(100)
    expect(screen.queryAllByRole('img', { name: IMAGE })).toHaveLength(0)
    act(() => { markPikoGone({ session: 's1' }) })
    expect(await screen.findByTestId('piko-gone', {}, { timeout: 5000 })).toBeInTheDocument()
    await settle(300)
    expect(screen.queryAllByRole('img', { name: /\[Image #\d\]/ })).toHaveLength(0)
  }, 20000)

  it('waiting in the box of a session view closed for another reason (another chat opened), is not kept, as before', async () => {
    await chatOpen()
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
    await settle(300)
    page.rerender(wrap(false))
    await settle(300)
    expect(pikoGoneImages.has('s1')).toBe(false)
    await sessionView()
    expect(screen.queryAllByRole('img', { name: /\[Image #\d\]/ })).toHaveLength(0)
  }, 20000)

  it('taken out under the line, is not kept', async () => {
    await chatOpen()
    await sessionView()
    fireEvent.paste(box(), { clipboardData: { files: [new File(['png'], 'shot.png', { type: 'image/png' })], getData: () => '' } })
    expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
    gone = true
    await send('look at this')
    await lineWith('look at this')
    fireEvent.click(await screen.findByRole('button', { name: /^Remove \[Image #\d+\]$/ }))
    expect(screen.queryAllByRole('img', { name: IMAGE })).toHaveLength(0)
    await backAndSent('look at this')
    expect(screen.queryAllByRole('img', { name: /\[Image #\d\]/ })).toHaveLength(0)
    expect(gotImages).toEqual([0])
  }, 20000)

  // As a person does it: the picture added with +, the words typed, Enter a
  // moment later. The message is drawn as sent with its picture's
  // placeholder while the Studio tries to start piko, until the refusal,
  // which puts the picture back in the composer as the line takes the
  // session's view's place: here in one render (the page drawn only once
  // the refusal is in, as a busy page can), where the composer never shows
  // it before it closes.
  for (const [when, ms] of [['late', 2000], ['quickly', 150]] as const) {
    it(`added with +, refused ${when}, is shown under the line, and goes with the words once piko is back`, async () => {
      await chatOpen()
      await sessionView()
      const plus = document.querySelector<HTMLInputElement>('input[type="file"]')!
      Object.defineProperty(plus, 'files', { configurable: true, value: [new File(['png'], 'shot.png', { type: 'image/png' })] })
      fireEvent.change(plus)
      expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
      gone = true
      late = ms
      fireEvent.change(box(), { target: { value: 'look at this' } })
      await settle(30)
      fireEvent.keyDown(box(), { key: 'Enter' })
      await settle(ms + 500)
      await lineWith('look at this')
      // The line's box: the picture, kept to go with the words.
      expect(screen.getAllByRole('img', { name: IMAGE })).toHaveLength(1)
      gone = false
      offer = INSTALLED
      act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
      await waitFor(() => expect(screen.queryByTestId('piko-gone')).toBeNull(), { timeout: 5000 })
      expect(await screen.findAllByRole('img', { name: IMAGE }, { timeout: 5000 })).toHaveLength(1)
      await settle(300)
      expect(box().value).toBe('look at this')
      fireEvent.keyDown(box(), { key: 'Enter' })
      await waitFor(() => expect(got).toContainEqual(expect.stringMatching(/^look at this \[Image #\d+\]$/)), { timeout: 5000 })
      expect(gotImages).toEqual([1])
    }, 20000)
  }
})
