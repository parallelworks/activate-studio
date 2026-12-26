import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// A send from a piko chat's session view names its chat from the moment
// the person sends it, and an answer that kept it, or said the chat is no
// longer on the Studio, ends that send alone: nothing more of it goes to
// piko, and every other message typed is still sent, kept or said.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const CHAT = 'c1'
/** Each test's own session, as the view keeps a session's sends between views. */
let sid = 's0'
const NEW = '33333333-0000-4000-8000-000000000002'
const KEPT = 'This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.'
const GONE = 'This chat is no longer on the Studio.'
const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
/** The session: with a turn running what is typed steers it; idle, it goes as a message. */
let status: 'running' | 'idle'
const detailOf = (id: string) => ({
  id, machineId: 'studio', workspace: '/w', model: 'm', status, ...(status === 'running' && { turnId: 't1', turnStartedAt: now }),
  permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [{ kind: 'user', text: 'alpha one' }],
})

type Answer = 'kept' | 'gone' | 'taken'
/** Each send request that reached the Studio: its route, words and chat. */
let sent: { route: string; text: string; chat: string | null }[]
/** The send requests waiting for the test's answer, in the order they came. */
let held: ((a: Answer) => void)[]

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status >= 400 ? 'application/problem+json' : 'application/json' } })
const answer = (a: Answer, route: string) => {
  if (a === 'kept') return json({ title: 'Not Found', status: 404, detail: KEPT, error: KEPT, keptIn: NEW }, 404)
  if (a === 'gone') return json({ title: 'Not Found', status: 404, detail: GONE }, 404)
  return route === 'direction' ? json({ delivered: true, id: `n${sent.length}` }) : json({ turnId: `t${sent.length + 1}`, queued: status === 'running' })
}

beforeEach(() => {
  localStorage.clear(); forgetChat(CHAT)
  sent = []; held = []; status = 'running'
  sid = `s${Number(sid.slice(1)) + 1}`
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const path = new URL(req.url, 'http://studio.example').pathname
    const body = req.method === 'POST' ? await req.clone().json().catch(() => ({})) as Record<string, unknown> : {}
    const route = new RegExp(`/sessions/${sid}/(messages|direction)$`).exec(path)?.[1]
    if (route) {
      sent.push({ route, text: String(body.text), chat: req.headers.get('X-Studio-Chat') })
      return new Promise<Response>(resolve => held.push(a => resolve(answer(a, route))))
    }
    const detail = detailOf(sid)
    switch (path.replace(`/sessions/${sid}`, '/sessions/S')) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ ...detail, history: undefined, messageCount: 1 }] })
      case '/api/code/machines/studio/sessions/S': return json(detail)
      case '/api/code/machines/studio/sessions/S/transcript': return json({ tail: detail, from: 0, total: 1 })
      case '/api/chat/conversations/c1': return json({ id: CHAT, title: 't', pwcode: { session: sid }, messages: [] })
      case '/api/code/machines/studio/sessions/S/palette': return json({ commands: [{ name: 'help' }], prompts: [], notListed: [] })
      default: return json({})
    }
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = {
  conversations: { list: async () => [], get: async () => ({ id: CHAT, title: 't', messages: [], activeBranchId: null }), create: async () => ({ id: CHAT, title: 't' }), rename: async () => {}, remove: async () => {} },
  models: { list: async () => ({ models: [{ id: 'm', name: 'm' }], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: async () => ({ content: 'ok', messageId: 'r1', toolCalls: [], finishReason: 'stop', model: null, reasoning: '', responsesOutput: [] }),
} as unknown as ChatAdapter

let page: ReturnType<typeof render>
const tree = (view: boolean) => (
  <ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
    {view && <PWCodeSession conversationId={CHAT} machine="studio" sessionId={sid} username="alex" />}
  </ChatProvider>
)
const settle = (ms = 200) => act(async () => { await new Promise(r => setTimeout(r, ms)) })
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Message to this session' })
async function openView() {
  page = render(tree(true))
  await waitFor(() => expect(box()).toBeEnabled(), { timeout: 5000 })
  await settle()
}
async function type(text: string) {
  fireEvent.change(box(), { target: { value: text } })
  fireEvent.keyDown(box(), { key: 'Enter' })
  await settle()
}
/** Answers the oldest send request waiting. */
async function release(a: Answer) {
  expect(held.length).toBeGreaterThan(0)
  await act(async () => { held.shift()!(a); await new Promise(r => setTimeout(r, 300)) })
}
/** What reached the Studio, each try with its words and chat (a message
 *  taken idle starts a turn, so the next may go as a steer). */
const reached = () => sent.map(s => `${s.text}:${s.chat}`)

describe('a send from the session view of a chat no longer on the Studio', () => {
  for (const a of ['kept', 'gone'] as const) {
    it(`answered ${a} as a steer, is not sent again as a message`, async () => {
      await openView()
      await type('steer it this way')
      await release(a)
      await settle(300)
      expect(sent.map(s => `${s.route}:${s.text}:${s.chat}`)).toEqual([`direction:steer it this way:${CHAT}`])
    })
  }

  it('names its chat when it goes after the view is gone', async () => {
    await openView()
    await type('first while it runs')
    await type('second behind it')
    // The second waits behind the first; the chat's view closes meanwhile.
    expect(sent.map(s => s.text)).toEqual(['first while it runs'])
    page.rerender(tree(false))
    await release('taken')
    expect(reached()).toEqual([`first while it runs:${CHAT}`, `second behind it:${CHAT}`])
  })

  for (const s of ['idle', 'running'] as const) {
    for (const close of [false, true]) {
      it(`a queue of three, the first kept: the others still go (${s}, view ${close ? 'closed' : 'open'})`, async () => {
        status = s
        await openView()
        await type('first one')
        await type('second one')
        await type('third one')
        expect(sent.map(x => x.text)).toEqual(['first one'])
        if (close) page.rerender(tree(false))
        await release('kept')
        await release('taken')
        await release('taken')
        expect(reached()).toEqual(['first one', 'second one', 'third one'].map(t => `${t}:${CHAT}`))
        expect(held).toEqual([])
      })
    }

    for (const first of ['kept', 'gone'] as const) {
      it(`two with the same words, the first answered ${first}: the second still goes (${s})`, async () => {
        status = s
        await openView()
        await type('same words')
        await type('same words')
        await release(first)
        await release('kept')
        expect(reached()).toEqual([`same words:${CHAT}`, `same words:${CHAT}`])
        expect(held).toEqual([])
      })
    }
  }
})
