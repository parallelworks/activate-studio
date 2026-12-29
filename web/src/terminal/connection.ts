/**
 * The connection between a terminal view and wherever its shell runs.
 *
 * This is the interface proposed for the shared UI package in
 * parallelworks/foundation#859. The Studio keeps its own view for now,
 * because that change is not published: it draws xterm.js with the fit,
 * unicode, web-links, clipboard and WebGL addons, and knows nothing of a
 * transport. A host passes one of these; a websocket, an ssh channel and a
 * test double all satisfy it.
 *
 * When @parallelworks/ui exports `Terminal` and `TerminalConnection`, this
 * file becomes a re-export and the view below is deleted.
 */
export interface TerminalConnection {
  /** Send bytes (typed input, pasted text) to the shell. */
  write(data: string | Uint8Array): void
  /** Send a notice no key made, which a program asked for by setting a
   *  mode (mode 2031's light or dark report). A host may drop it where no
   *  such program is in front; one without this gets it by write. */
  notify?(data: string): void
  /** Tell the shell its viewport changed size. */
  resize(cols: number, rows: number): void
  /** Subscribe to the shell's output. Returns an unsubscribe function. */
  onData(handler: (data: string | Uint8Array) => void): () => void
  /** Subscribe to the shell ending. `code` is null when it did not exit
   *  cleanly (a dropped connection, a refused sign-in). Returns an
   *  unsubscribe function. */
  onExit(handler: (code: number | null) => void): () => void
}

/** How a terminal view is drawn. The host owns the connection, the title,
 *  the connecting and closed text, and the reconnect action; the view owns
 *  xterm and the keyboard. */
export interface TerminalProps {
  connection: TerminalConnection
  /** Shown above the view; the shell may change it through its title. */
  title?: string
  /** The shell has not answered yet. */
  connecting?: boolean
  /** Host text shown when the shell has ended. */
  closedText?: string
  /** Called when the person asks to connect again. */
  onReconnect?: () => void
  /** The reconnect button's words, Reconnect where none are given. */
  reconnectLabel?: string
  /** Forward named keys (Cmd/Ctrl+K and the like) to the page instead of
   *  the shell; foundation#362 item 11. */
  namedKeys?: boolean
  /** A number that, when it changes, clears the view's scrollback, as the
   *  terminal actions menu's Clear does. */
  clearTick?: number
  className?: string
}
