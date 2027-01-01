import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ActionMenu, NumberInput, SegmentedControl, SettingRow, Tooltip, type MenuEntry } from '@parallelworks/ui'
import {
  AddIcon, ChevronDownIcon, CloseIcon, ClusterIcon, ExpandIcon, KeyboardIcon, MinimizeIcon, MoreIcon, NodeIcon,
  FolderIcon, RenameIcon, ResetIcon, SettingsIcon, ShrinkIcon, SplitIcon, TerminalIcon, UnsplitIcon,
} from '@parallelworks/ui/icons'
import { api, type PwSystem, type PwSystems, type UserLibrary } from '../api'
import { systemImage } from '../code/machineIcon'
import { takeTouches } from '../edgeTouch'
import { useShared } from '../statusShare'
import { useTouchDevice } from '../textSize'
import { useEffectiveTheme } from '../theme'
import { Terminal, type TermHandle } from './Terminal'
import { TouchKeys, touchKeysShown } from './TouchKeys'
import { termLook, type TermThemeChoice } from './palettes'
import { checkTerminal, END_SHELLS_EVENT, OPEN_PIKO_EVENT, openTerminal, setRunningShells, STUDIO_RESTARTED, STUDIO_STOPPED, type OpenPikoDetail, type TerminalLink, type TerminalState } from './socket'
import { libraryPicks, LOCAL_PICK, PIKO_LIST_PICK, pikoPick, terminalLibraries, terminalTargets, TUNNEL_MESSAGE, tunnelFailure, WORKSPACE_PICK, type TerminalLibrary, type TerminalPick } from './targets'

/**
 * The terminal panel: a shell pulled up from the bottom of whatever page is
 * open, as in VS Code and ACTIVATE. It stays mounted while the person moves
 * between pages, so the shells inside it keep running; a tab holds one or
 * more panes, and splitting a tab puts a second shell beside the first.
 *
 * The toolbar follows ACTIVATE's terminal: `+` opens a shell on this
 * computer, the chevron beside it starts an SSH session, then split, the
 * terminal actions, maximize and the panel toggle. With one tab the tab sits
 * in the header; more tabs, or a split, move to the list down the panel's
 * right side, where each pane has its own row. The panel is opened from the
 * sidebar's terminal icon or Ctrl+`. The panel is the only owner of its
 * state; the sidebar asks it to toggle with an `ade:toggle-terminal` event
 * and reads `ade:terminal-open` to light the icon.
 *
 * Hide only hides it: each view stays, with its output, scrollback and
 * size, and goes on taking the shell's output, drawing nothing until it is
 * shown. Gone from the page (the terminal switched off), it ends its shells.
 *
 * The Terminal page (#view=terminal) is this same panel given the page's
 * place (`page`): the same tabs, panes, shells and focus, never a second
 * panel and never made anew. Open as a page and Show as a drawer ask the
 * app to change place (`onPlace`); the drawer's own open or closed state is
 * kept apart, so leaving the page leaves the drawer as it was.
 */

const HEIGHT_KEY = 'ade-terminal-height'
/** A piko tab whose piko ended, as a shell's end is said: the chat itself
 *  goes on. */
export const PIKO_ENDED = 'piko has ended here. The chat goes on in the Studio.'
const SETTINGS_KEY = 'ade-terminal-settings'
const DEFAULT_HEIGHT = 320
const MIN_HEIGHT = 120
const MIN_FONT = 8
const MAX_FONT = 48
const DEFAULT_FONT = 14

/** The settings as they are stored, written whole on every change. v is 2
 *  from the release that added Match Studio; a record without it was
 *  written when Dark was the default (see readSettings). */
interface TermSettings {
  theme: TermThemeChoice
  fontSize: number
  v?: number
}
const SETTINGS_VERSION = 2

interface Pane {
  id: number
  pick: TerminalPick
  link: TerminalLink
  state: TerminalState
  reason: string | null
  /** The shell ended; the pane still shows its last output. */
  exited: boolean
  /** The shell's own title, once it has set one. */
  title?: string
}

interface Tab {
  id: number
  panes: Pane[]
  activePane: number
  /** The name the person gave the tab; the first shell's title otherwise. */
  name?: string
}

export function TerminalPanel({ page = false, onPlace, lead, tail }: {
  /** Shown as the Terminal page, in the page's place, not as the drawer. */
  page?: boolean
  /** Asks the app for the page (true) or the drawer (false). */
  onPlace?: (page: boolean) => void
  /** The app's own buttons at the two ends of the bar, where the bar is the
   *  page's header. */
  lead?: ReactNode
  tail?: ReactNode
} = {}) {
  const [open, setOpen] = useState(false)
  const [tabs, setTabs] = useState<Tab[]>([])
  // The tabs as they are now, for the code that runs after an await: a tab
  // closed while a target check is in flight must not take the new pane.
  const tabsRef = useRef<Tab[]>(tabs)
  tabsRef.current = tabs
  const [active, setActive] = useState<number | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [confirmClose, setConfirmClose] = useState(false)
  const [libraries, setLibraries] = useState<UserLibrary[] | null>(null)
  const [termLibs, setTermLibs] = useState<TerminalLibrary[]>([])
  // Whether piko opens in the terminal here, as the server says.
  const [pikoHere, setPikoHere] = useState(false)
  const [systems, setSystems] = useState<PwSystem[]>([])
  const [pw, setPw] = useState<PwSystems | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [height, setHeight] = useState(readHeight)
  const [settings, setSettings] = useState<TermSettings>(readSettings)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [renaming, setRenaming] = useState<{ tab: number; value: string } | null>(null)
  // Which pane the actions menu's Clear applies to, and a tick that always
  // moves forward, so the same pane can be cleared again.
  const [clear, setClear] = useState<{ pane: number; tick: number } | null>(null)
  const clearSeq = useRef(0)
  const authOn = useShared().authEnabled
  const signedIn = authOn === true
  const pageTheme = useEffectiveTheme()
  // The whole panel, its menus and its views follow the setting's look.
  const look = termLook(settings.theme, pageTheme)
  const dark = look === 'dark'
  const nextPane = useRef(0)
  const nextTab = useRef(0)
  const autoTried = useRef(false)
  const pikoOpening = useRef(new Set<string>())
  const drag = useRef<{ y: number; h: number } | null>(null)
  // What each pane's shell has said, for the connection failures worth
  // naming; capped, since only the start of the output matters.
  const output = useRef(new Map<number, string>())
  // Whether the panel is on screen (the drawer open, or the page), readable
  // after an await. A close while the target check is in flight must not be
  // undone by its answer.
  const openRef = useRef(false)
  const pageRef = useRef(page)
  pageRef.current = page
  openRef.current = open || page
  const setPanelOpen = useCallback((v: boolean) => {
    openRef.current = v || pageRef.current
    setOpen(v)
  }, [])
  const shown = open || page
  // The active pane's view, for the row of keys on a touch screen.
  const handles = useRef(new Map<number, TermHandle>())
  const touch = useTouchDevice()
  const [keysShown, setKeysShown] = useState(touchKeysShown)

  const pwUsable = pw?.usable === true
  const targets = useMemo(() => terminalTargets(libraries, systems, signedIn, pwUsable), [libraries, systems, signedIn, pwUsable])
  // What `+` opens: this computer, or signed in, the viewer's workspace.
  // Signed out, the workspace is one of the menu's picks.
  const isHome = (p: TerminalPick) => p.target.kind === 'local' || (signedIn && p.key === WORKSPACE_PICK.key)
  const localPick = targets.find(isHome) ?? null
  const remotePicks = targets.filter(p => !isHome(p))
  const libPicks = useMemo(() => libraryPicks(termLibs), [termLibs])

  const watch = useCallback((link: TerminalLink, paneId: number) => {
    // A pane that has reconnected has a new link; the old one's late close
    // must not overwrite the new one's state.
    const patch = (p: Pane, next: Partial<Pane>) => (p.id === paneId && p.link === link ? { ...p, ...next } : p)
    link.onState((state, reason) => setTabs(ts => ts.map(t => ({ ...t, panes: t.panes.map(p => patch(p, { state, reason })) }))))
    link.onExit(() => setTabs(ts => ts.map(t => ({ ...t, panes: t.panes.map(p => patch(p, { exited: true })) }))))
    link.onData(chunk => {
      const text = typeof chunk === 'string' ? chunk : new TextDecoder().decode(chunk)
      const seen = ((output.current.get(paneId) ?? '') + text).slice(-4096)
      output.current.set(paneId, seen)
      if (!tunnelFailure(seen)) return
      setTabs(ts => ts.map(t => {
        const p = t.panes.find(x => x.id === paneId)
        // A cluster's shell, or piko on a chat there, over pw ssh.
        if (!p || p.link !== link || (p.pick.target.kind !== 'pw' && p.pick.target.kind !== 'piko') || p.reason === TUNNEL_MESSAGE) return t
        return { ...t, panes: t.panes.map(x => (x.id === paneId ? { ...x, reason: TUNNEL_MESSAGE } : x)) }
      }))
    })
  }, [])

  /** Opens a shell in a tab of its own, or beside the panes of `into`; a
   *  tab of its own may be given its name (piko's, the chat's). */
  const openPick = useCallback(async (pick: TerminalPick, into: number | null = null, name?: string) => {
    setError(null)
    const tabAt = into
    let why: string | null = null
    try {
      why = await checkTerminal(pick.target)
    } catch {
      // The check itself failed; the socket's own answer will say what it can.
    }
    // The panel was closed while the check ran: opening the shell now would
    // leave it running with nothing on screen to close it.
    if (!openRef.current) return
    if (why) {
      setError(why)
      return
    }
    const link = openTerminal(pick.target, 80, 24)
    const id = ++nextPane.current
    output.current.delete(id)
    const pane: Pane = { id, pick, link, state: 'connecting', reason: null, exited: false }
    if (tabAt !== null && tabsRef.current.some(t => t.id === tabAt)) {
      setTabs(ts => ts.map(t => (t.id === tabAt ? { ...t, panes: [...t.panes, pane], activePane: id } : t)))
      setActive(tabAt)
      watch(link, id)
      return
    }
    const tabId = ++nextTab.current
    setTabs(ts => [...ts, { id: tabId, panes: [pane], activePane: id, name }])
    setActive(tabId)
    watch(link, id)
  }, [watch])

  const activeTab = tabs.find(t => t.id === active) ?? null

  /** A pane's shell started again in place: Reconnect, and for piko Open
   *  piko again. */
  const reopen = useCallback((p: Pane) => {
    p.link.close()
    output.current.delete(p.id)
    // In place of a shell the Studio's stop ended: the new one says so.
    const link = openTerminal(p.pick.target, 80, 24, { afterStop: p.reason === STUDIO_RESTARTED || p.reason === STUDIO_STOPPED })
    setTabs(ts => ts.map(x => ({ ...x, panes: x.panes.map(y => (y.id === p.id ? { ...y, link, state: 'connecting', reason: null, exited: false } : y)) })))
    watch(link, p.id)
  }, [watch])

  /** A chat's Open in the Studio's terminal (and the + arrow's piko): the
   *  panel comes up, and piko opens in a tab named after the chat, which
   *  takes the keyboard; a tab already open on that chat is shown instead,
   *  piko opened again in it where it had ended. */
  const openPiko = useCallback((detail: OpenPikoDetail) => {
    const pick = detail.session ? pikoPick(detail.session, detail.label) : PIKO_LIST_PICK
    // Coming up for piko, the panel opens no shell of its own first. On the
    // page, its tab shows there; the drawer stays as it was.
    autoTried.current = true
    if (!pageRef.current) setPanelOpen(true)
    for (const t of tabsRef.current) {
      const p = t.panes.find(x => x.pick.key === pick.key)
      if (!p || !detail.session) continue
      setActive(t.id)
      setTabs(ts => ts.map(x => (x.id === t.id ? { ...x, activePane: p.id } : x)))
      if (p.exited) reopen(p)
      return
    }
    // A second press while the first is still being checked opens no
    // second tab.
    if (pikoOpening.current.has(pick.key)) return
    pikoOpening.current.add(pick.key)
    void openPick(pick, null, detail.session ? detail.label : undefined).finally(() => pikoOpening.current.delete(pick.key))
  }, [openPick, reopen, setPanelOpen])

  useEffect(() => {
    const on = (e: Event) => openPiko((e as CustomEvent<OpenPikoDetail>).detail)
    window.addEventListener(OPEN_PIKO_EVENT, on)
    return () => window.removeEventListener(OPEN_PIKO_EVENT, on)
  }, [openPiko])

  /** `+`: a shell on this computer, or signed in, on the viewer's own
   *  ACTIVATE workspace. */
  const newLocal = useCallback(() => {
    if (localPick) void openPick(localPick)
  }, [localPick, openPick])

  /** Splitting opens another shell of the pane's kind beside it. */
  const splitActive = useCallback(() => {
    if (!activeTab) return
    const pane = activeTab.panes.find(p => p.id === activeTab.activePane)
    // Beside piko, a shell, the one + opens: a second piko on the same
    // session helps nobody.
    if (pane) void openPick(pane.pick.target.kind === 'piko' ? (localPick ?? LOCAL_PICK) : pane.pick, activeTab.id)
  }, [activeTab, openPick, localPick])

  /** Unsplit moves the active pane into a tab of its own, leaving the rest. */
  const unsplitActive = useCallback(() => {
    const tab = tabs.find(t => t.id === active)
    if (!tab || tab.panes.length < 2) return
    const pane = tab.panes.find(p => p.id === tab.activePane)
    if (!pane) return
    const rest = tab.panes.filter(p => p.id !== pane.id)
    const moved: Tab = { id: ++nextTab.current, panes: [pane], activePane: pane.id }
    setTabs([...tabs.map(t => (t.id === tab.id ? { ...t, panes: rest, activePane: rest[0]!.id } : t)), moved])
    setActive(moved.id)
  }, [tabs, active])

  const closeTab = useCallback((tabId: number) => {
    const tab = tabs.find(t => t.id === tabId)
    tab?.panes.forEach(p => { p.link.close(); output.current.delete(p.id) })
    const rest = tabs.filter(t => t.id !== tabId)
    setTabs(rest)
    setActive(a => (a === tabId ? rest.at(-1)?.id ?? null : a))
    setRenaming(r => (r?.tab === tabId ? null : r))
  }, [tabs])

  /** One pane of a split closes on its own; the tab closes with its last pane. */
  const closePane = useCallback((tabId: number, paneId: number) => {
    const tab = tabs.find(t => t.id === tabId)
    if (!tab) return
    const at = tab.panes.findIndex(p => p.id === paneId)
    if (at < 0) return
    tab.panes[at]!.link.close()
    output.current.delete(paneId)
    const panes = tab.panes.filter(p => p.id !== paneId)
    if (panes.length === 0) {
      closeTab(tabId)
      return
    }
    const activePane = tab.activePane === paneId ? panes[Math.max(0, at - 1)]!.id : tab.activePane
    setTabs(ts => ts.map(t => (t.id === tabId ? { ...t, panes, activePane } : t)))
  }, [tabs, closeTab])

  const closeAll = useCallback(() => {
    tabs.forEach(t => t.panes.forEach(p => p.link.close()))
    setTabs([])
    setActive(null)
    setConfirmClose(false)
    setError(null)
    setPanelOpen(false)
  }, [tabs, setPanelOpen])

  // Settings asks before it switches the terminal off with shells running,
  // and reads how many there are from here; on yes it asks for them ended.
  const running = tabs.reduce((n, t) => n + t.panes.filter(p => !p.exited).length, 0)
  useEffect(() => { setRunningShells(running) }, [running])
  useEffect(() => {
    window.addEventListener(END_SHELLS_EVENT, closeAll)
    return () => window.removeEventListener(END_SHELLS_EVENT, closeAll)
  }, [closeAll])
  // Gone from the page, the panel leaves no shell running that nothing
  // could reach.
  useEffect(() => () => {
    tabsRef.current.forEach(t => t.panes.forEach(p => p.link.close()))
    setRunningShells(0)
  }, [])

  const requestClose = useCallback(() => {
    if (tabs.some(t => t.panes.some(p => !p.exited))) {
      setConfirmClose(true)
      return
    }
    closeAll()
  }, [tabs, closeAll])

  /** Show as a drawer: back to the page the person came from, the drawer
   *  open with the same tabs. */
  const toDrawer = useCallback(() => {
    setPanelOpen(true)
    onPlace?.(false)
  }, [onPlace, setPanelOpen])
  const toPage = useCallback(() => {
    setConfirmClose(false)
    onPlace?.(true)
  }, [onPlace])

  const toggle = useCallback(() => {
    // On the page, the sidebar's icon and Ctrl+` show it as the drawer.
    if (page) {
      toDrawer()
      return
    }
    if (!open) {
      setPanelOpen(true)
      return
    }
    if (confirmClose) {
      setConfirmClose(false)
      return
    }
    requestClose()
  }, [page, toDrawer, open, confirmClose, requestClose, setPanelOpen])

  const changeSettings = useCallback((next: Partial<TermSettings>) => {
    setSettings(s => {
      const merged = { ...s, ...next, v: SETTINGS_VERSION }
      merged.fontSize = Math.min(MAX_FONT, Math.max(MIN_FONT, Math.round(merged.fontSize)))
      try { localStorage.setItem(SETTINGS_KEY, JSON.stringify(merged)) } catch { /* private mode */ }
      return merged
    })
  }, [])

  const startRename = useCallback(() => {
    if (!activeTab) return
    setRenaming({ tab: activeTab.id, value: activeTab.name ?? tabLabel(activeTab) })
  }, [activeTab])

  const saveRename = useCallback((e: React.FormEvent) => {
    e.preventDefault()
    if (!renaming) return
    const name = renaming.value.trim()
    setTabs(ts => ts.map(t => (t.id === renaming.tab ? { ...t, name: name || undefined } : t)))
    setRenaming(null)
  }, [renaming])

  // The app's sidebar and Ctrl+` both ask for the same toggle. Capture
  // phase, so the shell does not also receive the key.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey && !e.altKey && !e.metaKey && (e.key === '`' || e.code === 'Backquote')) {
        e.preventDefault()
        e.stopPropagation()
        toggle()
      } else if (e.key === 'Escape' && confirmClose) {
        e.preventDefault()
        e.stopPropagation()
        setConfirmClose(false)
      } else if (e.key === 'Escape' && settingsOpen) {
        e.preventDefault()
        e.stopPropagation()
        setSettingsOpen(false)
      }
    }
    const onToggle = () => toggle()
    window.addEventListener('keydown', onKey, true)
    window.addEventListener('ade:toggle-terminal', onToggle)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      window.removeEventListener('ade:toggle-terminal', onToggle)
    }
  }, [toggle, confirmClose, settingsOpen])

  // A press anywhere outside the settings closes them, as a popover does.
  useEffect(() => {
    if (!settingsOpen) return
    const onDown = (e: MouseEvent) => {
      if (!(e.target as HTMLElement).closest('.terminal-settings')) setSettingsOpen(false)
    }
    document.addEventListener('mousedown', onDown, true)
    return () => document.removeEventListener('mousedown', onDown, true)
  }, [settingsOpen])

  // Signed in, + is the viewer's workspace, which the platform scales down
  // when idle: ask for it to start as the page loads, as ACTIVATE does at
  // sign-in, so a shell opens without the wait. The server asks at most
  // every few minutes and only for a viewer with their own key. Signed out,
  // the workspace starts only when its shell is picked.
  useEffect(() => {
    if (!signedIn) return
    void fetch('/api/terminal/workspace/start', { method: 'POST' }).catch(() => {})
  }, [signedIn])

  // The sidebar lights its terminal icon from this: the drawer, open on
  // another page.
  useEffect(() => {
    window.dispatchEvent(new CustomEvent('ade:terminal-open', { detail: { open: open && !page } }))
  }, [open, page])

  // What the panel offers is read whenever it opens and whenever the ssh
  // menu opens: a cluster that came up, or a pw CLI installed, since the last
  // look must show without restarting the app.
  const refreshTargets = useCallback(async () => {
    const [libs, sys, here] = await Promise.allSettled([api.userLibraries(), api.pwSystems(), terminalLibraries()])
    if (libs.status === 'fulfilled') setLibraries(libs.value.libraries ?? [])
    else setLibraries([])
    setTermLibs(here.status === 'fulfilled' ? here.value.libraries : [])
    setPikoHere(here.status === 'fulfilled' && here.value.piko)
    if (sys.status === 'fulfilled') {
      setPw(sys.value)
      setSystems(sys.value.systems ?? [])
    }
    setLoaded(true)
  }, [])

  useEffect(() => {
    if (!shown) return
    // A fresh read: the auto-open below waits for this one, not a stale list.
    setLoaded(false)
    void refreshTargets()
  }, [shown, refreshTargets])

  // Pulling the panel up with no shell in it opens the first one offered,
  // so it is ready to type into; if that is refused, the panel says why.
  useEffect(() => {
    if (!shown) autoTried.current = false
  }, [shown])
  useEffect(() => {
    // Wait for the footer to say whether people sign in: until then a local
    // shell looks offered on a Studio that would refuse it.
    if (!shown || !loaded || authOn === null || tabs.length > 0 || autoTried.current) return
    const first = targets[0]
    if (!first) return
    autoTried.current = true
    void openPick(first)
  }, [shown, loaded, authOn, tabs.length, targets, openPick])

  const onGripDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (page) return
    e.preventDefault()
    drag.current = { y: e.clientY, h: height }
    e.currentTarget.setPointerCapture(e.pointerId)
    e.currentTarget.classList.add('dragging')
    document.body.classList.add('terminal-resizing')
  }
  const onGripMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!drag.current) return
    const max = Math.max(180, Math.round(window.innerHeight * 0.8))
    setHeight(Math.min(max, Math.max(MIN_HEIGHT, drag.current.h + drag.current.y - e.clientY)))
  }
  const onGripUp = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!drag.current) return
    drag.current = null
    e.currentTarget.classList.remove('dragging')
    document.body.classList.remove('terminal-resizing')
    setHeight(h => {
      try { localStorage.setItem(HEIGHT_KEY, String(h)) } catch { /* private mode */ }
      return h
    })
  }
  const onGripTwice = () => {
    const h = Math.min(DEFAULT_HEIGHT, Math.max(180, Math.round(window.innerHeight * 0.8)))
    setHeight(h)
    try { localStorage.setItem(HEIGHT_KEY, String(h)) } catch { /* private mode */ }
  }
  const onGripKey = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return
    e.preventDefault()
    const step = e.key === 'ArrowUp' ? 24 : -24
    setHeight(h => {
      const next = Math.min(Math.max(180, Math.round(window.innerHeight * 0.8)), Math.max(MIN_HEIGHT, h + step))
      try { localStorage.setItem(HEIGHT_KEY, String(next)) } catch { /* private mode */ }
      return next
    })
  }

  // Hidden with shells, the panel stays, out of sight, so their views keep
  // what they show.
  if (!shown && tabs.length === 0) return null

  const activePane = activeTab?.panes.find(p => p.id === activeTab.activePane) ?? null
  const showList = tabs.length > 1 || tabs.some(t => t.panes.length > 1)

  // ACTIVATE's SSH menu: the places a shell starts on another machine, each
  // row with the platform's provider icon where it has one, after the
  // libraries, each of which opens in its own folder. A shell on this
  // computer is the plus, not a row here. piko's list of chats on this
  // computer, as `activate-studio piko` opens it: a Studio of one person's,
  // as a shell here is, and only where the server says piko opens (not on
  // Windows yet).
  const offered: { group: string; picks: TerminalPick[] }[] = [
    { group: 'Open in a library', picks: libPicks },
    { group: 'Start SSH session', picks: remotePicks },
    { group: 'piko', picks: !signedIn && pikoHere ? [PIKO_LIST_PICK] : [] },
  ].filter(g => g.picks.length > 0)
  const iconOf = (p: TerminalPick) => (p.key === PIKO_LIST_PICK.key ? <TerminalIcon /> : pickIcon(p, dark))
  const menuItems: MenuEntry[] = offered.map(g => ({
    group: g.group,
    items: g.picks.map(p => ({ label: p.label, description: p.detail, icon: iconOf(p), onClick: () => void openPick(p) })),
  }))
  const menuOffered = offered.length > 0

  const actions: MenuEntry[] = [
    { label: 'Split terminal', icon: <SplitIcon />, disabled: !activePane, onClick: splitActive },
    ...(activeTab && activeTab.panes.length > 1
      ? [{ label: 'Unsplit terminal', icon: <UnsplitIcon />, onClick: unsplitActive } satisfies MenuEntry]
      : []),
    { label: 'Rename', icon: <RenameIcon />, disabled: !activeTab, onClick: startRename },
    {
      label: 'Clear',
      icon: <ResetIcon />,
      shortcut: navigator.userAgent.includes('Mac') ? '⌘K' : undefined,
      disabled: !activePane,
      onClick: () => { if (activePane) setClear({ pane: activePane.id, tick: ++clearSeq.current }) },
    },
    { label: 'Terminal settings', icon: <SettingsIcon />, onClick: () => setSettingsOpen(true) },
    ...(touch && !keysShown
      ? [{ label: 'Show the row of keys', icon: <KeyboardIcon />, onClick: () => setKeysShown(touchKeysShown(true)) } satisfies MenuEntry]
      : []),
    { divider: true },
    {
      label: 'Close terminal',
      icon: <CloseIcon />,
      destructive: true,
      disabled: !activeTab,
      onClick: () => { if (activeTab) closeTab(activeTab.id) },
    },
  ]

  return (
    <section className={`terminal-panel theme-${look}${page ? ' as-page' : ''}`} hidden={!shown} style={page ? undefined : { height }} aria-label="Terminal">
      {!page && <div
        ref={takeTouches}
        className="terminal-panel-grip"
        role="separator"
        aria-orientation="horizontal"
        aria-label="Resize the terminal"
        aria-valuemin={MIN_HEIGHT}
        aria-valuemax={Math.max(180, Math.round(window.innerHeight * 0.8))}
        aria-valuenow={height}
        tabIndex={0}
        onPointerDown={onGripDown}
        onPointerMove={onGripMove}
        onPointerUp={onGripUp}
        onPointerCancel={onGripUp}
        onDoubleClick={onGripTwice}
        onKeyDown={onGripKey}
      />}
      <div
        className="terminal-panel-head"
        onDoubleClick={e => {
          // Anywhere on the header but its controls and tabs: the drawer
          // opens as the page, the page shows as the drawer.
          const el = e.target as HTMLElement
          if (el.closest('button, [role="tab"], [role="menu"], a, input, [data-no-maximize]')) return
          if (page) toDrawer(); else toPage()
        }}
      >
        {page && lead}
        <div className="terminal-panel-title">
          <TerminalIcon />
          <span>Terminal</span>
        </div>
        {/* One tab stays in the header; more than one, or a split, moves the
            tabs to the list beside the panes, as ACTIVATE does. */}
        {!showList && (
          <div className="terminal-tabs" role="tablist" aria-label="Shells">
            {tabs.map(t => (
              <div
                key={t.id}
                className={`terminal-tab${t.id === active ? ' active' : ''}${t.panes.every(p => p.exited) ? ' ended' : ''}`}
                role="tab"
                aria-selected={t.id === active}
                tabIndex={0}
                title={t.panes[0]?.pick.detail}
                onClick={() => setActive(t.id)}
                onKeyDown={e => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault()
                    setActive(t.id)
                  }
                }}
              >
                <span className="terminal-tab-label">{tabLabel(t)}</span>
                <button
                  type="button"
                  className="terminal-tab-close"
                  aria-label={`Close ${tabLabel(t)}`}
                  onClick={e => { e.stopPropagation(); closeTab(t.id) }}
                >×</button>
              </div>
            ))}
          </div>
        )}
        <div className="terminal-panel-actions">
          <div className="terminal-btn-group">
            <Tooltip content={!localPick ? (pw?.why ?? 'A shell on your workspace needs your ACTIVATE sign-in') : localPick.target.kind === 'local' ? 'New shell on this computer' : 'New shell on your workspace'}>
              <button
                type="button"
                className="terminal-head-btn terminal-new"
                aria-label={signedIn ? 'New shell on your workspace' : 'New shell on this computer'}
                data-testid="add-terminal"
                disabled={!localPick}
                onClick={newLocal}
              >
                <AddIcon />
              </button>
            </Tooltip>
            {/* Nothing to offer, nothing to show: a disabled chevron with no
                reason only asks why. It appears once a cluster, an ssh host or
                a pw CLI is there, and re-reads when the menu opens. */}
            {menuOffered && (
              <ActionMenu
                label="Start SSH session"
                align="end"
                side="top"
                size="sm"
                popupClassName={`terminal-menu-popup theme-${look}`}
                empty="No clusters or ssh hosts"
                onOpenChange={o => { if (o) void refreshTargets() }}
                trigger={
                  <button
                    type="button"
                    className="terminal-head-btn terminal-new-chevron"
                    aria-label="Start SSH session"
                    data-testid="start-ssh"
                  >
                    <ChevronDownIcon />
                  </button>
                }
                items={menuItems}
              />
            )}
          </div>
          <div className="terminal-btn-group">
            <Tooltip content="Split terminal">
              <button
                type="button"
                className="terminal-head-btn"
                aria-label="Split terminal"
                aria-disabled={!activePane}
                data-testid="split-terminal"
                onClick={splitActive}
              >
                <SplitIcon />
              </button>
            </Tooltip>
          </div>
          <ActionMenu
            label="Terminal actions"
            align="end"
            side="top"
            size="sm"
            popupClassName={`terminal-menu-popup theme-${look}`}
            triggerClassName="terminal-head-btn"
            items={actions}
          >
            <MoreIcon />
          </ActionMenu>
          {onPlace && (
            <Tooltip content={page ? 'Show as a drawer, back on the page you came from' : 'Open as a page'}>
              <button
                type="button"
                className="terminal-head-btn"
                aria-label={page ? 'Show as a drawer' : 'Open as a page'}
                data-testid="terminal-place"
                onClick={page ? toDrawer : toPage}
              >
                {page ? <ShrinkIcon /> : <ExpandIcon />}
              </button>
            </Tooltip>
          )}
          {!page && <Tooltip content="Hide terminal (Ctrl+`)">
            <button
              type="button"
              className="terminal-head-btn"
              aria-label="Hide terminal"
              data-testid="hide-terminal"
              onClick={() => { setConfirmClose(false); setSettingsOpen(false); setPanelOpen(false) }}
            >
              <MinimizeIcon />
            </button>
          </Tooltip>}
          {page && tail}
        </div>
      </div>
      {confirmClose && (
        <div className="terminal-confirm" role="alertdialog" aria-label="Close the terminal">
          <span>{running} shell{running === 1 ? '' : 's'} still running. Close the terminal and end {running === 1 ? 'it' : 'them'}?</span>
          <button type="button" className="terminal-confirm-end" onClick={closeAll}>Close and end</button>
          <button type="button" onClick={() => setConfirmClose(false)}>Keep open</button>
        </div>
      )}
      {error && (
        <div className="terminal-confirm" role="alert">
          <span>The terminal did not open. {error}</span>
          <button type="button" onClick={() => setError(null)}>Dismiss</button>
        </div>
      )}
      {renaming && (
        <form className="terminal-confirm" onSubmit={saveRename}>
          <label htmlFor="terminal-rename">Name this terminal</label>
          <input
            id="terminal-rename"
            className="terminal-rename"
            value={renaming.value}
            autoFocus
            onChange={e => setRenaming(r => (r ? { ...r, value: e.target.value } : r))}
            onKeyDown={e => { if (e.key === 'Escape') { e.preventDefault(); setRenaming(null) } }}
          />
          <button type="submit">Rename</button>
          <button type="button" onClick={() => setRenaming(null)}>Cancel</button>
        </form>
      )}
      {settingsOpen && (
        <div className="terminal-settings" role="dialog" aria-label="Terminal settings">
          <div className="terminal-settings-head">
            <span>Terminal settings</span>
            <button type="button" className="terminal-head-btn" aria-label="Close terminal settings" onClick={() => setSettingsOpen(false)}>
              <CloseIcon />
            </button>
          </div>
          <SettingRow label="Terminal theme" helpText="How your terminals look.">
            <SegmentedControl
              label="Terminal theme"
              size="sm"
              options={[{ value: 'studio', label: 'Match Studio' }, { value: 'dark', label: 'Dark' }, { value: 'light', label: 'Light' }]}
              value={settings.theme}
              onValueChange={v => changeSettings({ theme: v })}
            />
          </SettingRow>
          <SettingRow label="Terminal font size" helpText="Font size for terminal text (8–48px).">
            <NumberInput
              aria-label="Terminal font size"
              min={MIN_FONT}
              max={MAX_FONT}
              step={1}
              steppers
              size="sm"
              className="terminal-font-size"
              value={settings.fontSize}
              onValueChange={v => { if (v !== null) changeSettings({ fontSize: v }) }}
            />
          </SettingRow>
        </div>
      )}
      <div className="terminal-panel-body">
        <div className="terminal-panel-main">
          {tabs.map(t => (
            <div key={t.id} className={`terminal-tabpanes${t.id === active ? ' active' : ''}`}>
              {t.panes.map(p => (
                <div
                  key={p.id}
                  className={`terminal-pane${p.id === t.activePane ? ' active' : ''}`}
                  role="tabpanel"
                  onMouseDown={() => setTabs(ts => ts.map(x => (x.id === t.id && x.activePane !== p.id ? { ...x, activePane: p.id } : x)))}
                >
                  <Terminal
                    connection={p.link}
                    title={p.pick.label}
                    connecting={p.state === 'connecting'}
                    closedText={p.reason ?? (p.state === 'failed' ? 'The terminal did not open.' : p.pick.target.kind === 'piko' ? PIKO_ENDED : undefined)}
                    reconnectLabel={p.pick.target.kind === 'piko' ? 'Open piko again' : undefined}
                    clearTick={clear?.pane === p.id ? clear.tick : 0}
                    fontSize={settings.fontSize}
                    termTheme={look}
                    onTitle={title => setTabs(ts => ts.map(x => ({
                      ...x,
                      panes: x.panes.map(y => (y.id === p.id && y.title !== title ? { ...y, title } : y)),
                    })))}
                    onReconnect={() => reopen(p)}
                    autoFocus={t.id === active && p.id === t.activePane}
                    shown={shown}
                    place={page ? 'page' : 'drawer'}
                    onHandle={h => { if (h) handles.current.set(p.id, h); else handles.current.delete(p.id) }}
                  />
                </div>
              ))}
            </div>
          ))}
          {tabs.length === 0 && (
            <div className="terminal-chooser">
              {!loaded && <p className="terminal-note" role="status">Looking for shells…</p>}
              {loaded && targets.length === 0 && (
                <p className="terminal-note">
                  {signedIn
                    ? 'Nothing to open yet. Sign in to ACTIVATE under Settings, Accounts for a shell on your workspace and your clusters.'
                    : 'Nothing to open yet. Add a library on an ssh host or a cluster under Settings, Libraries.'}
                </p>
              )}
              {pw && !pw.usable && pw.why && <p className="terminal-note">{pw.why}</p>}
              {pw?.error && <p className="terminal-note">{pw.error}</p>}
              {/* Where no shell opens by itself, or the one it opened was
                  refused, what can be opened: +'s shell and the list
                  beside it. */}
              {loaded && (!targets[0] || error) && (localPick || menuOffered) && (
                <div className="terminal-chooser-list" role="group" aria-label="Open a shell">
                  {localPick && (
                    <button type="button" className="terminal-chooser-pick" onClick={newLocal}>
                      {iconOf(localPick)}<span>{localPick.label}</span><span className="terminal-chooser-detail">{localPick.detail}</span>
                    </button>
                  )}
                  {offered.map(g => (
                    <div key={g.group} className="terminal-chooser-group">
                      <h3>{g.group}</h3>
                      {g.picks.map(p => (
                        <button key={p.key} type="button" className="terminal-chooser-pick" onClick={() => void openPick(p)}>
                          {iconOf(p)}<span>{p.label}</span><span className="terminal-chooser-detail">{p.detail}</span>
                        </button>
                      ))}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
        {showList && (
          <aside className="terminal-tablist" role="tablist" aria-label="Shells">
            {tabs.map(t => {
              const split = t.panes.length > 1
              const label = tabLabel(t)
              const ended = t.panes.every(p => p.exited)
              return (
                <div key={t.id} className="terminal-tabgroup">
                  <div
                    className={`terminal-list-row terminal-list-tab${t.id === active ? ' active' : ''}${ended ? ' ended' : ''}`}
                    role="tab"
                    aria-selected={t.id === active}
                    tabIndex={0}
                    title={t.panes[0]?.pick.detail}
                    onClick={() => setActive(t.id)}
                    onKeyDown={e => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault()
                        setActive(t.id)
                      }
                    }}
                  >
                    <span className="terminal-list-label">{label}</span>
                    <span className="terminal-list-actions">
                      <button
                        type="button"
                        className="terminal-list-btn"
                        aria-label={`Split ${label}`}
                        onClick={e => { e.stopPropagation(); if (t.panes[0]) void openPick(t.panes[0].pick, t.id) }}
                      >
                        <SplitIcon />
                      </button>
                      <button
                        type="button"
                        className="terminal-list-btn"
                        aria-label={`Close ${label}`}
                        onClick={e => { e.stopPropagation(); closeTab(t.id) }}
                      >
                        <CloseIcon />
                      </button>
                    </span>
                  </div>
                  {split && t.panes.map((p, i) => (
                    <div
                      key={p.id}
                      className={`terminal-list-row terminal-list-pane${t.id === active && t.activePane === p.id ? ' active' : ''}${p.exited ? ' ended' : ''}`}
                      role="tab"
                      aria-selected={t.id === active && t.activePane === p.id}
                      tabIndex={0}
                      title={p.pick.detail}
                      onClick={() => setTabs(ts => ts.map(x => (x.id === t.id ? { ...x, activePane: p.id } : x)))}
                      onKeyDown={e => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault()
                          setTabs(ts => ts.map(x => (x.id === t.id ? { ...x, activePane: p.id } : x)))
                        }
                      }}
                    >
                      <span className="terminal-list-connector" aria-hidden>{i === 0 ? '┌' : i === t.panes.length - 1 ? '└' : '├'}</span>
                      <span className="terminal-list-label">{paneLabel(p)}</span>
                      <span className="terminal-list-actions">
                        <button
                          type="button"
                          className="terminal-list-btn"
                          aria-label={`Split ${paneLabel(p)}`}
                          onClick={e => { e.stopPropagation(); void openPick(p.pick, t.id) }}
                        >
                          <SplitIcon />
                        </button>
                        <button
                          type="button"
                          className="terminal-list-btn"
                          aria-label={`Close ${paneLabel(p)}`}
                          onClick={e => { e.stopPropagation(); closePane(t.id, p.id) }}
                        >
                          <CloseIcon />
                        </button>
                      </span>
                    </div>
                  ))}
                </div>
              )
            })}
          </aside>
        )}
      </div>
      {/* On a touch screen, the keys its keyboard lacks, for the pane in
          front. Put away (a keyboard attached), it stays away. */}
      {touch && keysShown && activePane && (
        <TouchKeys pane={activePane.id} handleOf={id => handles.current.get(id)} onPutAway={() => setKeysShown(false)} />
      )}
    </section>
  )
}

/** The provider's mark for a menu row, as ACTIVATE's SSH list shows it: the
 *  cluster's own image, else its scheduler's, OS's or cloud's mark. */
function pickIcon(p: TerminalPick, dark: boolean) {
  if (p.system) {
    const image = systemImage(p.system)
    if (image) {
      return <img className="terminal-menu-icon" src={dark && image.dark ? image.dark : image.light} alt="" onError={e => { e.currentTarget.style.display = 'none' }} />
    }
    return <ClusterIcon />
  }
  if (p.target.kind === 'library') return <FolderIcon />
  return p.target.kind === 'local' ? <TerminalIcon /> : <NodeIcon />
}

/** A tab's name: the one the person gave it, else its first shell's title,
 *  else where that shell runs. */
function tabLabel(tab: Tab): string {
  if (tab.name) return tab.name
  const first = tab.panes[0]
  return first?.title || first?.pick.label || 'Terminal'
}

function paneLabel(p: Pane): string {
  return p.title || p.pick.label
}

function readHeight(): number {
  try {
    const n = Number(localStorage.getItem(HEIGHT_KEY))
    return Number.isFinite(n) && n >= MIN_HEIGHT ? n : DEFAULT_HEIGHT
  } catch {
    return DEFAULT_HEIGHT
  }
}

/** The stored settings. A stored Light stays Light. A Dark stored before
 *  Match Studio (no v) reads as Match Studio: the settings are written
 *  whole, so changing only the font size stored the Dark default, and Dark
 *  could not be chosen apart from it without first choosing Light. A Dark
 *  chosen since (v 2) stays Dark. */
function readSettings(): TermSettings {
  try {
    const raw = JSON.parse(localStorage.getItem(SETTINGS_KEY) ?? '') as Partial<TermSettings> | null
    const n = Number(raw?.fontSize)
    const chosen = raw?.v === SETTINGS_VERSION
    return {
      theme: raw?.theme === 'light' ? 'light' : chosen && raw?.theme === 'dark' ? 'dark' : 'studio',
      fontSize: Number.isFinite(n) ? Math.min(MAX_FONT, Math.max(MIN_FONT, Math.round(n))) : DEFAULT_FONT,
      v: SETTINGS_VERSION,
    }
  } catch {
    return { theme: 'studio', fontSize: DEFAULT_FONT, v: SETTINGS_VERSION }
  }
}
