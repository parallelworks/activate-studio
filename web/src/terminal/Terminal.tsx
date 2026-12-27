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
import type { TerminalProps } from './connection'

/**
 * A terminal view over a connection the host supplies.
 *
 * This is the Studio's stand-in for the shared view proposed in
 * parallelworks/foundation#859: xterm.js with the fit, unicode11, web-links
 * and clipboard addons, WebGL when the browser has it and xterm's own
 * renderer when it does not, the kitty keyboard handling Pwtty already has,
 * the package's colors following light and dark, and the connecting, closed
 * and reconnect states. It knows nothing of websockets or ssh.
 */
export function Terminal({ connection, title, connecting, closedText, onReconnect, reconnectLabel, namedKeys, clearTick, className, autoFocus, fontSize = 14, termTheme = 'dark', onTitle }: TerminalProps & { autoFocus?: boolean; fontSize?: number; termTheme?: 'dark' | 'light'; onTitle?: (title: string) => void }) {
  const hostRef = useRef<HTMLDivElement>(null)
  const termRef = useRef<XTerm | null>(null)
  const fitRef = useRef<FitAddon | null>(null)
  const [shellTitle, setShellTitle] = useState<string>('')
  const [exited, setExited] = useState<number | null | undefined>(undefined)
  const theme = useEffectiveTheme()
  const onTitleRef = useRef(onTitle)
  onTitleRef.current = onTitle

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
        webgl = new WebglAddon()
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
    fit.fit()

    const kitty = trackKittyKeyboard(term)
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
    const offInput = term.onData(data => connection.write(data))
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
          fit.fit()
          connection.resize(termRef.current.cols, termRef.current.rows)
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
      offExit()
      offResize.dispose()
      offTitle.dispose()
      webgl?.dispose()
      term.dispose()
      termRef.current = null
      fitRef.current = null
    }
  }, [connection, namedKeys])

  // The tokens behind the view change with the page's theme, and the
  // terminal's own theme with the panel's settings.
  useEffect(() => {
    if (termRef.current) termRef.current.options.theme = readTheme(hostRef.current, termTheme)
  }, [theme, termTheme])

  // The settings' font size reflows the same view, keeping its scrollback.
  useEffect(() => {
    const term = termRef.current
    if (!term) return
    term.options.fontSize = fontSize
    const frame = requestAnimationFrame(() => {
      try { fitRef.current?.fit() } catch { /* not measurable yet */ }
    })
    return () => cancelAnimationFrame(frame)
  }, [fontSize])

  // The panel shows one shell at a time; the one it shows takes the keyboard
  // without a click, as a terminal pulled up should.
  useEffect(() => {
    if (autoFocus) termRef.current?.focus()
  }, [autoFocus])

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
    <div className={`terminal-view${termTheme === 'light' ? ' theme-light' : ''} ${className ?? ''}`}>
      <div className="terminal-bar">
        <span className="terminal-title" title={heading}>{heading}</span>
      </div>
      <div className="terminal-body">
        <div ref={hostRef} className="terminal-host" />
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

/** Whether this browser can give xterm a WebGL2 context. */
function hasWebGL2(): boolean {
  if (typeof WebGL2RenderingContext === 'undefined') return false
  try {
    return !!document.createElement('canvas').getContext('webgl2')
  } catch {
    return false
  }
}

/** xterm's colors from the terminal's own surface: the dark tokens the panel
 *  sets, falling back to the page's contract tokens. The light theme is its
 *  own palette on a paper-white surface. */
function readTheme(host?: HTMLElement | null, termTheme: 'dark' | 'light' = 'dark'): ITheme {
  if (termTheme === 'light') return LIGHT_THEME
  const css = getComputedStyle(host ?? document.documentElement)
  const v = (name: string, fallback: string) => css.getPropertyValue(name).trim() || fallback
  const bg = v('--theme-panel-bg', '#1e1e1e')
  return {
    background: bg,
    foreground: v('--theme-app', '#d7d7d7'),
    cursor: v('--theme-accent', '#4a9eff'),
    cursorAccent: bg,
    selectionBackground: v('--theme-element-hover', 'rgba(127,127,127,0.35)'),
    black: '#3b4252',
    red: '#bf616a',
    green: '#a3be8c',
    yellow: '#ebcb8b',
    blue: '#81a1c1',
    magenta: '#b48ead',
    cyan: '#88c0d0',
    white: '#e5e9f0',
    brightBlack: '#4c566a',
    brightRed: '#d08770',
    brightGreen: '#b8d68a',
    brightYellow: '#f0d39b',
    brightBlue: '#8fb3d9',
    brightMagenta: '#c9a3c7',
    brightCyan: '#8fbcbb',
    brightWhite: '#eceff4',
  }
}

/** A light terminal on the same surface as the page, for the settings' Light
 *  choice: dark text, the accent for the cursor. */
const LIGHT_THEME: ITheme = {
  background: '#fbfbfa',
  foreground: '#24262b',
  cursor: '#2b5fa8',
  cursorAccent: '#fbfbfa',
  selectionBackground: 'rgba(43, 95, 168, 0.22)',
  black: '#24262b',
  red: '#a3353c',
  green: '#2f7a3e',
  yellow: '#7a5a00',
  blue: '#2b5fa8',
  magenta: '#7d3d7d',
  cyan: '#1f6f74',
  white: '#6b6e74',
  brightBlack: '#5b5f66',
  brightRed: '#c04a52',
  brightGreen: '#3f9a52',
  brightYellow: '#946f00',
  brightBlue: '#3d78c8',
  brightMagenta: '#9a559a',
  brightCyan: '#2f8a90',
  brightWhite: '#3c3f45',
}
