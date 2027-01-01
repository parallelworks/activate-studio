import { useCallback, useEffect, useRef, useState } from 'react'
import { Terminal as XTerm } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { ClipboardAddon } from '@xterm/addon-clipboard'
import { FitAddon } from '@xterm/addon-fit'
import { Unicode11Addon } from '@xterm/addon-unicode11'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { WebglAddon } from '@xterm/addon-webgl'
import '@xterm/xterm/css/xterm.css'
import { useEffectiveTheme } from '../theme'
import { kittyEnterSequence, trackKittyKeyboard } from './kittyKeyboard'
import { PALETTES, schemeReport, type TermLook } from './palettes'
import type { TerminalProps } from './connection'

/** A key of the row a touch screen shows under the terminal (TouchKeys). */
export type RowKey = 'esc' | 'tab' | 'up' | 'down' | 'left' | 'right' | '/' | '~' | '|' | '-'
/** Ctrl from the row: off, down for the next key only, or locked down. */
export type CtrlMode = 'off' | 'once' | 'lock'
/** What the row of keys drives in a view. */
export interface TermHandle {
  /** Sends a key of the row as the keyboard's own key would be sent: the
   *  arrows in the program's cursor key mode, and with Ctrl where it is
   *  down. */
  press(key: RowKey, ctrl: boolean): void
  /** Ctrl from the row for what is typed next; onUsed is told when a key
   *  typed took the once-only Ctrl. */
  setCtrl(mode: CtrlMode, onUsed?: () => void): void
  focus(): void
}

/** What a key sends with Ctrl down, as a keyboard's Ctrl sends it, or null
 *  where it sends the key itself. */
export function withCtrl(ch: string): string | null {
  if (ch.length !== 1) return null
  const c = ch.toLowerCase()
  if (c >= 'a' && c <= 'z') return String.fromCharCode(c.charCodeAt(0) - 96)
  const table: Record<string, string> = { ' ': '\x00', '@': '\x00', '2': '\x00', '[': '\x1b', '3': '\x1b', '\\': '\x1c', '4': '\x1c', ']': '\x1d', '5': '\x1d', '^': '\x1e', '6': '\x1e', '_': '\x1f', '-': '\x1f', '/': '\x1f', '7': '\x1f', '?': '\x7f', '8': '\x7f' }
  return table[c] ?? null
}

/** What a key of the row sends: the arrows as xterm sends them, in normal
 *  or application cursor key mode (DECCKM), and as CSI 1;5 with Ctrl. */
export function rowKeySequence(key: RowKey, ctrl: boolean, appCursor: boolean): string {
  const arrow = { up: 'A', down: 'B', right: 'C', left: 'D' } as Record<string, string>
  const a = arrow[key]
  if (a) return ctrl ? `\x1b[1;5${a}` : appCursor ? `\x1bO${a}` : `\x1b[${a}`
  if (key === 'esc') return '\x1b'
  if (key === 'tab') return '\t'
  return (ctrl && withCtrl(key)) || key
}

/**
 * A terminal view over a connection the host supplies.
 *
 * This is the Studio's stand-in for the shared view proposed in
 * parallelworks/foundation#859: xterm.js with the fit, unicode11, web-links
 * and clipboard addons, WebGL when the browser has it and xterm's own
 * renderer when it does not, the kitty keyboard handling Pwtty already has,
 * a dark and a light palette (palettes.ts), and the connecting, closed and
 * reconnect states. It knows nothing of websockets or ssh.
 *
 * A switch of termTheme recolors the same view in place, keeping the shell
 * and its scrollback, and a program that asked to hear of switches (mode
 * 2031, which xterm.js does not have) is told, so it can ask for the new
 * colors (OSC 10 and 11, which xterm.js answers from the palette).
 */
export function Terminal({ connection, title, connecting, closedText, onReconnect, reconnectLabel, namedKeys, clearTick, className, autoFocus, shown = true, place, fontSize = 14, termTheme = 'dark', onTitle, onHandle }: TerminalProps & { autoFocus?: boolean; shown?: boolean; place?: string; fontSize?: number; termTheme?: TermLook; onTitle?: (title: string) => void; onHandle?: (h: TermHandle | null) => void }) {
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<XTerm | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const [shellTitle, setShellTitle] = useState<string>('')
  const [exited, setExited] = useState<number | null | undefined>(undefined)
  const theme = useEffectiveTheme()
  const onTitleRef = useRef(onTitle)
  onTitleRef.current = onTitle
  // Whether the program in the view asked to hear of a switch between dark
  // and light (mode 2031), and the look it was last told of or started in.
  const reportsRef = useRef(false)
  const lookRef = useRef<TermLook>(termTheme)
  const connectionRef = useRef(connection)
  connectionRef.current = connection
  const onHandleRef = useRef(onHandle)
  onHandleRef.current = onHandle

  useEffect(() => {
    const host = hostRef.current
    if (!host) return
    const term = new XTerm({
      cursorBlink: true,
      cursorStyle: 'bar',
      cursorWidth: 2,
      allowProposedApi: true,
      fontFamily: '"Geist Mono", ui-monospace, "SF Mono", Menlo, Consolas, "Liberation Mono", "DejaVu Sans Mono", monospace',
      fontSize,
      smoothScrollDuration: 0,
      theme: readTheme(host, termTheme),
    })
    termRef.current = term
    reportsRef.current = false
    lookRef.current = termTheme
    const fit = new FitAddon()
    fitRef.current = fit
    term.loadAddon(fit)
    term.loadAddon(new Unicode11Addon())
    term.unicode.activeVersion = '11'
    term.loadAddon(new WebLinksAddon())
    term.loadAddon(new ClipboardAddon())
    let webgl: WebglAddon | null = null
    // The addon throws from inside term.open when the context is missing,
    // which no try here can catch; ask first, and let xterm's own renderer
    // draw where WebGL2 is not there.
    if (hasWebGL2()) {
      try {
        // The drawing buffer is kept between frames. WebKit (the Linux
        // app's web view) shows a WebGL frame that swaps its buffer only
        // when the next one starts, so the last frame drawn stayed unseen:
        // after a switch of theme, output with no key after it, and in a
        // pane without focus, whose cursor does not blink. Kept, the frame
        // is shown as drawn, and no frame more is drawn.
        webgl = new WebglAddon(true)
        term.loadAddon(webgl)
        webgl.onContextLoss(() => {
          webgl?.dispose()
          webgl = null
        })
      } catch {
        webgl = null
      }
    }
    term.open(host)
    fitTo(term, fit, host)

    const kitty = trackKittyKeyboard(term)
    // Mode 2031 (contour-terminal/vt-extensions, color-palette-update-
    // notifications): a program sets it to be told of a switch between dark
    // and light, and CSI ? 996 n asks which it is now. xterm.js knows
    // neither; its own handling of the rest of each sequence goes on.
    const has2031 = (params: (number | number[])[]) => params.includes(2031)
    const offModes = [
      term.parser.registerCsiHandler({ prefix: '?', final: 'h' }, params => { if (has2031(params)) reportsRef.current = true; return false }),
      term.parser.registerCsiHandler({ prefix: '?', final: 'l' }, params => { if (has2031(params)) reportsRef.current = false; return false }),
      term.parser.registerCsiHandler({ prefix: '?', intermediates: '$', final: 'p' }, params => {
        if (params[0] !== 2031) return false
        connection.write(`\x1b[?2031;${reportsRef.current ? 1 : 2}$y`)
        return true
      }),
      term.parser.registerCsiHandler({ prefix: '?', final: 'n' }, params => {
        if (params[0] !== 996) return false
        connection.write(schemeReport(lookRef.current))
        return true
      }),
      // A full reset turns the mode off, as it does every other.
      term.parser.registerEscHandler({ final: 'c' }, () => { reportsRef.current = false; return false }),
    ]
    term.attachCustomKeyEventHandler(e => {
      const mac = navigator.userAgent.includes('Mac')
      if (mac && e.metaKey && e.key === 'k' && !namedKeys) {
        e.stopPropagation()
        term.clear()
        return false
      }
      if (namedKeys && (e.metaKey || e.ctrlKey)) {
        // The host asked for its named keys (foundation#362 item 11).
        return false
      }
      // xterm's legacy encoding collapses modified enter into \r; a TUI
      // that enabled the kitty protocol gets the CSI-u encoding it asked for.
      if (e.type === 'keydown' && e.key === 'Enter' && (e.shiftKey || e.ctrlKey) && !e.isComposing && kitty.active) {
        e.preventDefault()
        connection.write(kittyEnterSequence(e))
        return false
      }
      return true
    })

    const offData = connection.onData(data => term.write(typeof data === 'string' ? data : new Uint8Array(data)))
    // xterm owns the keyboard; every byte it encodes (a letter, Enter, an
    // arrow key, a paste) goes to the shell. Without this the view draws the
    // shell's output but the shell never hears what was typed.
    // Ctrl from the touch row applies to the next key typed, from either
    // keyboard; the row's own keys come through as they are.
    const ctrl: { mode: CtrlMode; onUsed?: () => void; raw: boolean } = { mode: 'off', raw: false }
    const offInput = term.onData(data => {
      const c = !ctrl.raw && ctrl.mode !== 'off' ? withCtrl(data) : null
      if (c !== null && ctrl.mode === 'once') { ctrl.mode = 'off'; ctrl.onUsed?.() }
      connection.write(c ?? data)
    })
    onHandleRef.current?.({
      press(key, withCtrlDown) {
        // As typed: xterm scrolls to the foot and clears a selection.
        ctrl.raw = true
        try { term.input(rowKeySequence(key, withCtrlDown, term.modes.applicationCursorKeysMode), true) } finally { ctrl.raw = false }
      },
      setCtrl(mode, onUsed) { ctrl.mode = mode; ctrl.onUsed = onUsed },
      focus() { term.focus() },
    })
    const offExit = connection.onExit(code => setExited(code ?? null))
    const offResize = term.onResize(({ cols, rows }) => connection.resize(cols, rows))
    const offTitle = term.onTitleChange(t => { setShellTitle(t); onTitleRef.current?.(t) })
    connection.resize(term.cols, term.rows)

    let frame = 0
    const refit = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        if (!termRef.current) return
        try {
          // Hidden, the view has no size: the shell keeps the one it had.
          if (fitTo(termRef.current, fit, host)) connection.resize(termRef.current.cols, termRef.current.rows)
        } catch { /* the view is not measurable yet */ }
      })
    }
    const ro = new ResizeObserver(refit)
    ro.observe(host)
    window.addEventListener('resize', refit)

    return () => {
      cancelAnimationFrame(frame)
      ro.disconnect()
      window.removeEventListener('resize', refit)
      offData()
      offInput.dispose()
      onHandleRef.current?.(null)
      offExit()
      offResize.dispose()
      offTitle.dispose()
      offModes.forEach(d => d.dispose())
      webgl?.dispose()
      term.dispose()
      termRef.current = null
      fitRef.current = null
    }
  }, [connection, namedKeys])

  // The accent behind the cursor changes with the page's theme, and the
  // palette with the panel's settings. The program is told after the colors
  // changed, so the colors it then asks for are the new ones.
  useEffect(() => {
    if (!termRef.current) return
    termRef.current.options.theme = readTheme(hostRef.current, termTheme)
    if (lookRef.current === termTheme) return
    lookRef.current = termTheme
    if (!reportsRef.current) return
    // Sent as a notice, not as typed input: the server drops it where the
    // shell itself is in front, as after a program that asked was killed.
    const c = connectionRef.current
    if (c.notify) c.notify(schemeReport(termTheme))
    else c.write(schemeReport(termTheme))
  }, [theme, termTheme])

  // The settings' font size reflows the same view, keeping its scrollback.
  useEffect(() => {
    const term = termRef.current
    if (!term) return
    term.options.fontSize = fontSize
    const frame = requestAnimationFrame(() => {
      try { if (fitRef.current && hostRef.current) fitTo(term, fitRef.current, hostRef.current) } catch { /* not measurable yet */ }
    })
    return () => cancelAnimationFrame(frame)
  }, [fontSize])

  // The panel shows one shell at a time; the one it shows takes the keyboard
  // without a click, as a terminal pulled up should, also when the panel is
  // shown again or moved between the drawer and the page.
  useEffect(() => {
    if (autoFocus && shown) termRef.current?.focus()
  }, [autoFocus, shown, place])

  // The header's terminal actions menu clears this pane by moving the tick.
  useEffect(() => {
    if (clearTick) termRef.current?.clear()
  }, [clearTick])

  const reconnect = useCallback(() => {
    setExited(undefined)
    onReconnect?.()
  }, [onReconnect])

  const heading = shellTitle || title || 'Terminal'
  return (
    <div className={`terminal-view ${className ?? ''}`}>
      <div className="terminal-bar">
        <span className="terminal-title" title={heading}>{heading}</span>
      </div>
      <div className="terminal-body">
        {/* What is behind the rows (the part of a row the height leaves,
            the padding) is the terminal's own background. */}
        <div ref={hostRef} className="terminal-host" style={{ background: PALETTES[termTheme].background }} />
        {connecting && exited === undefined && (
          <div className="terminal-cover" role="status"><span className="terminal-dot" />Connecting…</div>
        )}
        {exited !== undefined && (
          <div className="terminal-cover" role="status">
            <p>{closedText ?? (exited === null ? 'The shell has ended.' : `The shell exited (${exited}).`)}</p>
            {onReconnect && <button type="button" className="terminal-reconnect" onClick={reconnect}>{reconnectLabel ?? 'Reconnect'}</button>}
          </div>
        )}
      </div>
    </div>
  )
}

/** Fits the view to its host, and says whether it could: a hidden host has
 *  no size, and the view keeps its rows and columns. xterm measures its cell
 *  again after a resize, and a cell measured before the font had loaded
 *  (the first view after a start) then grows: the rows fitted to the old
 *  cell no longer fit, so they are fitted again to the new one. */
function fitTo(term: XTerm, fit: FitAddon, host: HTMLElement): boolean {
  if (!host.clientWidth || !host.clientHeight) return false
  fit.fit()
  const d = fit.proposeDimensions()
  if (d && (d.cols !== term.cols || d.rows !== term.rows)) fit.fit()
  return true
}

/** Whether this browser can give xterm a WebGL2 context. */
function hasWebGL2(): boolean {
  if (typeof WebGL2RenderingContext === 'undefined') return false
  try {
    return !!document.createElement('canvas').getContext('webgl2')
  } catch {
    return false
  }
}

/** xterm's colors for a look, with the cursor in the accent the panel
 *  gives (the page's own where the terminal matches it). */
function readTheme(host: HTMLElement | null | undefined, look: TermLook): ITheme {
  const palette = PALETTES[look]
  const accent = getComputedStyle(host ?? document.documentElement).getPropertyValue('--theme-accent').trim()
  return { ...palette, cursor: accent || palette.cursor, cursorAccent: palette.background }
}
