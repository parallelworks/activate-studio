import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactElement, type ReactNode } from 'react'
import { Avatar, CountBadge, IconButton, Popover, StatusDot, useMenuOpenedBy, useOpenMenu, type MenuEntry } from '@parallelworks/ui'
import { ArrowLeftIcon, ChevronDownIcon, ChevronRightIcon, GridIcon, MoreIcon, NewChatIcon, PinIcon, SearchIcon, SettingsIcon, SidebarIcon } from '@parallelworks/ui/icons'
import { chatsSlot, sectionsSlot, setDrawer, setFolded, setKept, setMoreOpen, setSearchOpen, useColumn, useNarrowColumn } from '../oneColumn'
import { sectionAllowed, useAppConfig } from '../config'
import { useNotices } from '../notices'
import { toggleTerminal, useTerminalOpen } from '../terminal/open'
import { StatusFooter, type FootParts } from './StatusFooter'
import { PanelToggle } from './StatusPanel'

/**
 * The one-column layout's column (oneColumn.ts): New chat, Search and the
 * pages used most, More with the rest, the chats, and at the foot the
 * person's name, which opens the Studio's own matters. It is the same on
 * every page. Settings and Help alone take it over, with their sections
 * under a way back.
 *
 * It is one element at every width, so the chats, their scroll and what is
 * open stay as a tablet turns: beside the page, or under 900px over it.
 */

export interface ColumnPage { id: string; label: string; icon: ReactElement; mark: ReactNode }

/** A page's row: the page, and for one of More's its menu. */
function PageRow({ page, active, sub, menu, onOpen }: { page: ColumnPage; active: boolean; sub?: boolean; menu?: MenuEntry[]; onOpen: () => void }) {
  const openMenu = useOpenMenu()
  const openedBy = useMenuOpenedBy()
  const button = useRef<HTMLButtonElement>(null)
  const context = menu ? { onContextMenu: (e: MouseEvent) => { openMenu(e, menu) } } : {}
  return (
    <li className={`column-row${sub ? ' column-sub' : ''}`} {...context}>
      <button type="button" className={`column-item${active ? ' active' : ''}`} title={page.label} aria-current={active ? 'page' : undefined} onClick={onOpen}>
        {page.icon}<span className="column-label">{page.label}</span>{page.mark}
      </button>
      {menu && (
        <IconButton ref={button} size="sm" className="column-row-menu" icon={<MoreIcon />} label={`Options for ${page.label}`}
          aria-haspopup="menu" aria-expanded={!!button.current && openedBy === button.current}
          onClick={() => { if (button.current) openMenu(button.current, menu) }} />
      )}
    </li>
  )
}

export function Column({ view, main, more, brand, onOpen, onNewChat, hasChats, takeover, onBack, searchKey, foot }: {
  view: string
  /** The pages with a row of their own, then the ones More holds. */
  main: ColumnPage[]
  more: ColumnPage[]
  brand: { name: string; icon: string }
  onOpen: (id: string) => void
  /** None on a Studio without the assistant: the pages fill the column. */
  onNewChat?: () => void
  hasChats: boolean
  /** Settings or Help has the column. */
  takeover: string | null
  onBack: () => void
  searchKey: string
  foot: (parts: FootParts) => ReactElement
}) {
  const { more: moreOpen, kept, folded, drawer } = useColumn()
  const narrow = useNarrowColumn()
  const ref = useRef<HTMLElement>(null)
  const open = narrow && drawer
  const away = narrow ? !drawer : folded
  useDrawer(ref, open)
  // A page picked closes the drawer; Settings and Help keep it open on
  // their sections, which are in it.
  useEffect(() => { if (!takeover) setDrawer(false) }, [view, takeover])
  useEffect(() => { if (!narrow) setDrawer(false) }, [narrow])

  const pick = (id: string) => { onOpen(id); setDrawer(false) }
  const keptPages = kept.flatMap(id => more.find(p => p.id === id) ?? [])
  const rest = more.filter(p => !kept.includes(p.id))
  // One page would only be hidden by More, and with no chats under it there
  // is room for them all.
  const grouped = hasChats && rest.length > 1
  const showRest = !grouped || moreOpen
  const row = (p: ColumnPage, menu?: MenuEntry[], sub = false) =>
    <PageRow key={p.id} page={p} active={view === p.id} sub={sub} menu={menu} onOpen={() => pick(p.id)} />
  return (
    <>
      {open && <div className="column-backdrop" data-testid="column-backdrop" onClick={() => setDrawer(false)} />}
      <nav ref={ref} id="studio-column" className={`column${open ? ' open' : ''}${away ? ' away' : ''}`} aria-label="Studio" tabIndex={-1} inert={away}>
        <div className="column-head">
          <div className="column-brand" title={brand.name || undefined}>
            <img className="brand-icon" src={brand.icon} alt="" />
            <b className="column-name">{brand.name}</b>
          </div>
          <IconButton className="column-fold" icon={<SidebarIcon />} label="Hide the sidebar" aria-controls="studio-column" aria-expanded
            onClick={() => { if (narrow) setDrawer(false); else { setFolded(true); focusLater('.column-button') } }} />
        </div>
        {takeover ? (
          <div className="column-takeover">
            <button type="button" className="column-item column-back" onClick={() => { setDrawer(false); onBack() }}>
              <ArrowLeftIcon /><span className="column-label">Back to Studio</span>
            </button>
            <div className="column-sections" ref={sectionsSlot.ref} />
          </div>
        ) : null}
        {/* Under a takeover the menu and the chats stay as they are, out of sight. */}
        <div className="column-scroll" hidden={!!takeover}>
          <ul className="column-pages column-top">
            {onNewChat && (
              <li className="column-row">
                <button type="button" className="column-item" onClick={() => { setDrawer(false); onNewChat() }}>
                  <NewChatIcon /><span className="column-label">New chat</span>
                </button>
              </li>
            )}
            <li className="column-row">
              <button type="button" className={`column-item${view === 'search' ? ' active' : ''}`} aria-haspopup="dialog" aria-current={view === 'search' ? 'page' : undefined}
                // The terminal keeps the focus until the box has it, so Escape there goes back to it.
                onMouseDown={e => { if (document.activeElement?.closest('.xterm')) e.preventDefault() }} onClick={() => setSearchOpen(true)}>
                <SearchIcon /><span className="column-label">Search</span><kbd className="column-key">{searchKey}</kbd>
              </button>
            </li>
          </ul>
          <ul className="column-pages">
            {main.map(p => row(p))}
            {keptPages.map(p => row(p, hasChats ? [{ label: 'Move back under More', icon: <GridIcon />, onClick: () => setKept(p.id, false) }] : undefined))}
            {grouped && (
              <li className="column-row">
                <button type="button" className={`column-item${!moreOpen && rest.some(p => p.id === view) ? ' active' : ''}`} aria-expanded={moreOpen} aria-controls="column-more" onClick={() => setMoreOpen(!moreOpen)}>
                  <GridIcon /><span className="column-label">More</span>
                  {!moreOpen && rest.some(p => p.mark) && (
                    <span className="column-marks" data-testid="column-more-marks">
                      {rest.filter(p => p.mark).map(p => <span key={p.id} className="column-mark"><span className="sr-only">{p.label}: </span>{p.mark}</span>)}
                    </span>
                  )}
                  {moreOpen ? <ChevronDownIcon className="column-chevron" /> : <ChevronRightIcon className="column-chevron" />}
                </button>
              </li>
            )}
            {showRest && (grouped
              ? <li><ul id="column-more" className="column-pages" aria-label="More pages">
                  {rest.map(p => row(p, [{ label: 'Keep in the sidebar', icon: <PinIcon />, onClick: () => setKept(p.id, true) }], true))}
                </ul></li>
              : rest.map(p => row(p)))}
          </ul>
          {hasChats && <div className="column-chats" ref={chatsSlot.ref} />}
        </div>
        <StatusFooter frame={foot} />
      </nav>
    </>
  )
}

/** Focus for a control that is drawn once this change is on the page. */
function focusLater(selector: string) {
  requestAnimationFrame(() => {
    const all = [...document.querySelectorAll<HTMLElement>(selector)]
    all.find(el => el.offsetParent !== null)?.focus()
  })
}

/** Over the page the column has the focus and the keys: the rest of the
 *  page is inert, Escape closes it, and focus goes back where it was. */
function useDrawer(ref: { current: HTMLElement | null }, open: boolean) {
  const from = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const column = ref.current
    if (!column) return
    if (!open) {
      // Not where a pick has put it since, as a new chat's box.
      const at = document.activeElement
      if (from.current?.isConnected && (!at || at === document.body || column.contains(at))) from.current.focus({ preventScroll: true })
      from.current = null
      return
    }
    from.current = document.activeElement as HTMLElement | null
    const behind = [...(column.parentElement?.children ?? [])].filter(el => el !== column && !el.classList.contains('column-backdrop'))
    for (const el of behind) el.setAttribute('inert', '')
    column.focus({ preventScroll: true })
    const onKey = (e: globalThis.KeyboardEvent) => {
      // One in a menu or a dialog over the column is theirs.
      if (e.key !== 'Escape' || e.defaultPrevented) return
      const at = e.target as Element | null
      if (at && at !== document.body && !column.contains(at)) return
      e.preventDefault()
      setDrawer(false)
    }
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('keydown', onKey)
      for (const el of behind) el.removeAttribute('inert')
    }
  }, [ref, open])
}

/** At the top left of every page: the column, where it is folded away or
 *  opens over the page. It says what needs the person while none of the
 *  column's own marks can. */
export function ColumnButton() {
  const { on, folded, drawer } = useColumn()
  const narrow = useNarrowColumn()
  const waiting = useNotices().items.length
  if (!on || !(narrow || folded)) return null
  const said = waiting ? `, ${waiting} ${waiting === 1 ? 'needs' : 'need'} you` : ''
  return (
    <span className="column-button-wrap">
      <IconButton className="column-button" icon={<SidebarIcon />} label={`Show the sidebar${said}`} aria-controls="studio-column" aria-expanded={narrow && drawer}
        onClick={() => { if (narrow) setDrawer(true); else { setFolded(false); focusLater('.column-fold') } }} />
      {waiting > 0 && <span className="column-button-dot" aria-hidden="true"><StatusDot variant="warning" size={7} /></span>}
    </span>
  )
}

const DRAWER_ICON = <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true"><rect x="1.75" y="2.25" width="12.5" height="11.5" rx="2" /><path d="M2 9.75h12" /></svg>

/** The buttons at the right end of a page's header: the terminal's drawer
 *  and the Status panel. Without the preview, the panel's alone. */
export function HeadButtons({ className }: { className?: string }) {
  const on = useColumn().on
  if (!on) return <PanelToggle className={className} />
  return <span className="head-buttons"><TerminalButton /><PanelToggle /></span>
}

function TerminalButton() {
  const open = useTerminalOpen()
  if (!sectionAllowed('terminal', useAppConfig())) return null
  return <IconButton className="terminal-button" icon={DRAWER_ICON} label={open ? 'Close the terminal' : 'Open the terminal (Ctrl+`)'} pressed={open} onClick={toggleTerminal} />
}

/** The foot: who is here and how the Studio is, and behind it the Studio's
 *  own matters. */
export function ColumnFoot({ parts, view, notices, waiting, children }: {
  parts: FootParts
  view: string
  /** How many things need the person, and whether one waits on them. */
  notices: number
  waiting: boolean
  /** The menu's rows over the index and the version; each closes the menu. */
  children: (close: () => void) => ReactNode
}) {
  const [open, setOpen] = useState(false)
  const change = (next: boolean) => { setOpen(next); if (!next) parts.onClosed() }
  // A row that led somewhere closes it with it.
  const closed = useRef(parts.onClosed)
  closed.current = parts.onClosed
  useEffect(() => { setOpen(false); closed.current() }, [view])
  // With no one signed in the head says whose Studio it is already, and
  // nothing the page has read names the ACTIVATE account.
  const name = parts.user?.name ?? 'Settings'
  const need = notices ? `${notices} ${notices === 1 ? 'needs' : 'need'} you` : ''
  const rows = useRef<HTMLDivElement>(null)
  // Up and Down move through it, from the panel itself too, which has the
  // focus as it opens.
  const arrows = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0
    if (!e.currentTarget.contains(e.target as Node)) return
    const items = [...rows.current?.parentElement?.querySelectorAll<HTMLElement>('button:not([disabled]), a[href]') ?? []]
    const at = items.indexOf(document.activeElement as HTMLElement)
    if (!step || !items.length) return
    e.preventDefault()
    items[at < 0 ? (step > 0 ? 0 : items.length - 1) : (at + step + items.length) % items.length]?.focus()
  }
  return (
    <div className="column-foot">
      <Popover open={open} onOpenChange={change} side="top" align="start" initialFocus="popup" className="column-menu" aria-label="Studio menu" onKeyDown={arrows}
        trigger={
          <button type="button" className="column-person" data-testid="column-person">
            {parts.user ? <Avatar name={parts.user.name} colorKey={parts.user.username} size="md" decorative /> : <span className="column-gear"><SettingsIcon /></span>}
            <span className="column-who">
              <span className="column-who-name">{name}</span>
              {parts.line && <span className="column-line" data-testid="column-line">
                {parts.line.tone !== 'success' && <StatusDot variant={parts.line.tone} size={6} />}
                <span>{parts.line.text}</span>
              </span>}
            </span>
            {notices > 0 && <span title={need}><CountBadge count={notices} max={99} size="sm" variant={waiting ? 'warning' : 'info'} /><span className="sr-only">{need}</span></span>}
            <svg className="column-updown" viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true"><path d="m5 6 3-3 3 3M5 10l3 3 3-3" /></svg>
          </button>
        }>
        <div className="column-menu-rows" ref={rows}>{children(() => change(false))}</div>
        <div className="sidenav-footer column-status">{parts.rows}</div>
      </Popover>
    </div>
  )
}
