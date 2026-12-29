import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { type ComponentPropsWithRef, useState } from 'react'
import { ChatProvider, type ChatAdapter, type ChatLinkProps } from '@parallelworks/ui/ai'
import { UIProvider } from '@parallelworks/ui'
import { shortAge, StudioChatLayout } from '../src/components/ChatList'
import { chatsSlot, setOneColumn, sharedChats } from '../src/oneColumn'
import { refreshNotices, setFrontChat, useNoticesRead } from '../src/notices'

// The chats in the one-column layout's column: the chat page's own list,
// put there, and not a second one.

const ago = (min: number) => new Date(Date.now() - min * 60_000).toISOString()
const rows = [['a', 'Chat A', 5], ['b', 'Chat B', 10]].map(([id, title, min]) => ({ id, title, createdAt: ago(+min), updatedAt: ago(+min), lastTurnAt: ago(+min), isOwner: true }))
let lists = 0
let chats: Record<string, unknown>
const picked = vi.fn()

beforeEach(() => {
  lists = 0; chats = {}; picked.mockReset(); setFrontChat(null); setOneColumn(true)
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string) => new Response(JSON.stringify(String(input).startsWith('/api/notices')
    ? { items: [], chats, listed: true, machines: [], sessions: [] } : {}), { status: 200 })))
})
afterEach(() => { cleanup(); setOneColumn(false); vi.unstubAllGlobals() })

// As the chat page's own, which passes on what a tooltip gives its anchor.
const Link = ({ target: _, onClick, ...rest }: ChatLinkProps & ComponentPropsWithRef<'a'>) => <a href="#" {...rest} onClick={e => { e.preventDefault(); onClick?.(e) }} />

function Page({ onScreen }: { onScreen: boolean }) {
  useNoticesRead(true)
  const adapter = useState(() => ({
    conversations: { list: async () => { lists++; return rows.map(r => ({ ...r })) }, get: async () => null, create: async () => rows[0], rename: async () => {}, delete: async () => {} },
    models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
  }) as unknown as ChatAdapter)[0]
  return (
    <UIProvider>
      <div data-testid="column" ref={chatsSlot.ref} />
      <div data-testid="page">
        <ChatProvider adapter={adapter} currentUser={{ id: 'u', username: 'alex' } as never} activeConversationId="a"
          navigation={{ toConversation: picked, toNewChat: () => {} } as never} config={{ LinkComponent: Link, extraLinks: { manageProviders: '#view=settings:access' } }}>
          <StudioChatLayout sidebarMode="inline" sidebarTop={() => <i>old top</i>} column={{ onScreen, onAttachments: () => {}, menu: [{ label: 'Select chats', onClick: () => {} }] }}><p>thread</p></StudioChatLayout>
        </ChatProvider>
      </div>
    </UIProvider>
  )
}
const column = () => within(screen.getByTestId('column'))
const order = () => [...screen.getByTestId('column').querySelectorAll('[data-sidebar-row]')].map(r => r.textContent!.match(/Chat [AB]/)![0])

it('is in the column alone, read once, with its options in one menu', async () => {
  render(<Page onScreen />)
  await column().findByText('Chat A')
  expect(within(screen.getByTestId('page')).queryByText('Chat A')).toBeNull()
  expect(screen.queryByText('old top')).toBeNull()
  expect(lists).toBe(1)
  expect(sharedChats()?.chats.map(c => c.title)).toEqual(['Chat A', 'Chat B'])
  fireEvent.click(column().getByRole('button', { name: 'Options for the chats' }))
  expect((await screen.findAllByRole('menuitem')).map(i => i.textContent)).toEqual(['Select chats', 'Manage providers'])
})

it('marks the open chat only while the chat page is on screen', async () => {
  const { rerender } = render(<Page onScreen />)
  await column().findByText('Chat A')
  // As its row looks beside one that is not open.
  const look = (n: number) => screen.getByTestId('column').querySelectorAll('[data-sidebar-row]')[n].className
  expect(look(0)).not.toBe(look(1))
  rerender(<Page onScreen={false} />)
  await waitFor(() => expect(look(0)).toBe(look(1)))
})

it('holds its order under the pointer there too', async () => {
  render(<Page onScreen />)
  const b = await column().findByText('Chat B')
  await act(async () => { fireEvent.pointerOver(b); await new Promise(r => setTimeout(r, 5)) })
  chats = { b: { working: true } }
  await act(async () => { refreshNotices({ after: 0 }); await new Promise(r => setTimeout(r, 30)) })
  expect(order()).toEqual(['Chat A', 'Chat B'])
  await act(async () => { fireEvent.pointerOut(b); await new Promise(r => setTimeout(r, 30)) })
  await waitFor(() => expect(order()).toEqual(['Chat B', 'Chat A']))
})

// An older chat's date with its year left its title some ten letters.
it('gives a chat its age in at most four letters, with the whole day read out and beside the row on focus', async () => {
  const day = 86_400_000
  const now = Date.parse('2026-06-30T12:00:00Z')
  const at = (days: number) => new Date(now - days * day).toISOString()
  expect([6, 7, 29, 30, 364, 365, 800].map(d => shortAge(at(d), now))).toEqual([null, '1w', '4w', '1mo', '12mo', '1y', '2y'])
  rows[1].lastTurnAt = new Date(Date.now() - 400 * day).toISOString()
  try {
    render(<Page onScreen />)
    const row = (await column().findByText('Chat B')).closest('[data-sidebar-row]') as HTMLElement
    const end = within(row).getByTestId('chat-row-end')
    const whole = new Date(rows[1].lastTurnAt).toLocaleDateString([], { day: 'numeric', month: 'long', year: 'numeric' })
    expect(end.querySelector('[aria-hidden]')?.textContent).toBe('1y')
    expect(end.querySelector('.sr-only')?.textContent).toBe(whole)
    act(() => within(row).getByRole('link').focus())
    await waitFor(() => expect(document.body.textContent).toContain(`Chat B${whole}`))
  } finally { rows[1].lastTurnAt = ago(10) }
})
