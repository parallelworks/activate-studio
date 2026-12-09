import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Callout } from '@parallelworks/ui'
import { api, type PwSystem, type PwSystems, type UserLibrary } from '../api'
import { useShared } from '../statusShare'
import { Terminal } from './Terminal'
import { checkTerminal, openTerminal, type TerminalLink, type TerminalState } from './socket'
import { terminalTargets, type TerminalPick } from './targets'

/**
 * The terminal panel: a shell pulled up from the bottom of whatever page is
 * open, as in VS Code and ACTIVATE. It stays mounted while the person moves
 * between pages, so the shells inside it keep running; a tab holds each
 * shell. Closing the panel ends them, after a word if one is still running.
 *
 * The toggle is the Terminal item in the app's sidebar and Ctrl+`. The panel
 * is the only owner of its state; the sidebar asks it to toggle with an
 * `ade:toggle-terminal` event and reads `ade:terminal-open` to light the item.
 */

const HEIGHT_KEY = 'ade-terminal-height'
const DEFAULT_HEIGHT = 320
const MIN_HEIGHT = 120

interface Tab {
  id: number
  pick: TerminalPick
  link: TerminalLink
  state: TerminalState
  reason: string | null
  /** The shell ended; the tab still shows its last output. */
  exited: boolean
}

export function TerminalPanel() {
  const [open, setOpen] = useState(false)
  const [tabs, setTabs] = useState<Tab[]>([])
  const [active, setActive] = useState<number | null>(null)
  const [chooser, setChooser] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [confirmClose, setConfirmClose] = useState(false)
  const [libraries, setLibraries] = useState<UserLibrary[] | null>(null)
  const [systems, setSystems] = useState<PwSystem[]>([])
  const [pw, setPw] = useState<PwSystems | null>(null)
  const [loaded, setLoaded] = useState(false)
  const [height, setHeight] = useState(readHeight)
  const authOn = useShared().authEnabled
  const signedIn = authOn === true
  const nextId = useRef(0)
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

  const watch = useCallback((link: TerminalLink, id: number) => {
    // A tab that has reconnected has a new link; the old one's late close
    // must not overwrite the new one's state.
    link.onState((state, reason) => setTabs(ts => ts.map(t => (t.id === id && t.link === link ? { ...t, state, reason } : t))))
    link.onExit(() => setTabs(ts => ts.map(t => (t.id === id && t.link === link ? { ...t, exited: true } : t))))
  }, [])

  const openPick = useCallback(async (pick: TerminalPick) => {
    setError(null)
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
      setChooser(true)
      return
    }
    const link = openTerminal(pick.target, 80, 24)
    const id = ++nextId.current
    setTabs(ts => [...ts, { id, pick, link, state: 'connecting', reason: null, exited: false }])
    setActive(id)
    setChooser(false)
    watch(link, id)
  }, [watch])

  const closeTab = useCallback((id: number) => {
    const tab = tabs.find(t => t.id === id)
    tab?.link.close()
    const rest = tabs.filter(t => t.id !== id)
    setTabs(rest)
    setActive(a => (a === id ? rest.at(-1)?.id ?? null : a))
  }, [tabs])

  const closeAll = useCallback(() => {
    tabs.forEach(t => t.link.close())
    setTabs([])
    setActive(null)
    setChooser(false)
    setConfirmClose(false)
    setError(null)
    setPanelOpen(false)
  }, [tabs, setPanelOpen])

  const requestClose = useCallback(() => {
    if (tabs.some(t => !t.exited)) {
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

  // The sidebar lights its Terminal item from this.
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
  // so it is ready to type into; if that is refused, the chooser says why.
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

  const running = tabs.filter(t => !t.exited).length
  const chooserBody = (
    <>
      <p className="terminal-note">
        {signedIn
          ? 'With sign-in on, a shell on this computer would run as the Studio\'s own account, so it is not offered. '
          : 'A shell on this computer runs as the Studio\'s own user. '}
        A library the Studio already reaches opens over ssh or pw ssh; a cluster opens over pw ssh with your own
        ACTIVATE sign-in.
      </p>
      {error && <Callout tone="error" title="The terminal did not open">{error}</Callout>}
      {!loaded && <p className="terminal-note" role="status">Looking for shells…</p>}
      {loaded && targets.length > 0 && (
        <div className="terminal-targets">
          {targets.map(p => (
            <button key={p.key} type="button" className="terminal-target" onClick={() => void openPick(p)}>
              <span className="terminal-target-label">{p.label}</span>
              <span className="terminal-target-detail">{p.detail}</span>
            </button>
          ))}
        </div>
      )}
      {loaded && targets.length === 0 && (
        <p className="terminal-note">
          Nothing to open yet. Add a library on an ssh host or a cluster under Settings, Libraries
          {signedIn ? ', or sign in to ACTIVATE under Settings, Accounts' : ''}.
        </p>
      )}
      {pw && !pw.usable && pw.why && <p className="terminal-note">{pw.why}</p>}
      {pw?.error && <p className="terminal-note">{pw.error}</p>}
    </>
  )

  return (
    <section className="terminal-panel" style={{ height }} aria-label="Terminal">
      <div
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
        onKeyDown={onGripKey}
      />
      <div className="terminal-panel-head">
        <div className="terminal-tabs" role="tablist" aria-label="Shells">
          {tabs.map(t => (
            <div
              key={t.id}
              className={`terminal-tab${t.id === active ? ' active' : ''}${t.exited ? ' ended' : ''}`}
              role="tab"
              aria-selected={t.id === active}
              tabIndex={0}
              title={t.pick.detail}
              onClick={() => setActive(t.id)}
              onKeyDown={e => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault()
                  setActive(t.id)
                }
              }}
            >
              <span className="terminal-tab-label">{t.pick.label}</span>
              <button
                type="button"
                className="terminal-tab-close"
                aria-label={`Close ${t.pick.label}`}
                onClick={e => { e.stopPropagation(); closeTab(t.id) }}
              >×</button>
            </div>
          ))}
          <button
            type="button"
            className="terminal-new"
            title="Open another shell"
            aria-label="Open another shell"
            aria-expanded={chooser}
            onClick={() => setChooser(c => !c)}
          >+</button>
        </div>
        <div className="terminal-panel-actions">
          <button type="button" className="terminal-icon-btn" title="Close the terminal (Ctrl+`)" aria-label="Close the terminal" onClick={requestClose}>
            <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.5"><path d="m4 4 8 8M12 4l-8 8"/></svg>
          </button>
        </div>
      </div>
      {confirmClose && (
        <div className="terminal-confirm" role="alertdialog" aria-label="Close the terminal">
          <span>{running} shell{running === 1 ? '' : 's'} still running. Close the terminal and end {running === 1 ? 'it' : 'them'}?</span>
          <button type="button" className="terminal-confirm-end" onClick={closeAll}>Close and end</button>
          <button type="button" onClick={() => setConfirmClose(false)}>Keep open</button>
        </div>
      )}
      <div className="terminal-panel-body">
        {tabs.map(t => (
          <div key={t.id} className={`terminal-pane${t.id === active ? ' active' : ''}`} role="tabpanel">
            <Terminal
              connection={t.link}
              title={t.pick.label}
              connecting={t.state === 'connecting'}
              closedText={t.reason ?? (t.state === 'failed' ? 'The terminal did not open.' : undefined)}
              onReconnect={() => {
                t.link.close()
                const link = openTerminal(t.pick.target, 80, 24)
                setTabs(ts => ts.map(x => (x.id === t.id ? { ...x, link, state: 'connecting', reason: null, exited: false } : x)))
                watch(link, t.id)
              }}
              autoFocus={t.id === active}
            />
          </div>
        ))}
        {tabs.length === 0 && <div className="terminal-chooser">{chooserBody}</div>}
        {chooser && tabs.length > 0 && (
          <>
            <div className="terminal-menu-backdrop" onClick={() => setChooser(false)} />
            <div className="terminal-menu card" role="dialog" aria-label="Open another shell">
              {chooserBody}
            </div>
          </>
        )}
      </div>
    </section>
  )
}

function readHeight(): number {
  try {
    const n = Number(localStorage.getItem(HEIGHT_KEY))
    return Number.isFinite(n) && n >= MIN_HEIGHT ? n : DEFAULT_HEIGHT
  } catch {
    return DEFAULT_HEIGHT
  }
}
