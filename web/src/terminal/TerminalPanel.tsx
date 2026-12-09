import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ActionMenu, Tooltip, type MenuEntry } from '@parallelworks/ui'
import {
  AddIcon, ChevronDownIcon, CloseIcon, ClusterIcon, ExpandIcon, MoreIcon, NodeIcon,
  ResetIcon, ShrinkIcon, SplitIcon, TerminalIcon, UnsplitIcon,
} from '@parallelworks/ui/icons'
import { api, type PwSystem, type PwSystems, type UserLibrary } from '../api'
import { systemImage } from '../code/machineIcon'
import { useShared } from '../statusShare'
import { useEffectiveTheme } from '../theme'
import { Terminal } from './Terminal'
import { checkTerminal, openTerminal, type TerminalLink, type TerminalState } from './socket'
import { terminalTargets, type TerminalPick } from './targets'

/**
 * The terminal panel: a shell pulled up from the bottom of whatever page is
 * open, as in VS Code and ACTIVATE. It stays mounted while the person moves
 * between pages, so the shells inside it keep running; a tab holds one or
 * more panes, and splitting a tab puts a second shell beside the first.
 *
 * The toolbar follows ACTIVATE's terminal: `+` opens a shell, the chevron
 * beside it picks where to open one, then split, the terminal actions,
 * maximize and close. The panel is opened from the sidebar's terminal icon
 * or Ctrl+`. The panel is the only owner of its state; the sidebar asks it
 * to toggle with an `ade:toggle-terminal` event and reads
 * `ade:terminal-open` to light the icon.
 */

const HEIGHT_KEY = 'ade-terminal-height'
const DEFAULT_HEIGHT = 320
const MIN_HEIGHT = 120

interface Pane {
  id: number
  pick: TerminalPick
  link: TerminalLink
  state: TerminalState
  reason: string | null
  /** The shell ended; the pane still shows its last output. */
  exited: boolean
}

interface Tab {
  id: number
  panes: Pane[]
  activePane: number
}

export function TerminalPanel() {
  const [open, setOpen] = useState(false)
  const [tabs, setTabs] = useState<Tab[]>([])
  // The tabs as they are now, for the code that runs after an await: a tab
  // closed while a target check is in flight must not take the new pane.
  const tabsRef = useRef<Tab[]>(tabs)
  tabsRef.current = tabs
  const [active, setActive] = useState<number | null>(null)
  const [maximized, setMaximized] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirmClose, setConfirmClose] = useState(false)
  const [libraries, setLibraries] = useState<UserLibrary[] | null>(null)
  const [systems, setSystems] = useState<PwSystem[]>([])
  const [pw, setPw] = useState<PwSystems | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [height, setHeight] = useState(readHeight)
  // Which pane the actions menu's Clear applies to, and a tick that always
  // moves forward, so the same pane can be cleared again.
  const [clear, setClear] = useState<{ pane: number; tick: number } | null>(null)
  const clearSeq = useRef(0)
  const authOn = useShared().authEnabled
  const signedIn = authOn === true
  const dark = useEffectiveTheme() === 'dark'
  const nextPane = useRef(0)
  const nextTab = useRef(0)
  const lastPick = useRef<TerminalPick | null>(null)
  const autoTried = useRef(false)
  const drag = useRef<{ y: number; h: number } | null>(null)
  // The panel's open state, readable after an await. A close while the
  // target check is in flight must not be undone by its answer.
  const openRef = useRef(false)
  const setPanelOpen = useCallback((v: boolean) => {
    openRef.current = v
    setOpen(v)
  }, [])

  const targets = useMemo(() => terminalTargets(libraries, systems, signedIn), [libraries, systems, signedIn])

  const watch = useCallback((link: TerminalLink, paneId: number) => {
    // A pane that has reconnected has a new link; the old one's late close
    // must not overwrite the new one's state.
    const patch = (p: Pane, next: Partial<Pane>) => (p.id === paneId && p.link === link ? { ...p, ...next } : p)
    link.onState((state, reason) => setTabs(ts => ts.map(t => ({ ...t, panes: t.panes.map(p => patch(p, { state, reason })) }))))
    link.onExit(() => setTabs(ts => ts.map(t => ({ ...t, panes: t.panes.map(p => patch(p, { exited: true })) }))))
  }, [])

  /** Opens a shell, in the active tab beside the others when `split` says
   *  so, otherwise in a tab of its own. */
  const openPick = useCallback(async (pick: TerminalPick, split = false) => {
    setError(null)
    const tabAt = split ? active : null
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
    lastPick.current = pick
    const pane: Pane = { id, pick, link, state: 'connecting', reason: null, exited: false }
    if (tabAt !== null && tabsRef.current.some(t => t.id === tabAt)) {
      setTabs(ts => ts.map(t => (t.id === tabAt ? { ...t, panes: [...t.panes, pane], activePane: id } : t)))
      setActive(tabAt)
      watch(link, id)
      return
    }
    const tabId = ++nextTab.current
    setTabs(ts => [...ts, { id: tabId, panes: [pane], activePane: id }])
    setActive(tabId)
    watch(link, id)
  }, [active, tabs, watch])

  const activeTab = tabs.find(t => t.id === active) ?? null

  /** `+` and the chevron's This computer row: a shell of the last kind
   *  opened, else the first offered. */
  const newShell = useCallback(() => {
    const again = lastPick.current && targets.find(t => t.key === lastPick.current?.key)
    const pick = again ?? targets[0]
    if (pick) void openPick(pick)
  }, [targets, openPick])

  /** Splitting opens another shell of the active pane's kind beside it. */
  const splitActive = useCallback(() => {
    const pane = activeTab?.panes.find(p => p.id === activeTab.activePane)
    if (pane) void openPick(pane.pick, true)
  }, [activeTab, openPick])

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
    tab?.panes.forEach(p => p.link.close())
    const rest = tabs.filter(t => t.id !== tabId)
    setTabs(rest)
    setActive(a => (a === tabId ? rest.at(-1)?.id ?? null : a))
  }, [tabs])

  const closeAll = useCallback(() => {
    tabs.forEach(t => t.panes.forEach(p => p.link.close()))
    setTabs([])
    setActive(null)
    setConfirmClose(false)
    setError(null)
    setMaximized(false)
    setPanelOpen(false)
  }, [tabs, setPanelOpen])

  const requestClose = useCallback(() => {
    if (tabs.some(t => t.panes.some(p => !p.exited))) {
      setConfirmClose(true)
      return
    }
    closeAll()
  }, [tabs, closeAll])

  const toggle = useCallback(() => {
    if (!open) {
      setPanelOpen(true)
      return
    }
    if (confirmClose) {
      setConfirmClose(false)
      return
    }
    requestClose()
  }, [open, confirmClose, requestClose, setPanelOpen])

  const toggleMaximize = useCallback(() => setMaximized(m => !m), [])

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
      }
    }
    const onToggle = () => toggle()
    window.addEventListener('keydown', onKey, true)
    window.addEventListener('ade:toggle-terminal', onToggle)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      window.removeEventListener('ade:toggle-terminal', onToggle)
    }
  }, [toggle, confirmClose])

  // The sidebar lights its terminal icon from this.
  useEffect(() => {
    window.dispatchEvent(new CustomEvent('ade:terminal-open', { detail: { open } }))
  }, [open])

  // What the panel offers is read the first time it opens, not on every page.
  useEffect(() => {
    if (!open || loaded) return
    let live = true
    Promise.allSettled([api.userLibraries(), api.pwSystems()]).then(([libs, sys]) => {
      if (!live) return
      if (libs.status === 'fulfilled') setLibraries(libs.value.libraries ?? [])
      else setLibraries([])
      if (sys.status === 'fulfilled') {
        setPw(sys.value)
        setSystems(sys.value.systems ?? [])
      }
      setLoaded(true)
    })
    return () => { live = false }
  }, [open, loaded])

  // Pulling the panel up with no shell in it opens the first one offered,
  // so it is ready to type into; if that is refused, the panel says why.
  useEffect(() => {
    if (!open) autoTried.current = false
  }, [open])
  useEffect(() => {
    // Wait for the footer to say whether people sign in: until then a local
    // shell looks offered on a Studio that would refuse it.
    if (!open || !loaded || authOn === null || tabs.length > 0 || autoTried.current) return
    const first = targets[0]
    if (!first) return
    autoTried.current = true
    void openPick(first)
  }, [open, loaded, authOn, tabs.length, targets, openPick])

  const onGripDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (maximized) return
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

  if (!open) return null

  const running = tabs.reduce((n, t) => n + t.panes.filter(p => !p.exited).length, 0)
  const activePane = activeTab?.panes.find(p => p.id === activeTab.activePane) ?? null
  const localPick = targets.find(p => p.target.kind === 'local')
  const remotePicks = targets.filter(p => p.target.kind !== 'local')

  // ACTIVATE's SSH menu: a section per place a shell starts, each row with
  // the platform's provider icon where it has one.
  const menuItems: MenuEntry[] = []
  if (localPick) {
    menuItems.push({
      group: 'This computer',
      items: [{ label: 'New shell', description: localPick.detail, icon: <TerminalIcon />, onClick: () => void openPick(localPick) }],
    })
  }
  if (remotePicks.length > 0) {
    menuItems.push({
      group: 'Start SSH session',
      items: remotePicks.map(p => ({ label: p.label, description: p.detail, icon: pickIcon(p, dark), onClick: () => void openPick(p) })),
    })
  }

  const actions: MenuEntry[] = [
    { label: 'Split terminal', icon: <SplitIcon />, disabled: !activePane, onClick: splitActive },
    ...(activeTab && activeTab.panes.length > 1
      ? [{ label: 'Unsplit terminal', icon: <UnsplitIcon />, onClick: unsplitActive } satisfies MenuEntry]
      : []),
    {
      label: 'Clear',
      icon: <ResetIcon />,
      shortcut: navigator.userAgent.includes('Mac') ? '⌘K' : undefined,
      disabled: !activePane,
      onClick: () => { if (activePane) setClear({ pane: activePane.id, tick: ++clearSeq.current }) },
    },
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
    <section className={`terminal-panel${maximized ? ' maximized' : ''}`} style={maximized ? undefined : { height }} aria-label="Terminal">
      <div
        className="terminal-panel-grip"
        role="separator"
        aria-orientation="horizontal"
        aria-label="Resize the terminal"
        aria-valuemin={MIN_HEIGHT}
        aria-valuemax={Math.max(180, Math.round(window.innerHeight * 0.8))}
        aria-valuenow={height}
        tabIndex={maximized ? -1 : 0}
        onPointerDown={onGripDown}
        onPointerMove={onGripMove}
        onPointerUp={onGripUp}
        onPointerCancel={onGripUp}
        onKeyDown={onGripKey}
      />
      <div
        className="terminal-panel-head"
        onDoubleClick={e => {
          // Anywhere on the header but its controls and tabs: ACTIVATE's
          // header toggles on a double-click the same way.
          const el = e.target as HTMLElement
          if (el.closest('button, [role="tab"], [role="menu"], a, input, [data-no-maximize]')) return
          toggleMaximize()
        }}
      >
        <div className="terminal-panel-title">
          <TerminalIcon />
          <span>Terminal</span>
        </div>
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
              <span className="terminal-tab-label">{t.panes[0]?.pick.label}</span>
              <button
                type="button"
                className="terminal-tab-close"
                aria-label={`Close ${t.panes[0]?.pick.label ?? 'the tab'}`}
                onClick={e => { e.stopPropagation(); closeTab(t.id) }}
              >×</button>
            </div>
          ))}
        </div>
        <div className="terminal-panel-actions">
          <div className="terminal-btn-group">
            <Tooltip content="New terminal">
              <button
                type="button"
                className="terminal-head-btn terminal-new"
                aria-label="New terminal"
                data-testid="add-terminal"
                disabled={!targets.length}
                onClick={newShell}
              >
                <AddIcon />
              </button>
            </Tooltip>
            <ActionMenu
              label="Start SSH session"
              align="end"
              side="top"
              size="sm"
              popupClassName="terminal-menu-popup"
              empty="No connected resources available"
              trigger={
                <button
                  type="button"
                  className="terminal-head-btn terminal-new-chevron"
                  aria-label="Start SSH session"
                  data-testid="start-ssh"
                  disabled={!targets.length}
                >
                  <ChevronDownIcon />
                </button>
              }
              items={menuItems}
            />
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
            popupClassName="terminal-menu-popup"
            triggerClassName="terminal-head-btn"
            items={actions}
          >
            <MoreIcon />
          </ActionMenu>
          <Tooltip content={maximized ? 'Restore' : 'Maximize'}>
            <button
              type="button"
              className="terminal-head-btn"
              aria-label={maximized ? 'Restore' : 'Maximize'}
              data-testid="maximize-terminal"
              onClick={toggleMaximize}
            >
              {maximized ? <ShrinkIcon /> : <ExpandIcon />}
            </button>
          </Tooltip>
          <Tooltip content="Close terminal (Ctrl+`)">
            <button
              type="button"
              className="terminal-head-btn"
              aria-label="Close terminal"
              data-testid="close-terminal"
              onClick={requestClose}
            >
              <CloseIcon />
            </button>
          </Tooltip>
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
      <div className="terminal-panel-body">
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
                  closedText={p.reason ?? (p.state === 'failed' ? 'The terminal did not open.' : undefined)}
                  clearTick={clear?.pane === p.id ? clear.tick : 0}
                  onReconnect={() => {
                    p.link.close()
                    const link = openTerminal(p.pick.target, 80, 24)
                    setTabs(ts => ts.map(x => ({ ...x, panes: x.panes.map(y => (y.id === p.id ? { ...y, link, state: 'connecting', reason: null, exited: false } : y)) })))
                    watch(link, p.id)
                  }}
                  autoFocus={t.id === active && p.id === t.activePane}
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
                Nothing to open yet. Add a library on an ssh host or a cluster under Settings, Libraries
                {signedIn ? ', or sign in to ACTIVATE under Settings, Accounts' : ''}.
              </p>
            )}
            {pw && !pw.usable && pw.why && <p className="terminal-note">{pw.why}</p>}
            {pw?.error && <p className="terminal-note">{pw.error}</p>}
          </div>
        )}
      </div>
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
  return p.target.kind === 'local' ? <TerminalIcon /> : <NodeIcon />
}

function readHeight(): number {
  try {
    const n = Number(localStorage.getItem(HEIGHT_KEY))
    return Number.isFinite(n) && n >= MIN_HEIGHT ? n : DEFAULT_HEIGHT
  } catch {
    return DEFAULT_HEIGHT
  }
}
