import type { TerminalConnection } from './connection'

/**
 * The Studio's side of the terminal wire. The Go server owns the PTY; the
 * page owns the view. Binary frames, one byte of type and the rest its
 * payload, in both directions:
 *
 *   0x01 resize  {"cols":N,"rows":N}   page -> server
 *   0x02 input   the bytes typed       page -> server
 *   0x03 output  the PTY's bytes       server -> page
 *   0x04 exit    {"code":N}            server -> page; at a stop of the
 *                                        Studio {"code":null,"studio":
 *                                        "restart"} or "stop"
 *   0x05 error   a sentence            server -> page (a shell that could
 *                                        not start after the socket opened,
 *                                        as on a workspace started first)
 *   0x06 notice  bytes no key made     page -> server (mode 2031's report;
 *                                        dropped where the shell itself is
 *                                        in front on this computer)
 *
 * This adapter is what the Foundation's terminal view (#859) would call a
 * connection. A different host can swap it for an ssh channel without
 * changing the view.
 */

export type TerminalTarget =
  | { kind: 'local' }
  | { kind: 'ssh'; destination: string; port?: number; sshOptions?: string }
  | { kind: 'pw'; site: string }
  /** A shell in a library's folder, on the system the library is on; the
   *  server finds which from the library's id. */
  | { kind: 'library'; library: string }
  /** piko on this computer on a chat's session, or with none piko's list
   *  of chats; the server builds pw's command from the id alone. */
  | { kind: 'piko'; session?: string }

export type TerminalState = 'connecting' | 'open' | 'closed' | 'failed'

export interface TerminalLink extends TerminalConnection {
  state: TerminalState
  /** Why the shell could not open or has ended, when known. */
  reason: string | null
  onState(handler: (state: TerminalState, reason: string | null) => void): () => void
  close(): void
}

const RESIZE = 0x01
const INPUT = 0x02
const OUTPUT = 0x03
const EXIT = 0x04
const ERROR = 0x05
const NOTICE = 0x06

/** The target's query words, as the server reads them. */
export function targetQuery(t: TerminalTarget): URLSearchParams {
  const q = new URLSearchParams()
  if (t.kind === 'ssh') {
    q.set('kind', 'ssh')
    q.set('destination', t.destination)
    if (t.port) q.set('port', String(t.port))
    if (t.sshOptions) q.set('sshOptions', t.sshOptions)
  } else if (t.kind === 'pw') {
    q.set('kind', 'pw')
    q.set('site', t.site)
  } else if (t.kind === 'library') {
    q.set('kind', 'library')
    q.set('library', t.library)
  } else if (t.kind === 'piko') {
    q.set('kind', 'piko')
    if (t.session) q.set('session', t.session)
  } else {
    q.set('kind', 'local')
  }
  return q
}

/** The address of a target's socket on the page's own origin. */
export function terminalSocketUrl(t: TerminalTarget, loc: Pick<Location, 'protocol' | 'host'> = window.location): string {
  return `${loc.protocol === 'https:' ? 'wss:' : 'ws:'}//${loc.host}/api/terminal/socket?${targetQuery(t).toString()}`
}

/** Why the server would refuse this target, or null when it would open it.
 *  A WebSocket handshake's answer is not readable by the page, so the page
 *  asks first and can show the server's sentence. */
export async function checkTerminal(t: TerminalTarget): Promise<string | null> {
  const res = await fetch(`/api/terminal/ready?${targetQuery(t).toString()}`)
  if (res.ok) return null
  const body = await res.json().catch(() => ({})) as { error?: string }
  return body.error ?? `The terminal could not open (HTTP ${res.status}).`
}

/** Whether piko opens in the Studio's terminal on a chat's session: ready,
 *  or the server's sentence and whether it stands whatever the person does
 *  in the chat (terminal off, sign-in on, Windows), where the page offers
 *  no button. */
export type PikoReady = { ok: true } | { ok: false; why: string; standing: boolean }

export async function pikoReady(session: string): Promise<PikoReady> {
  const res = await fetch(`/api/terminal/ready?${targetQuery({ kind: 'piko', session }).toString()}`, { cache: 'no-store' })
  if (res.ok) return { ok: true }
  const body = await res.json().catch(() => ({})) as { error?: string; standing?: boolean }
  return { ok: false, why: body.error ?? `The terminal could not open (HTTP ${res.status}).`, standing: body.standing === true }
}

/** How many shells the terminal panel has running on this page, as it last
 *  said: Settings asks before switching the terminal off over them. */
let runningShells = 0
export function setRunningShells(n: number): void { runningShells = n }
export function shellsRunning(): number { return runningShells }

/** The page's ask that the terminal panel end its shells, as Close and end
 *  does: Settings sends it once the person said yes. */
export const END_SHELLS_EVENT = 'ade:terminal-end-shells'
export function endShells(): void { window.dispatchEvent(new Event(END_SHELLS_EVENT)) }

/** The page's ask that the terminal panel open piko on a chat's session
 *  (none: piko's list of chats), in a tab named label. */
export const OPEN_PIKO_EVENT = 'ade:open-piko-terminal'
export interface OpenPikoDetail { session?: string; label: string }

export function openPikoInTerminal(detail: OpenPikoDetail): void {
  window.dispatchEvent(new CustomEvent<OpenPikoDetail>(OPEN_PIKO_EVENT, { detail }))
}

/** What a pane says when the Studio's stop ended its shell. */
export const STUDIO_RESTARTED = 'The Studio restarted, so this shell ended.'
export const STUDIO_STOPPED = 'The Studio stopped, so this shell ended.'
/** The first line of a shell that takes the place of one a stop ended:
 *  Reconnect on its pane (openTerminal's `afterStop`), or the first shell
 *  opened on the page that reloads onto the new version. */
export const NEW_SHELL_LINE = 'The Studio restarted, so this is a new shell. What ran in the one before has ended.'

/** A page that saw a stop end a shell writes when to its tab's session
 *  storage as it goes, so the first shell on the page it reloads to says
 *  it is new; a page that stays writes nothing, and a shell it opens with +
 *  says nothing. Reopen now opens a new window, without the tab's session
 *  storage, so it writes to local storage instead, with this page's mark,
 *  while a shell is open on the page; a browser tab has no Reopen now, so
 *  only the app's window writes that one. Not said ten minutes after. */
const RESTART_KEY = 'ade:terminal-restarted'
const REOPEN_KEY = 'ade:terminal-reopened'
const RESTART_SAID_FOR = 10 * 60_000
const PAGE = Math.random().toString(36).slice(2)
let stoppedAt = 0
/** Shells open on this page (piko is not a shell here). */
let shellsOpen = 0

function noteStopped(): void {
  if (!stoppedAt) {
    // This tab's own session storage.
    let tab: Storage | null = null
    try { tab = sessionStorage } catch { /* not allowed here */ }
    window.addEventListener('pagehide', () => {
      try { tab?.setItem(RESTART_KEY, String(stoppedAt)) } catch { /* private mode */ }
    }, { once: true })
  }
  stoppedAt = Date.now()
}

/** Before Reopen now, which ends the window and its shells: noted where a
 *  shell is open on the page. */
export function noteRestartAsked(): void {
  if (shellsOpen === 0) return
  try { localStorage.setItem(REOPEN_KEY, JSON.stringify({ at: Date.now(), page: PAGE })) } catch { /* private mode */ }
}

const recent = (at: unknown, now: number) => typeof at === 'number' && at > 0 && now - at >= 0 && now - at <= RESTART_SAID_FOR

/** Whether the page loaded just after a stop ended a shell on the page
 *  before it in this tab, or after Reopen now ended the window's; true once
 *  only. What it takes is cleared. */
export function takeRestarted(now = Date.now()): boolean {
  let said = false
  try {
    const at = sessionStorage.getItem(RESTART_KEY)
    if (at !== null) {
      sessionStorage.removeItem(RESTART_KEY)
      said = recent(Number(at), now)
    }
  } catch { /* private mode */ }
  try {
    const raw = localStorage.getItem(REOPEN_KEY)
    if (raw) {
      const { at, page } = JSON.parse(raw) as { at?: number; page?: string }
      if (page !== PAGE) {
        localStorage.removeItem(REOPEN_KEY)
        said = recent(at, now) || said
      }
    }
  } catch { /* private mode */ }
  return said
}

function frame(kind: number, payload: Uint8Array): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(1 + payload.length)
  out[0] = kind
  out.set(payload, 1)
  return out
}

const encoder = new TextEncoder()
const decoder = new TextDecoder()

/** Open a terminal to a target. Throws only for a browser that cannot make
 *  a WebSocket; everything after that arrives through `onState`. */
export function openTerminal(target: TerminalTarget, cols: number, rows: number, opts: { afterStop?: boolean } = {}): TerminalLink {
  const q = new URLSearchParams({ cols: String(cols), rows: String(rows) })
  const url = terminalSocketUrl(target)
  const ws = new WebSocket(`${url}&${q.toString()}`)
  ws.binaryType = 'arraybuffer'

  let state: TerminalState = 'connecting'
  let reason: string | null = null
  let closedByUs = false
  let exited = false
  let exitCode: number | null | undefined
  const dataHandlers = new Set<(data: string | Uint8Array) => void>()
  const exitHandlers = new Set<(code: number | null) => void>()
  const stateHandlers = new Set<(state: TerminalState, reason: string | null) => void>()
  const pendingOut: Uint8Array<ArrayBuffer>[] = []
  const pendingIn: (string | Uint8Array)[] = []
  // Dim, just before the shell's first output, which every reader then
  // has (what comes before a reader is the first reader's alone).
  let restartLine = target.kind !== 'piko' && (takeRestarted() || !!opts.afterStop)

  const setState = (next: TerminalState, why: string | null) => {
    state = next
    reason = why
    stateHandlers.forEach(fn => fn(state, reason))
  }
  const deliver = (data: string | Uint8Array) => {
    if (dataHandlers.size === 0) {
      pendingIn.push(data)
      return
    }
    dataHandlers.forEach(fn => fn(data))
  }
  let counted = false
  const uncount = () => { if (counted) { counted = false; shellsOpen-- } }
  const finish = (code: number | null) => {
    uncount()
    if (exited) return
    exited = true
    exitCode = code
    exitHandlers.forEach(fn => fn(code))
  }

  ws.onopen = () => {
    if (target.kind !== 'piko' && !counted) { counted = true; shellsOpen++ }
    setState('open', null)
    pendingOut.splice(0).forEach(b => ws.send(b))
  }
  ws.onmessage = ev => {
    if (!(ev.data instanceof ArrayBuffer)) return
    const bytes = new Uint8Array(ev.data)
    if (bytes.length === 0) return
    const body = bytes.subarray(1)
    switch (bytes[0]) {
      case OUTPUT:
        if (restartLine) { restartLine = false; deliver(encoder.encode(`\x1b[2m${NEW_SHELL_LINE}\x1b[0m\r\n`)) }
        deliver(body)
        break
      case EXIT: {
        let code: number | null = null
        let studio: unknown
        try { ({ code = null, studio } = JSON.parse(decoder.decode(body)) as { code?: number | null; studio?: unknown }) } catch { /* no code */ }
        if (studio === 'restart' || studio === 'stop') {
          noteStopped()
          setState('closed', studio === 'restart' ? STUDIO_RESTARTED : STUDIO_STOPPED)
        }
        finish(code)
        break
      }
      case ERROR:
        setState('failed', decoder.decode(body) || 'The terminal did not open.')
        finish(null)
        break
    }
  }
  ws.onerror = () => {
    if (state === 'connecting') setState('failed', 'The terminal did not answer.')
  }
  ws.onclose = () => {
    if (closedByUs || exited) return
    setState(state === 'open' ? 'closed' : 'failed', state === 'open' ? 'The connection closed.' : reason ?? 'The terminal did not answer.')
    finish(null)
  }

  const send = (bytes: Uint8Array<ArrayBuffer>) => {
    if (ws.readyState === WebSocket.OPEN) ws.send(bytes)
    else if (ws.readyState === WebSocket.CONNECTING) pendingOut.push(bytes)
  }

  return {
    get state() { return state },
    get reason() { return reason },
    write(data) {
      send(frame(INPUT, typeof data === 'string' ? encoder.encode(data) : data))
    },
    notify(data) {
      send(frame(NOTICE, encoder.encode(data)))
    },
    resize(c, r) {
      send(frame(RESIZE, encoder.encode(JSON.stringify({ cols: c, rows: r }))))
    },
    onData(handler) {
      dataHandlers.add(handler)
      if (dataHandlers.size === 1) pendingIn.splice(0).forEach(handler)
      return () => dataHandlers.delete(handler)
    },
    onExit(handler) {
      exitHandlers.add(handler)
      if (exitCode !== undefined) handler(exitCode)
      return () => exitHandlers.delete(handler)
    },
    onState(handler) {
      stateHandlers.add(handler)
      handler(state, reason)
      return () => stateHandlers.delete(handler)
    },
    close() {
      closedByUs = true
      uncount()
      try { ws.close() } catch { /* already gone */ }
    },
  }
}
