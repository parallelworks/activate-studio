import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { StudioChatLayout } from '../src/components/ChatList'
import { ChatHeader } from '../src/components/ChatHeader'
import type { ChatScopeState } from '../src/components/ChatScope'
import { forgetEngines } from '../src/chatEngine'
import { reloadPanelState, setPanelView } from '../src/panelState'

// The chat page's top row: the title, which renames, what answers, and one
// menu with what used to be buttons over the thread.

const TITLE = 'Which of the runs in the wing study reached the target lift at the lowest drag'
let renamed: [string, string][]
let engine: string
let conversation: Record<string, unknown>

beforeEach(() => {
  localStorage.clear(); forgetEngines(); reloadPanelState(); setPanelView('chat')
  renamed = []; engine = 'pwcode'
  conversation = { pwcode: { session: 's1', machine: 'studio', url: 'https://platform.example/code?session=s1' } }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input instanceof Request ? input.url : input)
    const body = url.startsWith('/api/chat/engine') ? { setting: 'auto', default: engine, current: engine, answered: true, pwcode: true, reason: null }
      : url.endsWith('/save') ? { library: 'kb', label: 'Notes', path: 'chat-sessions/x.md', space: false, shared: false }
      : url.startsWith('/api/chat/conversations/') ? conversation
      : url === '/api/config' ? { platform: true }
      : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})
afterEach(() => { vi.unstubAllGlobals() })

const libraries = [{ id: 'kb', label: 'Notes' }, { id: 'wing', label: 'Wing data' }] as unknown as ChatScopeState['libraries']
const scope = (over: Partial<ChatScopeState> = {}): ChatScopeState => ({ libraries, value: 'all', onChange: () => {}, none: false, vocab: [], labels: new Set(), onLabel: () => {}, onClearLabels: () => {}, ...over })

function show(over: Partial<Parameters<typeof ChatHeader>[0]> = {}, own = true) {
  const adapter = {
    conversations: {
      list: async () => [{ id: 'c1', title: TITLE, createdAt: new Date().toISOString(), isOwner: own }],
      get: async () => ({ id: 'c1', title: TITLE, isOwner: own, messages: [] }), create: async () => ({ id: 'c1' }), delete: async () => {},
      rename: async (id: string, title: string) => { renamed.push([id, title]) },
    },
    models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
  } as unknown as ChatAdapter
  return render(
    <ChatProvider adapter={adapter} currentUser={{ id: 'u', username: 'alex' } as never} activeConversationId="c1" navigation={{ toConversation: () => {}, toNewChat: () => {} } as never}>
      <StudioChatLayout sidebarMode="inline" sidebarTop={() => null}><ChatHeader conversationId="c1" session={{ machine: 'studio', sessionId: 's1' }} username="alex" persona={null} personas={[{ name: 'Reviewer', description: 'Reads closely', shared: false, icon: '' }]} onPersona={() => {}} scope={scope()} {...over} /></StudioChatLayout>
    </ChatProvider>,
  )
}
/** What the header itself has: the list beside it names the chat too. */
const head = () => within(document.querySelector<HTMLElement>('.chat-head')!)
const openMenu = async () => {
  fireEvent.click(await screen.findByRole('button', { name: 'More for this chat' }))
  await screen.findAllByRole('menuitem')
}
const pick = async (name: RegExp) => { await openMenu(); fireEvent.click(screen.getByRole('menuitem', { name })) }

describe("the chat page's header", () => {
  it('has the whole title in its tooltip, and renames the chat from it', async () => {
    show()
    const title = await head().findByRole('button', { name: TITLE })
    expect(title.closest('h1')).not.toBeNull()
    expect(title.title).toContain(TITLE)
    fireEvent.click(title)
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'Wing runs' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Rename' }))
    await waitFor(() => expect(renamed).toEqual([['c1', 'Wing runs']]))
    expect(await head().findByRole('button', { name: 'Wing runs' })).toBeInTheDocument()
  })

  it('keeps the rest in one menu, and names no persona while it is the default', async () => {
    show()
    await screen.findByRole('button', { name: 'piko' })
    expect(screen.queryByTitle(/^Persona/)).toBeNull()
    await openMenu()
    const items = screen.getAllByRole('menuitem').map(i => i.textContent)
    for (const words of ['Persona', 'Scope', 'Save chat', 'Continue in a terminal']) expect(items).toContainEqual(expect.stringContaining(words))
    await waitFor(() => expect(screen.getByRole('menuitem', { name: /Open in piko on the web/ })).toBeInTheDocument())
  })

  it.each([[/Save chat/, 'Save this chat to a library'], [/Persona/, 'Persona for this conversation'], [/Continue in a terminal/, 'Continue in a terminal']])('opens %s at the menu, and gives it the focus back', async (item, name) => {
    show()
    await pick(item)
    const panel = await screen.findByRole('dialog', { name })
    fireEvent.keyDown(panel, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name })).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'More for this chat' })))
  })

  it('names a persona chosen beside the title, which opens the choice', async () => {
    show({ persona: 'Reviewer' })
    fireEvent.click(await screen.findByTitle('Persona: Reviewer'))
    expect(await screen.findByRole('dialog', { name: 'Persona for this conversation' })).toHaveTextContent('Reads closely')
  })

  it('says in a piko chat which libraries it is held to, and nothing while it searches them all', async () => {
    const { unmount } = show()
    await screen.findByRole('button', { name: 'piko' })
    expect(screen.queryByTitle(/^Searches/)).toBeNull()
    unmount()
    show({ scope: scope({ value: ['wing'] }) })
    expect(await screen.findByTitle('Searches Wing data')).toBeInTheDocument()
  })

  it("does not save, rename or go on with another person's chat", async () => {
    show({}, false)
    expect(await head().findByRole('heading', { name: TITLE })).toBeInTheDocument()
    expect(head().queryByRole('button', { name: TITLE })).toBeNull()
    await openMenu()
    const items = screen.getAllByRole('menuitem').map(i => i.textContent).join()
    expect(items).not.toMatch(/Save chat|Continue in a terminal/)
  })
})

describe('the Status panel', () => {
  it('is closed for a person who never chose, and open for one who left it open', async () => {
    const { unmount } = show()
    // The header's button is there while the panel is closed.
    expect(await screen.findByRole('button', { name: 'Show the status panel' })).toBeInTheDocument()
    unmount()
    localStorage.setItem('ade-status-panel', '1'); reloadPanelState()
    show()
    await screen.findByRole('button', { name: 'piko' })
    expect(screen.queryByRole('button', { name: 'Show the status panel' })).toBeNull()
  })
})
