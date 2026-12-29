import { type ReactNode, useCallback, useEffect, useRef, useState } from 'react'
import { ActionMenu, IconButton, type MenuEntry, Popover, SearchInput, EmptyState } from '@parallelworks/ui'
import { SidebarToggle, useChat, useChatConfig, useConversationActions } from '@parallelworks/ui/ai'
import { CodeIcon, ExternalLinkIcon, FilterIcon, MoreIcon, SaveIcon, TerminalIcon, UserIcon } from '@parallelworks/ui/icons'
import { answersNow, useEngine } from '../chatEngine'
import { useChatSessionHref } from '../code/chatSession'
import { usePhoneLayout } from '../phoneLayout'
import { PwCodeWords } from '../pwcode/PWCodeSession'
import { SessionTokensBody } from '../pwcode/session/SessionTokens'
import { TerminalCommands } from '../pwcode/session/TerminalHandoff'
import { useShownSessionTokens } from '../pwcode/session/tokenCounts'
import { ChatScopeMenu, type ChatScopeState, scopeNarrowed, scopeOffers, scopeWords } from './ChatScope'
import { PersonaIcon } from './PersonaIcon'
import { PWCodeEngine, useSession } from './PWCodeEngine'
import { SaveChat } from './SaveChat'
import { ColumnButton, HeadButtons } from './Column'

export interface Persona { name: string; description: string; shared: boolean; icon: string }

type Panel = 'persona' | 'scope' | 'save' | 'terminal' | 'tokens'

/**
 * The chat page's top row, over the thread and never on it: the chat's
 * title, which renames it, and what answers it; what differs from a plain
 * chat (a persona, and in a piko chat fewer libraries); then the Status
 * panel's button and a menu of what is wanted now and then.
 *
 * What answers sits here and not on the line under the box, since it
 * decides what that line says (a folder and a mode, or the libraries), and
 * a phone's line has room for those alone.
 */
export function ChatHeader({ conversationId, session, username, persona, personas, onPersona, scope }: {
  conversationId: string | null
  /** The piko session on screen. */
  session: { machine: string; sessionId: string } | null
  username: string
  persona: string | null
  personas: Persona[]
  onPersona: (name: string | null) => void
  scope: ChatScopeState
}) {
  const chat = useOpenChat(conversationId)
  // Another person's, where chats are shared, is read and nothing else.
  const own = chat?.isOwner !== false
  const more = useRef<HTMLButtonElement>(null)
  const [panel, setPanel] = useState<{ of: Panel; at: HTMLElement } | null>(null)
  const open = useCallback((of: Panel, at: HTMLElement | null = more.current) => { if (at) setPanel({ of, at }) }, [])
  const close = () => setPanel(null)
  useEffect(() => setPanel(null), [conversationId])
  const piko = answersNow(useEngine(conversationId)) === 'pwcode'
  const link = useSession(conversationId)
  const codeHref = useChatSessionHref()(conversationId, link)
  const phone = usePhoneLayout()
  const tokens = useShownSessionTokens('chat')
  const icon = personas.find(p => p.name === persona)?.icon

  const items: MenuEntry[] = [
    { label: 'Persona', hint: persona ?? 'Default', icon: <UserIcon />, onClick: () => open('persona') },
    // In a chat the Studio answers, it is on the line under the box.
    ...(piko && scopeOffers(scope) ? [{ label: 'Scope', hint: scopeWords(scope), icon: <FilterIcon />, onClick: () => open('scope') }] : []),
    ...(conversationId && own ? [{ label: 'Save chat', icon: <SaveIcon />, onClick: () => open('save') }] : []),
    ...(session && own ? [{ label: 'Continue in a terminal', icon: <TerminalIcon />, onClick: () => open('terminal') }] : []),
    // The status panel has the counts, and a phone has no panel.
    ...(phone && tokens ? [{ label: 'Tokens', icon: <span className="chat-head-count" aria-hidden>#</span>, onClick: () => open('tokens') }] : []),
    ...(piko && own && codeHref ? [{ label: 'Open on the Code page', icon: <CodeIcon />, onClick: () => { location.hash = codeHref } }] : []),
    ...(piko && own && link.url && !link.endpoint ? [{ label: 'Open in piko on the web', icon: <ExternalLinkIcon />, href: link.url, target: '_blank' as const }] : []),
  ]
  const shown: Record<Panel, { title?: string; label?: string; className: string; focus?: 'popup' | 'none'; body: () => ReactNode }> = {
    persona: {
      title: 'Persona for this conversation', className: 'scope-menu persona-menu', focus: personas.length > 8 ? 'none' : 'popup',
      body: () => <PersonaMenu persona={persona} personas={personas} onPick={p => { onPersona(p); close() }} />,
    },
    scope: { title: 'Scope', className: 'scope-menu chat-scope-menu', focus: 'popup', body: () => <ChatScopeMenu scope={scope} /> },
    save: { title: 'Save this chat to a library', className: 'scope-menu save-chat-menu', focus: 'popup', body: () => conversationId && <SaveChat conversationId={conversationId} /> },
    terminal: {
      title: 'Continue in a terminal', className: 'pwcode-handoff-popover', focus: 'popup',
      body: () => session && <PwCodeWords><TerminalCommands machine={session.machine} sessionId={session.sessionId} username={username} /></PwCodeWords>,
    },
    tokens: { title: 'Tokens', className: 'pwcode-tokens-popover', body: () => tokens && <SessionTokensBody tokens={tokens} /> },
  }
  const at = panel && shown[panel.of]
  return (
    <ChatHeadRow>
      {chat && <ChatTitle chat={chat} own={own} />}
      {own && <PWCodeEngine conversationId={conversationId} />}
      {persona && (
        <button type="button" className="chat-head-chip" title={`Persona: ${persona}`} aria-label={`Persona: ${persona}`} onClick={e => open('persona', e.currentTarget)}>
          <PersonaIcon icon={icon} name={persona} size={16} /><span className="chat-line-text">{persona}</span>
        </button>
      )}
      {piko && scopeNarrowed(scope) && (
        <button type="button" className="chat-head-chip" title={`Searches ${scopeWords(scope)}`} aria-label={`Searches ${scopeWords(scope)}`} onClick={e => open('scope', e.currentTarget)}>
          <FilterIcon aria-hidden className="chat-line-icon" /><span className="chat-line-text">{scopeWords(scope)}</span>
        </button>
      )}
      <span className="chat-head-end">
        <HeadButtons className="chat-panel-toggle" />
        <ActionMenu label="More for this chat" align="end" items={items} tooltip
          trigger={<IconButton ref={more} icon={<MoreIcon />} label="More for this chat" size="md" />} />
      </span>
      {panel && at && (
        <Popover key={panel.of} at={panel.at} open onOpenChange={o => { if (!o) close() }} align="end" sheet
          finalFocus={() => panel.at} className={at.className} initialFocus={at.focus}
          {...(at.title ? { title: at.title } : { 'aria-label': at.label })}>
          {at.body()}
        </Popover>
      )}
    </ChatHeadRow>
  )
}

/** The row alone, for Attachments and Conversations, which head themselves. */
export function ChatHeadRow({ children }: { children?: ReactNode }) {
  const { drawerOpen, toggleSidebar, sidebarPresentation } = useChat()
  const { strings } = useChatConfig()
  return (
    <header className={children ? 'chat-head' : 'chat-head chat-head-bare'}>
      <ColumnButton />
      {sidebarPresentation === 'drawer' && (
        <SidebarToggle collapsed={!drawerOpen} onToggle={toggleSidebar} openLabel={strings.sidebar.openSidebar} closeLabel={strings.sidebar.closeSidebar} />
      )}
      {children ?? <span className="chat-head-end"><HeadButtons className="chat-panel-toggle" /></span>}
    </header>
  )
}

type ConversationSummary = ReturnType<typeof useChat>['conversations'][number]
interface OpenChat { id: string; title?: string | null; isOwner?: boolean }

/** The open chat: as the list has it, which has a new name first, else as
 *  it was read. */
function useOpenChat(id: string | null): OpenChat | undefined {
  const { conversations, currentConversation } = useChat()
  if (!id) return undefined
  return conversations.find(c => c.id === id) ?? (currentConversation?.id === id ? currentConversation : undefined)
}

/** The chat's title, cut where it is long with its whole in the tooltip.
 *  Pressed, it is renamed as from its row in the list. */
function ChatTitle({ chat, own }: { chat: OpenChat; own: boolean }) {
  const { strings } = useChatConfig()
  const { menuItems, overlays } = useConversationActions()
  const title = chat.title || strings.sidebar.untitled
  if (!own) return <h1 className="chat-head-title" title={title}>{title}</h1>
  // The row's own Rename, with its dialog.
  const rename = () => {
    const item = menuItems(chat as unknown as ConversationSummary, null as never).find(i => 'label' in i && i.label === 'Rename')
    if (item && 'onClick' in item) item.onClick?.()
  }
  return (
    <>
      <h1 className="chat-head-title">
        <button type="button" title={`${title}\nPress to rename`} onClick={rename}>{title}</button>
      </h1>
      {overlays}
    </>
  )
}

function PersonaMenu({ persona, personas, onPick }: { persona: string | null; personas: Persona[]; onPick: (name: string | null) => void }) {
  const [filter, setFilter] = useState('')
  const q = filter.trim().toLowerCase()
  return (
    <>
      <button className={`persona-row ${!persona ? 'on' : ''}`} onClick={() => onPick(null)}>
        <span className="persona-name">Default</span>
        <span className="muted">how this workspace normally answers</span>
      </button>
      {personas.length > 8 && <SearchInput size="sm" label={`Filter ${personas.length} personas`} value={filter} onValueChange={setFilter} autoFocus />}
      {personas.length === 0 && <EmptyState variant="bare" title="No personas yet. Add one in the Agents tab and it appears here." />}
      {personas
        .filter(p => !q || p.name.toLowerCase().includes(q) || (p.description ?? '').toLowerCase().includes(q))
        .map(p => (
          <button key={p.name} className={`persona-row ${persona === p.name ? 'on' : ''}`} onClick={() => onPick(p.name)}>
            <span className="persona-name"><PersonaIcon icon={p.icon} name={p.name} size={18} />{p.name}{p.shared && <span className="persona-shared">shared</span>}</span>
            {p.description && <span className="muted">{p.description}</span>}
          </button>
        ))}
    </>
  )
}
