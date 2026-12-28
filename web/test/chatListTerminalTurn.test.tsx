import { act, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useState } from 'react'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { StudioChatLayout } from '../src/components/ChatList'
import { type Notices, setFrontChat, useNoticesRead } from '../src/notices'
import { personsMessages, useNoticeState } from '../src/pwcode/session/noticeState'

// A piko chat open on the page, and a message typed to its session in a
// terminal: the page shows the turn from the session's feed, and the
// server moves the chat's last turn as that message passes. The list of
// chats follows, whether or not the page saw the turn running.

const min = 60_000
const ago = (ms: number) => new Date(Date.now() - ms).toISOString()

interface Row { id: string; title: string; createdAt: string; lastTurnAt?: string; isOwner: boolean }
let rows: Row[]
let lists: number

beforeEach(() => {
  lists = 0
  const answer: Partial<Notices> = { items: [], chats: {}, listed: true, machines: [], sessions: [] }
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input instanceof Request ? input.url : input)
    const out = url.startsWith('/api/notices') ? answer : url === '/api/config' ? { appName: 'Studio', platform: true, user: { id: 'u', username: 'alex' } } : {}
    return new Response(JSON.stringify(out), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  setFrontChat(null)
})
afterEach(() => { vi.unstubAllGlobals() })

/** The open chat's session view, as far as the list is told of it. */
function Session({ chat, messages, running }: { chat: string; messages?: { role: string }[]; running: boolean }) {
  useNoticesRead(true)
  useNoticeState(chat, running, 0, personsMessages(messages))
  return null
}

function Page(props: { chat: string; messages?: { role: string }[]; running: boolean }) {
  const adapter = useState(() => ({
    conversations: { list: async () => { lists++; return rows.map(r => ({ ...r })) }, get: async () => null, create: async () => rows[0], rename: async () => {}, delete: async () => {} },
    models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
  }) as unknown as ChatAdapter)[0]
  return (
    <ChatProvider adapter={adapter} currentUser={{ id: 'u', username: 'alex' } as never} activeConversationId={props.chat} navigation={{ toConversation() {}, toNewChat() {} } as never}>
      <Session {...props} />
      <StudioChatLayout sidebarMode="inline" sidebarTop={() => <input aria-label="top" />}><p>thread</p></StudioChatLayout>
    </ChatProvider>
  )
}

function shown(container: HTMLElement) {
  return [...container.querySelectorAll<HTMLElement>('[data-testid="chat-list-group"]')].map(h => {
    const titles = [...h.parentElement!.querySelectorAll('[data-sidebar-row]')].map(r => rows.find(c => r.textContent!.includes(c.title))?.title)
    return `${h.textContent!.replace(/\d+$/, '').trim()}: ${titles.join(', ')}`
  })
}
const settle = () => act(async () => { await new Promise(r => setTimeout(r, 300)) })

/** A transcript with n turns: each a message of the person's and a reply. */
const said = (n: number) => Array.from({ length: n }, () => [{ role: 'user' }, { role: 'assistant' }]).flat()

describe('the chat list and a turn typed in a terminal', () => {
  beforeEach(() => {
    rows = [
      { id: 'c-a', title: 'Chat A', createdAt: ago(30 * min), lastTurnAt: ago(13 * min), isOwner: true },
      { id: 'c-b', title: 'Chat B', createdAt: ago(20 * min), lastTurnAt: ago(5 * min), isOwner: true },
    ]
  })

  it('moves the open chat for a short turn the page never saw running', async () => {
    const { container, rerender } = render(<Page chat="c-a" running={false} />)
    await screen.findByText('Chat A')
    rerender(<Page chat="c-a" messages={said(1)} running={false} />)
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat B, Chat A']))
    await settle()
    const before = lists
    // The message passed the server, which moved the chat; the page draws
    // the turn already ended.
    rows[0] = { ...rows[0], lastTurnAt: new Date().toISOString() }
    rerender(<Page chat="c-a" messages={said(2)} running={false} />)
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B']))
    await settle()
    expect(lists - before).toBe(1)
  })

  it('reads the list for a turn it saw running as before, and for nothing else', async () => {
    const { container, rerender } = render(<Page chat="c-a" running={false} />)
    await screen.findByText('Chat A')
    // The transcript's first read, and another chat's, are no turn.
    rerender(<Page chat="c-a" messages={said(1)} running={false} />)
    await settle()
    rerender(<Page chat="c-b" messages={said(4)} running={false} />)
    await settle()
    rerender(<Page chat="c-a" messages={said(1)} running={false} />)
    await settle()
    const before = lists
    rows[0] = { ...rows[0], lastTurnAt: new Date().toISOString() }
    rerender(<Page chat="c-a" messages={said(2)} running={true} />)
    await settle()
    rerender(<Page chat="c-a" messages={said(2)} running={false} />)
    await waitFor(() => expect(shown(container)).toEqual(['Today: Chat A, Chat B']))
    await settle()
    // Once as it started working and once as it stopped, as before.
    expect(lists - before).toBe(2)
  })
})
