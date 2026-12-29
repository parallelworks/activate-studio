import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useState } from 'react'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import type { PwCodeMachine } from '@parallelworks/piko'
import { StudioChatLayout } from '../src/components/ChatList'
import { chatTurned } from '../src/chatTurn'
import { type Notices, refreshNotices, setFrontChat, useNoticesRead } from '../src/notices'

// The chat list's order: by each chat's last turn, the chats that work or
// wait first under Active, and nothing moving under the pointer or focus.

const machine = { id: 'm1', name: 'example-box', kind: 'existing', status: 'connected', hostname: 'box.example', daemonId: 'd1' } as unknown as PwCodeMachine
const min = 60_000
const day = 86_400_000
const ago = (ms: number) => new Date(Date.now() - ms).toISOString()

interface Row { id: string; title: string; createdAt: string; updatedAt?: string; lastTurnAt?: string; isOwner: boolean }
let answer: Partial<Notices>
let rows: Row[]
let lists: number

beforeEach(() => {
  answer = { items: [], chats: {}, listed: true, machines: [machine], sessions: [] }
  lists = 0
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input instanceof Request ? input.url : input)
    const out = url.startsWith('/api/notices') ? answer : url === '/api/config' ? { appName: 'Studio', platform: true, user: { id: 'u', username: 'alex' } } : {}
    return new Response(JSON.stringify(out), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  setFrontChat(null)
})
afterEach(() => { vi.unstubAllGlobals() })

function Reader() {
  useNoticesRead(true)
  return null
}

function Page() {
  const [id, setId] = useState<string | null>(null)
  const adapter = useState(() => ({
    conversations: { list: async () => { lists++; return rows.map(r => ({ ...r })) }, get: async () => null, create: async () => rows[0], rename: async () => {}, delete: async () => {} },
    models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
  }) as unknown as ChatAdapter)[0]
  return (
    <ChatProvider adapter={adapter} currentUser={{ id: 'u', username: 'alex' } as never} activeConversationId={id} navigation={{ toConversation: setId, toNewChat: () => setId(null) } as never}>
      <StudioChatLayout sidebarMode="inline" sidebarTop={() => <input aria-label="top" />}><p>thread</p></StudioChatLayout>
    </ChatProvider>
  )
}

/** Each group's heading and its rows' titles, in the order shown. */
function shown(container: HTMLElement) {
  return [...container.querySelectorAll<HTMLElement>('[data-testid="chat-list-group"]')].map(h => {
    const titles = [...h.parentElement!.querySelectorAll('[data-sidebar-row]')].map(r => rows.find(c => r.textContent!.includes(c.title))?.title)
    return `${h.textContent!.replace(/\d+$/, '').trim()}: ${titles.join(', ')}`
  })
}

const rowOf = (container: HTMLElement, title: string) => [...container.querySelectorAll<HTMLElement>('[data-sidebar-row]')].find(r => r.textContent!.includes(title))!
const timeOf = (container: HTMLElement, title: string) => Date.parse(rowOf(container, title).querySelector('time')!.getAttribute('datetime')!)
const notices = async (chats: Notices['chats']) => {
  answer = { ...answer, chats }
  await act(async () => { refreshNotices({ after: 0 }); await new Promise(r => setTimeout(r, 20)) })
}

describe('the chat list', () => {
  it('lists each chat by its last turn: its time, its day and its place', async () => {
    rows = [
      // As the server listed them before, by when each was made.
      { id: 'c-new', title: 'Made today', createdAt: ago(10 * min), updatedAt: ago(10 * min), lastTurnAt: ago(10 * min), isOwner: true },
      { id: 'c-two', title: 'Made two hours ago', createdAt: ago(120 * min), updatedAt: ago(120 * min), lastTurnAt: ago(5 * min), isOwner: true },
      // Renamed a minute ago, last used three days ago.
      { id: 'c-ren', title: 'Renamed', createdAt: ago(40 * day), updatedAt: ago(min), lastTurnAt: ago(3 * day), isOwner: true },
      // From a server that says no last turn: by when it changed.
      { id: 'c-old', title: 'From before', createdAt: ago(60 * day), updatedAt: ago(4 * day), isOwner: true },
    ]
    const { container } = render(<><Reader /><Page /></>)
    await screen.findByText('Renamed')
    expect(shown(container)).toEqual(['Today: Made two hours ago, Made today', 'This week: Renamed, From before'])
    expect(timeOf(container, 'Renamed')).toBe(Date.parse(rows[2].lastTurnAt!))
    expect(timeOf(container, 'From before')).toBe(Date.parse(rows[3].updatedAt!))
  })

  it('puts a chat that works under Active, and holds its order while the pointer is over it', async () => {
    rows = [
      { id: 'c-a', title: 'Chat A', createdAt: ago(30 * min), lastTurnAt: ago(min), isOwner: true },
      { id: 'c-b', title: 'Chat B', createdAt: ago(20 * min), lastTurnAt: ago(2 * min), isOwner: true },
    ]
    const { container } = render(<><Reader /><Page /></>)
    await screen.findByText('Chat B')
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B']))
    const before = lists

    // The pointer comes to a row; then B's turn starts elsewhere.
    fireEvent.pointerOver(rowOf(container, 'Chat A'))
    const sent = new Date().toISOString()
    rows[1] = { ...rows[1], lastTurnAt: sent }
    await notices({ 'c-b': { working: true } })
    // The list is read again as the turn starts; the row's mark comes in
    // the time's place, and nothing moves.
    await waitFor(() => expect(lists).toBeGreaterThan(before))
    await waitFor(() => expect(rowOf(container, 'Chat B').querySelector('[data-testid="chat-row-end"]')!.getAttribute('data-state')).toBe('working'))
    expect(rowOf(container, 'Chat B').querySelector('time')).toBeNull()
    expect(shown(container)).toEqual(['Today: Chat A, Chat B'])

    // Over the top of the list is not over its rows: what was held is applied.
    fireEvent.pointerOut(rowOf(container, 'Chat A'), { relatedTarget: screen.getByLabelText('top') })
    fireEvent.pointerOver(screen.getByLabelText('top'), { relatedTarget: rowOf(container, 'Chat A') })
    await waitFor(() => expect(shown(container)).toEqual(['Active: Chat B', 'Today: Chat A']))

    // A row has focus as the turn ends: B stays where it is until the focus leaves.
    rowOf(container, 'Chat A').querySelector('a')!.focus()
    const replied = new Date().toISOString()
    rows[1] = { ...rows[1], lastTurnAt: replied }
    const n = lists
    await notices({})
    await waitFor(() => expect(lists).toBeGreaterThan(n))
    await waitFor(() => expect(timeOf(container, 'Chat B')).toBe(Date.parse(replied)))
    expect(shown(container)).toEqual(['Active: Chat B', 'Today: Chat A'])
    act(() => { (document.activeElement as HTMLElement).blur() })
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat B, Chat A']))
  })

  it('holds its order while a row’s menu is open, and drops a deleted chat at once', async () => {
    rows = [
      { id: 'c-a', title: 'Chat A', createdAt: ago(30 * min), lastTurnAt: ago(min), isOwner: true },
      { id: 'c-b', title: 'Chat B', createdAt: ago(20 * min), lastTurnAt: ago(2 * min), isOwner: true },
      { id: 'c-c', title: 'Chat C', createdAt: ago(10 * min), lastTurnAt: ago(3 * min), isOwner: true },
    ]
    const { container } = render(<><Reader /><Page /></>)
    await screen.findByText('Chat C')
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B, Chat C']))
    fireEvent.contextMenu(screen.getByText('Chat A'))
    await screen.findAllByRole('menuitem')
    fireEvent.pointerOut(rowOf(container, 'Chat A'), { relatedTarget: document.body })
    rows = [rows[0], { ...rows[2], lastTurnAt: new Date().toISOString() }]
    await notices({ 'c-c': { working: true } })
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat C']))
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
    await waitFor(() => expect(screen.queryAllByRole('menuitem')).toHaveLength(0))
    act(() => { (document.activeElement as HTMLElement | null)?.blur() })
    await waitFor(() => expect(shown(container)).toEqual(['Active: Chat C', 'Today: Chat A']))
  })

  it('reads itself again when a chat’s turn is kept, before the chat is marked working', async () => {
    rows = [
      { id: 'c-a', title: 'Chat A', createdAt: ago(30 * min), lastTurnAt: ago(2 * min), isOwner: true },
      { id: 'c-b', title: 'Chat B', createdAt: ago(20 * min), lastTurnAt: ago(min), isOwner: true },
    ]
    const { container } = render(<><Reader /><Page /></>)
    await screen.findByText('Chat A')
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat B, Chat A']))
    const sent = new Date().toISOString()
    rows[0] = { ...rows[0], lastTurnAt: sent }
    act(() => chatTurned('c-a'))
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B']))
    expect(timeOf(container, 'Chat A')).toBe(Date.parse(sent))
  })

  it('holds for a row the keyboard reached, not for one a click left the focus on', async () => {
    // jsdom shows every focus; a browser shows the keyboard's only.
    let keyboard = false
    const matches = Element.prototype.matches
    vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, q: string) {
      return q === ':focus-visible' ? keyboard && this === document.activeElement : matches.call(this, q)
    })
    rows = [
      { id: 'c-a', title: 'Chat A', createdAt: ago(30 * min), lastTurnAt: ago(min), isOwner: true },
      { id: 'c-b', title: 'Chat B', createdAt: ago(20 * min), lastTurnAt: ago(2 * min), isOwner: true },
    ]
    const { container } = render(<><Reader /><Page /></>)
    await screen.findByText('Chat B')
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B']))

    // A clicked, the pointer gone to the chat: B's turn moves it.
    const a = rowOf(container, 'Chat A')
    fireEvent.pointerOver(a)
    fireEvent.pointerDown(a)
    act(() => { a.querySelector('a')!.focus() })
    fireEvent.pointerOut(a, { relatedTarget: document.body })
    await notices({ 'c-b': { working: true } })
    await waitFor(() => expect(shown(container)).toEqual(['Active: Chat B', 'Today: Chat A']))
    expect(document.activeElement).toBe(rowOf(container, 'Chat A').querySelector('a'))

    // A reached by Tab: B's turn ends and nothing moves until the focus leaves.
    keyboard = true
    act(() => { (document.activeElement as HTMLElement).blur(); rowOf(container, 'Chat A').querySelector('a')!.focus() })
    rows[1] = { ...rows[1], lastTurnAt: new Date().toISOString() }
    await notices({})
    await waitFor(() => expect(lists).toBeGreaterThan(2))
    await new Promise(r => setTimeout(r, 50))
    expect(shown(container)).toEqual(['Active: Chat B', 'Today: Chat A'])
    act(() => { (document.activeElement as HTMLElement).blur() })
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat B, Chat A']))
    vi.restoreAllMocks()
  })
})
