import { act, fireEvent, render, renderHook, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

import type { PublicLibrary } from '../src/api'
import { useChatScope } from '../src/chatScope'
import { LibraryTicks } from '../src/components/LibraryScope'
import { getChatLibrary, setChatLibrary, setChatTools, setLabelScope } from '../src/labelScope'
import { pwClient } from '../src/pwcode/api'
import { heldWhile, rescopeHeld } from '../src/pwcode/session/heldSends'
import { SCOPE_HEADER, tellChatScope } from '../src/pwcode/sentScope'
import { showSessionOf } from '../src/pwcode/sessionChat'
import { useTellScope } from '../src/pwcode/useTellScope'
import { resetScopesForTests } from '../src/scope'

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const CHAT = '22222222-0000-4000-8000-0000000000a1'

function studio() {
  const seen: Request[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    seen.push(input as Request)
    await (input as Request).text()
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return seen
}
const scopeOf = (r: Request) => {
  const h = r.headers.get(SCOPE_HEADER)
  return h === null ? null : JSON.parse(decodeURIComponent(h))
}
const post = (route: string, body: object, id = 's1') => pwClient.POST(`/api/code/machines/{machine}/sessions/{id}/${route}` as never, { params: { path: { machine: 'studio', id } }, body } as never)
const OTHER = '22222222-0000-4000-8000-0000000000b2'

beforeEach(() => { setChatLibrary(null); setLabelScope([]); setChatTools(null) })
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe("a running piko chat's messages", () => {
  it("carry the chat's Scope: its libraries, labels and the tools left on", async () => {
    const seen = studio()
    const stop = showSessionOf(CHAT, 'studio', 's1')
    setChatLibrary(['desktop', 'projects'])
    setLabelScope(['finance'])
    setChatTools(['search', 'workflows'])
    await post('messages', { text: 'hello', sendId: 'snd-1' })
    expect(scopeOf(seen.at(-1)!)).toEqual({ library: ['desktop', 'projects'], labelScope: ['finance'], tools: ['search', 'workflows'] })
    // A steer, Send now and a command carry it too; a read does not.
    for (const route of ['direction', 'direction/now', 'commands', 'subagents/a1/direction']) {
      await post(route, { text: 'x' })
      expect(scopeOf(seen.at(-1)!), route).not.toBeNull()
    }
    await pwClient.GET('/api/code/machines/{machine}/sessions/{id}/palette', { params: { path: { machine: 'studio', id: 's1' } } })
    expect(scopeOf(seen.at(-1)!)).toBeNull()
    // Tools not read yet are left out, so the chat keeps its own.
    setChatTools(null)
    await post('messages', { text: 'again', sendId: 'snd-2' })
    expect(scopeOf(seen.at(-1)!)).toEqual({ library: ['desktop', 'projects'], labelScope: ['finance'] })
    stop()
    // A session no chat shows has no chat's Scope.
    await post('messages', { text: 'elsewhere', sendId: 'snd-3' })
    expect(scopeOf(seen.at(-1)!)).toBeNull()
  })

  it('carry the Scope the person had when they sent, in each try of the send', async () => {
    const seen = studio()
    const stop = showSessionOf(CHAT, 'studio', 's1')
    setChatLibrary('all')
    let go!: () => void
    const waited = new Promise<void>(r => { go = r })
    // Sent with every library; the person unticks one before it goes.
    const sent = heldWhile(CHAT, 'studio', 's1', async () => { await waited; return post('messages', { text: 'kept', sendId: 'snd-9' }) })
    setChatLibrary(['desktop'])
    go()
    await sent
    expect(scopeOf(seen.at(-1)!)?.library).toBe('all')
    // The next send has the Scope as it is now.
    await heldWhile(CHAT, 'studio', 's1', () => post('messages', { text: 'next', sendId: 'snd-10' }))
    expect(scopeOf(seen.at(-1)!)?.library).toEqual(['desktop'])
    stop()
  })
})

describe("a change in the open chat's Scope menu", () => {
  it("goes to the chat's sends under way, so one that goes later does not take it back", async () => {
    const seen = studio()
    const stops = [showSessionOf(CHAT, 'studio', 's1'), showSessionOf(OTHER, 'studio', 's2')]
    setChatLibrary('all')
    let go!: () => void
    const waited = new Promise<void>(r => { go = r })
    // Both sent with every library; the person unticks one with the first
    // chat open, and its sends are told.
    const mine = heldWhile(CHAT, 'studio', 's1', async () => { await waited; return post('messages', { text: 'mine', sendId: 'snd-20' }) })
    const theirs = heldWhile(OTHER, 'studio', 's2', async () => { await waited; return post('messages', { text: 'theirs', sendId: 'snd-21' }, 's2') })
    setChatLibrary(['desktop'])
    rescopeHeld(CHAT)
    go()
    await Promise.all([mine, theirs])
    const to = (id: string) => scopeOf(seen.find(r => r.url.includes(`/sessions/${id}/messages`))!)
    expect(to('s1')?.library).toEqual(['desktop'])
    // Another chat's send keeps the Scope it was sent with.
    expect(to('s2')?.library).toBe('all')
    stops.forEach(s => s())
  })

  it('goes one at a time, and of those waiting only the newest', async () => {
    const bodies: unknown[] = []
    let answer!: () => void
    const held = new Promise<void>(r => { answer = r })
    vi.stubGlobal('fetch', vi.fn(async (_u: string, init: RequestInit) => {
      bodies.push(JSON.parse(String(init.body)).library)
      if (bodies.length === 1) await held
      return new Response('{"took":true}', { status: 200 })
    }))
    setChatLibrary(['desktop', 'papers'])
    tellChatScope(CHAT)
    setChatLibrary(['desktop'])
    tellChatScope(CHAT)
    setChatLibrary(['projects'])
    tellChatScope(CHAT)
    await Promise.resolve()
    // The first is held back: nothing else goes while it is on its way.
    expect(bodies).toEqual([['desktop', 'papers']])
    answer()
    await vi.waitFor(() => expect(bodies).toHaveLength(2))
    expect(bodies).toEqual([['desktop', 'papers'], ['projects']])
    await new Promise(r => setTimeout(r, 20))
    expect(bodies).toHaveLength(2)
  })
})

describe('a change made before the page knows what answers a new chat', () => {
  const told = () => {
    const seen: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (u: string, init: RequestInit) => { seen.push(`${u} ${JSON.parse(String(init.body)).library}`); return new Response('{}', { status: 200 }) }))
    return seen
  }
  const url = (chat: string) => `/api/chat/pwcode/${chat}/scope`

  it('is told once the page does, and once only', () => {
    const seen = told()
    const { result, rerender } = renderHook(({ chat, on }) => useTellScope(chat, on), { initialProps: { chat: CHAT as string, on: false } })
    setChatLibrary(['desktop'])
    act(() => result.current())
    expect(seen).toEqual([])
    rerender({ chat: CHAT, on: true })
    expect(seen).toEqual([`${url(CHAT)} desktop`])
    rerender({ chat: CHAT, on: false })
    rerender({ chat: CHAT, on: true })
    expect(seen).toHaveLength(1)
  })

  it('is not told to another chat opened meanwhile, nor is a chat told where nothing changed', () => {
    const seen = told()
    const { result, rerender } = renderHook(({ chat, on }) => useTellScope(chat, on), { initialProps: { chat: CHAT as string, on: false } })
    setChatLibrary(['desktop'])
    act(() => result.current())
    rerender({ chat: OTHER, on: true })
    rerender({ chat: CHAT, on: true })
    expect(seen).toEqual([])
  })
})

describe("the chat's Scope menu", () => {
  beforeEach(() => { localStorage.clear(); resetScopesForTests() })
  const lib = (id: string, label: string): PublicLibrary => ({ id, label, primary: id === 'kb', writable: true, pinned: id === 'kb', source: true, caps: { index: true, fullText: true, vectors: true }, meaning: 'on' })
  const THREE = [lib('kb', 'Notes'), lib('desktop', 'Desktop'), lib('projects', 'Projects')]

  it('has the new choice in place for what is sent when it tells the open chat', () => {
    const told: unknown[] = []
    function Scope() {
      const [scope, setScope] = useChatScope(THREE, () => told.push(getChatLibrary()))
      return <LibraryTicks libraries={THREE} value={scope} onChange={setScope} />
    }
    render(<Scope />)
    // Opening it tells nothing.
    expect(told).toEqual([])
    act(() => { fireEvent.click(within(screen.getByRole('group', { name: 'Libraries to include' })).getByRole('checkbox', { name: /^Projects( · |$)/ })) })
    expect(told).toEqual([['kb', 'desktop']])
  })
})
