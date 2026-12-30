import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode, type SyntheticEvent } from 'react'
import { isArchived, isMachineDown, isStarting, machinesById, type PwCodeMachine, type PwCodeSession, sessionRowState } from '@parallelworks/piko'
import { ActionMenu, type BadgeVariant, IconButton, isPlainClick, RelativeTime, RunStatusIcon, SearchInput, StatusDot, statusTextClass, toast, Tooltip, type MenuEntry, type useContextMenu } from '@parallelworks/ui'
import { CodeIcon, ImageIcon, MoreIcon, NewChatIcon, SearchIcon, SettingsIcon, UsersIcon } from '@parallelworks/ui/icons'
import {
  ConversationLayout, ConversationSidebar, FOCUS_SIDEBAR_SEARCH_EVENT, KeyboardShortcutsProvider, ManageProvidersLink,
  SidebarEmpty, SidebarRailItem, SidebarRow, SidebarRowBody, type SidebarMode, useChat, useChatConfig, useConversationActions,
} from '@parallelworks/ui/ai'
import { chatsSlot, setDrawer, setSearchOpen, shareChats, useOneColumn } from '../oneColumn'
import { prefetchChat } from '../chatRecord'
import { CHAT_TURN_EVENT } from '../chatTurn'
import { chatFilename, chatMarkdown, downloadText } from '../chatDownload'
import { useListEdge } from '../edgeTouch'
import { CHAT_GONE, chatGoneFromList } from '../chatGone'
import { useChatSessionHref } from '../code/chatSession'
import { SessionMark, type Translate } from '../code/parts'
import type { MachineRef } from '../machines'
import { type ChatNotice, useNotices } from '../notices'
import { MachineLabel } from './MachineLabel'
import { STUDIO_MACHINE } from '../pwcode/newChatStart'
import { usePwCodeWords } from '../pwcode/PWCodeSession'

/**
 * The chat page's list of chats: the package's own (ChatSidebar), with each
 * chat's state marked as the Code page's list marks its sessions, and the
 * chats that are working or wait on the person first, under Active, and the
 * rest by their last turn. Folded, it is a rail with the marks of those, of
 * the live ones and of the ones with something new. The states are the
 * notices', which the menu's marks and the Code page's count read too.
 */

type Conversation = ReturnType<typeof useChat>['conversations'][number] & { lastTurnAt?: string }

/**
 * When a chat's last turn was: a message of the person's sent or a reply
 * kept, as the server says (a rename or a note moves updatedAt only); from
 * a server that does not say, when it changed.
 */
export const lastTurn = (c: Conversation): string => c.lastTurnAt ?? c.updatedAt ?? c.createdAt
const lastTurnMs = (c: Conversation) => Date.parse(lastTurn(c)) || 0

type DayKey = 'groupToday' | 'groupYesterday' | 'groupThisWeek' | 'groupThisMonth' | 'groupOlder'
const DAYS: DayKey[] = ['groupToday', 'groupYesterday', 'groupThisWeek', 'groupThisMonth', 'groupOlder']

/**
 * The chats in the package's day groups (under a day Today, two Yesterday,
 * a week This week, 30 days This month, then Older), by their last turn,
 * the latest first in each.
 */
export function byLastTurn(chats: Conversation[], now = Date.now()): { key: DayKey; items: Conversation[] }[] {
  const groups = new Map<DayKey, Conversation[]>(DAYS.map(k => [k, []]))
  for (const c of [...chats].sort((a, b) => lastTurnMs(b) - lastTurnMs(a))) {
    const days = (now - lastTurnMs(c)) / 86_400_000
    groups.get(days < 1 ? 'groupToday' : days < 2 ? 'groupYesterday' : days < 7 ? 'groupThisWeek' : days < 30 ? 'groupThisMonth' : 'groupOlder')!.push(c)
  }
  return DAYS.filter(k => groups.get(k)!.length).map(key => ({ key, items: groups.get(key)! }))
}

interface Group { key: string; label: string; tone?: 'attention'; items: Conversation[] }

/**
 * What the list showed, kept in its order while it is held: each chat as it
 * is now (its title, time and mark change in place), one that is gone left
 * out at once, and one that is new not shown until the hold ends.
 */
export function keptPlaces(shown: Group[], now: Group[]): Group[] {
  const chats = new Map(now.flatMap(g => g.items.map(c => [c.id, c] as const)))
  const heads = new Map(now.map(g => [g.key, g]))
  return shown.map(g => {
    const head = heads.get(g.key)
    return { key: g.key, label: head?.label ?? g.label, ...(head?.tone ? { tone: head.tone } : {}), items: g.items.flatMap(c => chats.get(c.id) ?? []) }
  }).filter(g => g.items.length)
}

/** Over or in the list's top (New chat, search), not its rows. */
const inTop = (t: EventTarget | null) => t instanceof Element && !!t.closest('[data-chat-list-top]')

/** Focus the keyboard put there, which shows: a click on a row leaves the
 *  focus on it, and a list held for that would not move while the person
 *  reads the chat they opened. */
const keyboardFocus = (t: EventTarget | null) => {
  try { return t instanceof Element && t.matches(':focus-visible') } catch { return false }
}

/** What a chat's row says of it. */
export interface ChatRowState {
  /** Listed under Active, and what comes first there. */
  active: boolean
  waiting: boolean
  /** Its session is live, as the Code page's rail has it. */
  live?: boolean
  unread?: 'reply' | 'note'
  /** The words beside its mark, shown where they say more than the mark. */
  text: string
  detail: boolean
  tone: BadgeVariant
  mark: (size: 'row' | 'rail') => ReactNode
}

const stateName = (s: ChatRowState) => s.waiting ? 'waiting' : s.active ? 'working' : s.unread ?? 'idle'

const size = (s: 'row' | 'rail') => (s === 'row' ? 6 : 10)

function dot(variant: BadgeVariant, label: string, pulse = false) {
  return (s: 'row' | 'rail') => (
    <span className={`code-mark code-mark-${s}`} {...(s === 'row' ? { role: 'img', 'aria-label': label, title: label } : {})}>
      <StatusDot variant={variant} size={size(s)} pulse={pulse} />
    </span>
  )
}

/**
 * The state of a chat's row: of a pw code chat, its session's, in the mark
 * and words the Code page gives it; of a chat the Studio answers, whether a
 * reply is being written, or a call waits for the person. Either way a
 * reply they have not seen is said once nothing else is going on.
 */
export function chatRowState(n: ChatNotice | undefined, session: PwCodeSession | undefined, machine: PwCodeMachine | undefined, listed: boolean, t: Translate | null): ChatRowState | null {
  if (!n) return null
  const unread = n.unread
  const said = unread === 'note' ? 'New note' : 'New reply'
  const open = session && !isArchived(session) ? session : undefined
  if (open && t && !isMachineDown(machine)) {
    // What the Studio knows first: a reply being written here, or a request
    // the listing is from before.
    const status = n.waiting ? 'awaiting_approval' : n.working ? 'running' : open.status
    const now = status === open.status ? open : { ...open, status } as PwCodeSession
    const row = sessionRowState(now, machine, t, at => new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }))
    const active = !!n.waiting || status === 'running' || status === 'awaiting_approval'
    const text = n.waiting ? 'Waiting on you' : unread && !active ? said : row.stateText
    return {
      active,
      waiting: !!n.waiting,
      live: row.live,
      unread: active ? undefined : unread,
      text,
      detail: !!n.waiting || (!!unread && !active) || row.showSecondLine,
      tone: n.waiting ? 'warning' : unread && !active ? 'info' : row.tone,
      mark: unread && !active ? dot('info', said) : s => <SessionMark session={now} machine={machine} size={s} label={s === 'row' ? text : undefined} />,
    }
  }
  if (n.waiting) return { active: true, waiting: true, text: 'Waiting on you', detail: true, tone: 'warning', mark: dot('warning', 'Waiting on you', true) }
  if (n.working) {
    return {
      active: true, waiting: false, text: 'Working', detail: false, tone: 'default',
      mark: s => <span className={`code-mark code-mark-${s}`}><RunStatusIcon data-testid="chat-working" status="running" label={s === 'row' ? 'Working' : ''} /></span>,
    }
  }
  if (unread) return { active: false, waiting: false, unread, text: said, detail: true, tone: 'info', mark: dot('info', said) }
  // A pw code chat whose session is over, or not to be reached now.
  if (n.session && (session ? t : listed)) {
    if (session && !isArchived(session) && isStarting(machine)) {
      return { active: false, waiting: false, text: 'Its machine is starting', detail: false, tone: 'info', mark: dot('info', 'Its machine is starting', true) }
    }
    const text = session && isArchived(session) ? 'Session ended' : session ? 'Its machine is not connected' : 'Its session is not listed now'
    return { active: false, waiting: false, text, detail: false, tone: 'default', mark: dot('default', text) }
  }
  return null
}

/** A row's menu with the Studio's own Download, which leaves out what was
 *  not said (chatDownload.ts), in place of the ui's. */
export function withOwnDownload(items: MenuEntry[], download: () => void): MenuEntry[] {
  return items.map(i => ('label' in i && i.label === 'Download' && typeof (i as { onClick?: unknown }).onClick === 'function' ? { ...i, onClick: download } as MenuEntry : i))
}

/** A row's menu for who may only read its chat: no rename, no delete. */
export function readerItems(c: { isOwner?: boolean }, items: MenuEntry[]): MenuEntry[] {
  return c.isOwner === false ? items.filter(i => 'label' in i && i.label === 'Download') : items
}

/** The machine a pw code chat's session is on: the listing's, or the one the
 *  chat knows; undefined for one the Studio answers. */
export function chatMachine(n: ChatNotice | undefined, session: PwCodeSession | undefined): MachineRef | undefined {
  if (!n?.session) return undefined
  const id = session?.machineId || n.machine
  return id || n.machineName ? { id, name: n.machineName, kind: n.local ? 'local' : undefined } : undefined
}

const DAY = 86_400_000

/** The day of a chat's last turn, in full. */
const fullDay = (iso: string) => new Date(iso).toLocaleDateString([], { day: 'numeric', month: 'long', year: 'numeric' })

/** How long ago it was, in the letters a row of the one sidebar has for it:
 *  5m, 3h, 6d as every list has it, then 2w, 5mo and 1y, never a date. */
export function shortAge(iso: string, now = Date.now()): string | null {
  const days = Math.floor((now - Date.parse(iso)) / DAY)
  return !(days >= 7) ? null : days < 30 ? `${Math.floor(days / 7)}w` : days < 365 ? `${Math.floor(days / 30)}mo` : `${Math.floor(days / 365)}y`
}

/** When a chat was last used, for the one sidebar: short, with the day in
 *  full for a screen reader (its row's tip has it on hover and focus). */
function ColumnWhen({ iso }: { iso: string }) {
  return (
    <>
      <span className="chat-row-when" aria-hidden="true">{shortAge(iso) ?? <RelativeTime value={iso} format="compact" exact={false} />}</span>
      <span className="sr-only">{fullDay(iso)}</span>
    </>
  )
}

/** What a row ends with: a chat that works, waits or has something new says
 *  so, with its mark; else when it last changed. A computer other than the
 *  Studio's own comes before it. */
function RowEnd({ conv, state, machine, inColumn }: { inColumn?: boolean; conv: Conversation; state: ChatRowState | null; machine: MachineRef | undefined }) {
  const matters = !!state && (state.active || !!state.unread || state.detail)
  return (
    <span className="chat-row-end" data-testid="chat-row-end" {...(state ? { 'data-state': stateName(state) } : {})} {...(state && !matters ? { title: state.text } : {})}>
      {machine && <MachineLabel machine={machine} className="chat-row-machine" />}
      {matters && <span className="code-row-leading chat-row-mark">{state.mark('row')}</span>}
      {matters && state.detail
        ? <span className={`chat-row-state ${statusTextClass(state.tone)}`}>{state.text}</span>
        // Its mark alone says it works.
        : !(matters && state.active) && (inColumn ? <ColumnWhen iso={lastTurn(conv)} /> : <RelativeTime value={lastTurn(conv)} format="compact" />)}
    </span>
  )
}

function ChatRow({ conv, state, machine, current, inColumn, menuItems, openMenu, onOpen }: {
  conv: Conversation
  state: ChatRowState | null
  /** Where its pw code session is, for one not on the Studio's computer. */
  machine: MachineRef | undefined
  current: boolean
  /** In the one sidebar. */
  inColumn?: boolean
  menuItems: (row: HTMLLIElement) => MenuEntry[]
  openMenu: ReturnType<typeof useContextMenu>['openMenu']
  onOpen: () => void
}) {
  const { LinkComponent, strings } = useChatConfig()
  const title = conv.title || strings.sidebar.untitled
  const link = (
      <LinkComponent target={{ kind: 'conversation', id: conv.id }} className="flex min-w-0 flex-1 py-1 text-left"
        onClick={e => { if (isPlainClick(e)) onOpen() }}>
        <SidebarRowBody
          // Someone else's chat, shared.
          leading={conv.isOwner === false && <span className="code-row-leading"><UsersIcon className="h-3 w-3 theme-muted-text" title={strings.sidebar.sharedWithYou} /></span>}
          title={state?.unread || state?.waiting ? <b className="chat-row-new">{title}</b> : title}
          time={<RowEnd conv={conv} state={state} machine={machine} inColumn={inColumn} />}
          {...(inColumn ? { titleTooltip: false } : {})}
        />
      </LinkComponent>
  )
  return (
    <SidebarRow selected={current} menuItems={menuItems} openMenu={openMenu}>
      {inColumn
        ? <Tooltip side="right" positionAgainst={a => a.closest('[data-sidebar-row]')} content={<>{title}<br />{fullDay(lastTurn(conv))}</>}>{link}</Tooltip>
        : link}
    </SidebarRow>
  )
}

/** Moves between the rail's marks, as the list's rows do. */
function railKeys(e: KeyboardEvent<HTMLUListElement>) {
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
  const marks = [...e.currentTarget.querySelectorAll('button')]
  const at = marks.indexOf((e.target as Element).closest('button')!)
  const to = e.key === 'ArrowDown' ? at + 1 : e.key === 'ArrowUp' ? at - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? marks.length - 1 : null
  if (at < 0 || to === null || !marks[to]) return
  e.preventDefault()
  marks[to].focus()
}

/** A chat the pointer or the focus rests on is read ahead, as a row's is. */
function railAhead(e: SyntheticEvent<HTMLUListElement>) {
  const id = (e.target as Element).closest('button')?.querySelector<HTMLElement>('[data-chat]')?.dataset.chat
  if (id) prefetchChat(id)
}

/**
 * The folded list: a mark for each chat that works, waits, is live or has
 * something new, and for the open one, which stays when it is read.
 */
function ChatRail({ chats, states, current, untitled, onOpen }: {
  chats: Conversation[]
  states: ReadonlyMap<string, ChatRowState>
  current: string | null
  untitled: string
  onOpen: (id: string) => void
}) {
  return (
    <li>
      <ul className="flex flex-col items-center gap-1" onKeyDown={railKeys} onPointerOver={railAhead} onFocus={railAhead}>
        {chats.map(c => {
          const state = states.get(c.id)
          const title = c.title || untitled
          return (
            <SidebarRailItem key={c.id} testId="chat-rail-mark" label={state ? `${title}, ${state.text}` : title} selected={c.id === current} onSelect={() => onOpen(c.id)}>
              <span className="flex" data-chat={c.id} data-state={state ? stateName(state) : 'open'}>
                {state ? state.mark('rail') : <span className="code-mark code-mark-rail"><StatusDot off size={10} /></span>}
              </span>
            </SidebarRailItem>
          )
        })}
      </ul>
    </li>
  )
}

/** What the one-column layout's list has that the chat page's own does not:
 *  whether the chat is the page on screen, and what else its menu offers. */
export interface ChatColumn { onScreen: boolean; menu: MenuEntry[]; onAttachments: () => void }

function ChatSidebar({ top, column }: { top: (state: { collapsed: boolean }) => ReactNode; column?: ChatColumn }) {
  const { LinkComponent, strings, extraLinks } = useChatConfig()
  const inColumn = useOneColumn() && !!column
  const words = strings.sidebar
  const {
    adapter, navigation, activeConversationId, conversations, sidebar, sidebarPresentation, drawerOpen, setSidebar, setDrawerOpen,
    toggleSidebar, isLoading, loadConversations, clearCurrentConversation,
  } = useChat()
  const { menuItems: allItems, openMenu, overlays } = useConversationActions()
  // Another person's chat is read and downloaded, and nothing else.
  const download = (id: string) => adapter.conversations.get(id)
    .then(c => downloadText(chatFilename(c.title), chatMarkdown(c as Parameters<typeof chatMarkdown>[0])))
    .catch((e: unknown) => { if (e instanceof Error && e.message === CHAT_GONE) chatGoneFromList(); else toast.error(strings.chrome.exportError) })
  const menuItems = (c: Conversation, row: HTMLLIElement) => readerItems(c, withOwnDownload(allItems(c, row), () => void download(c.id)))
  const drawer = !inColumn && sidebarPresentation === 'drawer'
  const collapsed = !inColumn && !drawer && sidebar !== 'expanded'
  const closeDrawer = () => { if (inColumn) setDrawer(false); else setDrawerOpen(false) }
  const [search, setSearch] = useState('')
  const searchBox = useRef<HTMLInputElement>(null)
  const reveal = useRef(() => {})
  const boxOpens = useRef(inColumn)
  boxOpens.current = inColumn
  reveal.current = () => {
    if (drawer) setDrawerOpen(true)
    else if (sidebar !== 'expanded') setSidebar('expanded')
  }
  useEffect(() => { void loadConversations() }, [loadConversations])
  useEffect(() => {
    const focusSearch = () => {
      if (boxOpens.current) { setSearchOpen(true); return }
      reveal.current()
      requestAnimationFrame(() => searchBox.current?.focus())
    }
    document.addEventListener(FOCUS_SIDEBAR_SEARCH_EVENT, focusSearch)
    return () => document.removeEventListener(FOCUS_SIDEBAR_SEARCH_EVENT, focusSearch)
  }, [])

  const t = usePwCodeWords()
  const notices = useNotices()
  const sessionHref = useChatSessionHref()
  const toCode = (c: Conversation): MenuEntry[] => {
    const href = sessionHref(c.id)
    return href ? [{ label: 'Open on the Code page', icon: <CodeIcon />, onClick: () => { closeDrawer(); location.hash = href } }] : []
  }
  const { states, places } = useMemo(() => {
    const machines = machinesById(notices.machines)
    const sessions = new Map(notices.sessions.map(s => [s.id, s]))
    const out = new Map<string, ChatRowState>()
    const places = new Map<string, MachineRef>()
    for (const [id, n] of Object.entries(notices.chats)) {
      const session = n.row ?? (n.session ? sessions.get(n.session) : undefined)
      const s = chatRowState(n, session, session && machines.get(session.machineId), notices.listed, t)
      if (s) out.set(id, s)
      const place = chatMachine(n, session)
      // The Studio's own computer goes without saying.
      if (place && !n.local && place.id !== STUDIO_MACHINE) places.set(id, place)
    }
    return { states: out, places }
  }, [notices, t])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return q ? conversations.filter(c => (c.title || words.untitled).toLowerCase().includes(q)) : conversations
  }, [conversations, search, words.untitled])
  // Folded, nothing is searched: what was typed does not hide a mark.
  const listed = collapsed ? conversations : filtered
  const groups = useMemo((): Group[] => {
    const active = listed.filter(c => states.get(c.id)?.active)
      .sort((a, b) => Number(states.get(b.id)!.waiting) - Number(states.get(a.id)!.waiting) || lastTurnMs(b) - lastTurnMs(a))
    return [
      ...(active.length ? [{ key: 'active', label: 'Active', ...(active.some(c => states.get(c.id)!.waiting) ? { tone: 'attention' as const } : {}), items: active }] : []),
      ...byLastTurn(listed.filter(c => !states.get(c.id)?.active)).map(({ key, items }) => ({ key, label: words[key], items })),
    ]
  }, [listed, states, words])

  // Nothing moves under the person: while the pointer is over the rows, a
  // row has the keyboard's focus or its menu is open, the list keeps the
  // order it showed, and takes the new one when they leave. Each is read once its event's
  // partner (out then over, blur then focus) has come.
  const over = useRef(false)
  const focused = useRef(false)
  const menuOpen = useRef(false)
  const [held, setHeld] = useState(false)
  const settle = useRef(0)
  const holdNow = () => {
    clearTimeout(settle.current)
    settle.current = window.setTimeout(() => {
      // A focused element taken away (a menu that closed) says no blur.
      const at = document.activeElement
      if (!at || at === document.body || !keyboardFocus(at)) focused.current = false
      setHeld(over.current || focused.current || menuOpen.current)
    }, 0)
  }
  const openRowMenu: typeof openMenu = (at, items, options) => {
    const opened = openMenu(at, items, { ...options, onClose: () => { options?.onClose?.(); menuOpen.current = false; holdNow() } })
    if (opened) { menuOpen.current = true; holdNow() }
    return opened
  }
  const listEdge = useListEdge(inColumn ? 'column' : drawer ? 'drawer' : sidebar)
  const hold = {
    onPointerOver: (e: SyntheticEvent) => { over.current = !inTop(e.target); holdNow() },
    onPointerOut: () => { over.current = false; holdNow() },
    onFocus: (e: SyntheticEvent) => { focused.current = !inTop(e.target) && keyboardFocus(e.target); holdNow() },
    onBlur: () => { focused.current = false; holdNow() },
  }
  useEffect(() => () => clearTimeout(settle.current), [])
  const before = useRef<{ groups: Group[]; search: string; collapsed: boolean } | null>(null)
  const prev = before.current
  // What the person types or folds is theirs: it shows at once.
  const shown = held && prev && prev.search === search && prev.collapsed === collapsed ? keptPlaces(prev.groups, groups) : groups
  useLayoutEffect(() => { before.current = { groups: shown, search, collapsed } })

  // A chat's turn that is kept, starts or ends moves its last turn: the
  // list is read again then, as it is not otherwise.
  useEffect(() => {
    const read = () => void loadConversations()
    window.addEventListener(CHAT_TURN_EVENT, read)
    return () => window.removeEventListener(CHAT_TURN_EVENT, read)
  }, [loadConversations])
  const activeKey = useMemo(() => [...states].filter(([, s]) => s.active).map(([id]) => id).sort().join(), [states])
  const seenActive = useRef<string | null>(null)
  useEffect(() => {
    if (!notices.loaded) return
    if (seenActive.current !== null && seenActive.current !== activeKey) void loadConversations()
    seenActive.current = activeKey
  }, [activeKey, notices.loaded, loadConversations])

  const onRail = useMemo(() => shown.flatMap(g => g.items).filter(c => {
    const s = states.get(c.id)
    return c.id === activeConversationId || (s && (s.active || s.live || s.unread))
  }), [shown, states, activeConversationId])

  // The Search box has them by title, from what is listed here.
  const toChat = useRef(navigation.toConversation)
  toChat.current = navigation.toConversation
  useEffect(() => {
    if (!inColumn) return
    const latest = [...conversations].sort((a, b) => lastTurnMs(b) - lastTurnMs(a))
    shareChats({ chats: latest.map(c => ({ id: c.id, title: c.title || words.untitled })), open: id => toChat.current(id) })
    return () => shareChats(null)
  }, [inColumn, conversations, words.untitled])

  if (inColumn) {
    const menu: MenuEntry[] = [
      ...column.menu,
      ...(adapter.attachments ? [{ label: words.attachments, icon: <ImageIcon />, onClick: () => { closeDrawer(); column.onAttachments() } }] : []),
      ...(extraLinks.manageProviders ? [{ label: words.manageProviders, icon: <SettingsIcon />, onClick: () => { closeDrawer(); location.hash = extraLinks.manageProviders! } }] : []),
    ]
    return (
      <>
        <chatsSlot.Fill>
          <div className="contents" {...hold}>
            <ConversationSidebar<Conversation>
              label="Chats" fill collapsed={false} onToggle={toggleSidebar} toggleLabels={{ open: words.openSidebar, close: words.closeSidebar }}
              groups={shown}
              groupTestId="chat-list-group"
              getKey={c => c.id}
              renderRow={c => (
                <ChatRow conv={c} state={states.get(c.id) ?? null} machine={places.get(c.id)} inColumn current={column.onScreen && activeConversationId === c.id}
                  menuItems={row => [...toCode(c), ...menuItems(c, row)]} openMenu={openRowMenu} onOpen={closeDrawer} />
              )}
              loading={isLoading}
              placeholder={<SidebarEmpty title={words.noConversations} />}
              cycle={{ current: conversations.find(c => c.id === activeConversationId), onSelect: c => navigation.toConversation(c.id) }}
              top={<div data-chat-list-top className="column-chats-head">
                <h2>Chats</h2>
                <ActionMenu label="Options for the chats" align="end" items={menu}
                  trigger={<IconButton size="sm" icon={<MoreIcon />} label="Options for the chats" />} />
              </div>}
            />
          </div>
        </chatsSlot.Fill>
        {overlays}
      </>
    )
  }

  const link = 'flex items-center h-9 px-2 gap-3 rounded-lg transition-colors hover:chat-tint'
  const label = `text-sm transition-opacity duration-200 ${collapsed ? 'opacity-0 w-0 overflow-hidden' : 'opacity-100'}`
  return (
    <div className="contents" ref={listEdge} {...hold}>
      {(drawer || sidebar !== 'hidden') && (
        <ConversationSidebar<Conversation>
          collapsed={collapsed}
          drawer={drawer ? { open: drawerOpen, onClose: closeDrawer, label: words.drawerLabel } : undefined}
          onToggle={toggleSidebar}
          toggleLabels={{ open: words.openSidebar, close: words.closeSidebar }}
          resize={{ label: words.resizeLabel, hint: words.resizeHint }}
          groups={shown}
          groupTestId="chat-list-group"
          getKey={c => c.id}
          renderRow={c => (
            <ChatRow conv={c} state={states.get(c.id) ?? null} machine={places.get(c.id)} current={activeConversationId === c.id}
              menuItems={row => [...toCode(c), ...menuItems(c, row)]} openMenu={openRowMenu} onOpen={closeDrawer} />
          )}
          loading={isLoading}
          placeholder={<SidebarEmpty title={conversations.length === 0 ? words.noConversations : strings.chrome.noMatches} />}
          cycle={{ current: listed.find(c => c.id === activeConversationId), onSelect: c => navigation.toConversation(c.id) }}
          rail={<ChatRail chats={onRail} states={states} current={activeConversationId} untitled={words.untitled} onOpen={id => navigation.toConversation(id)} />}
          top={<div data-chat-list-top className="contents">
            {top({ collapsed })}
            <div className="flex flex-col gap-0.5 px-2 pt-2 pb-1">
              <LinkComponent target={{ kind: 'newChat' }} className={`${link} font-medium`} title={words.newChat}
                onClick={e => { if (isPlainClick(e)) { closeDrawer(); clearCurrentConversation() } }}>
                <NewChatIcon className="flex-shrink-0 w-4 h-4" />
                <span className={label}>{words.newChat}</span>
              </LinkComponent>
              {!!adapter.attachments && (
                <LinkComponent target={{ kind: 'attachments' }} className={link} title={words.attachments} onClick={closeDrawer}>
                  <ImageIcon className="flex-shrink-0 w-4 h-4" />
                  <span className={label}>{words.attachments}</span>
                </LinkComponent>
              )}
              {collapsed && conversations.length > 0 && (
                <Tooltip content={strings.chrome.searchLabel} side="right">
                  <button type="button" className={link} aria-label={strings.chrome.searchLabel} onClick={() => document.dispatchEvent(new Event(FOCUS_SIDEBAR_SEARCH_EVENT))}>
                    <SearchIcon className="flex-shrink-0 w-4 h-4" />
                  </button>
                </Tooltip>
              )}
            </div>
            {!collapsed && conversations.length > 0 && (
              <div className="px-2 pb-2">
                <SearchInput ref={searchBox} value={search} onValueChange={setSearch} label={strings.chrome.searchLabel} placeholder={strings.chrome.searchPlaceholder} />
              </div>
            )}
          </div>}
          footer={<span data-chat-list-top className="contents"><ManageProvidersLink /></span>}
        />
      )}
      {overlays}
    </div>
  )
}

/** The chat page's layout, with the Studio's list of chats. */
export function StudioChatLayout({ sidebarMode, sidebarTop, column, children }: {
  sidebarMode: SidebarMode
  sidebarTop: (state: { collapsed: boolean }) => ReactNode
  /** With it, the one-column layout has the list in its column. */
  column?: ChatColumn
  children: ReactNode
}) {
  return (
    <KeyboardShortcutsProvider>
      <ConversationLayout sidebar={<ChatSidebar top={sidebarTop} column={column} />} sidebarMode={sidebarMode}
        // The page's own header opens it.
        drawerToggle={false}>{children}</ConversationLayout>
    </KeyboardShortcutsProvider>
  )
}
