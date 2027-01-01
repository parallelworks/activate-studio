import { act, fireEvent, render, screen, within } from '@testing-library/react'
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
import { heldWhile } from '../src/pwcode/session/heldSends'
import { SCOPE_HEADER } from '../src/pwcode/sentScope'
import { showSessionOf } from '../src/pwcode/sessionChat'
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
const post = (route: string, body: object) => pwClient.POST(`/api/code/machines/{machine}/sessions/{id}/${route}` as never, { params: { path: { machine: 'studio', id: 's1' } }, body } as never)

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
