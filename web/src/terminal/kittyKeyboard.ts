// Ported from ACTIVATE web's Pwtty (components/Pwtty/kittyKeyboard.ts).
// xterm.js 6.0 does not implement the kitty keyboard protocol, so TUIs that
// request it (pw code, Claude Code) can't distinguish shift+enter from enter —
// both arrive as \r. This tracks the protocol requests an app writes to the
// terminal (CSI = flags ; mode u to set, CSI > flags u to push, CSI < n u to
// pop) so the key handler can synthesize the CSI-u encoding for modified
// enter. The capability query (CSI ? u) is deliberately left unanswered:
// only enter is implemented here, and apps that get no reply must accept
// both legacy and CSI-u encodings anyway.

import type { Terminal } from '@xterm/xterm'

const KITTY_DISAMBIGUATE = 1

// kitty caps its own stack at ~128 entries; matching that keeps a
// misbehaving app from growing ours forever.
const MAX_STACK_DEPTH = 128

type CsiParams = (number | number[])[]

function csiParam(params: CsiParams, index: number, fallback: number): number {
  const value = params[index]
  if (typeof value === 'number') {
    return value
  }
  if (Array.isArray(value)) {
    return value[0] ?? fallback
  }
  return fallback
}

export class KittyKeyboardTracker {
  private flags = 0
  private stack: number[] = []

  get active(): boolean {
    return (this.flags & KITTY_DISAMBIGUATE) !== 0
  }

  // CSI = flags ; mode u
  set(params: CsiParams): boolean {
    const flags = csiParam(params, 0, 0)
    const mode = csiParam(params, 1, 1)
    if (mode === 1) {
      this.flags = flags
    } else if (mode === 2) {
      this.flags |= flags
    } else if (mode === 3) {
      this.flags &= ~flags
    }
    return true
  }

  // CSI > flags u
  push(params: CsiParams): boolean {
    if (this.stack.length >= MAX_STACK_DEPTH) {
      this.stack.shift()
    }
    this.stack.push(this.flags)
    this.flags = csiParam(params, 0, 0)
    return true
  }

  // CSI < n u — popping past the bottom of the stack resets all flags.
  pop(params: CsiParams): boolean {
    // xterm delivers an omitted param as 0; the protocol default here is 1.
    // Computed rather than looped so a garbage count can't spin.
    const count = csiParam(params, 0, 1) || 1
    if (count > this.stack.length) {
      this.flags = 0
      this.stack.length = 0
    } else {
      this.flags = this.stack[this.stack.length - count] ?? 0
      this.stack.length -= count
    }
    return true
  }

  reset(): void {
    this.flags = 0
    this.stack.length = 0
  }
}

export function trackKittyKeyboard(terminal: Terminal): KittyKeyboardTracker {
  const tracker = new KittyKeyboardTracker()
  terminal.parser.registerCsiHandler({ prefix: '=', final: 'u' }, params =>
    tracker.set(params)
  )
  terminal.parser.registerCsiHandler({ prefix: '>', final: 'u' }, params =>
    tracker.push(params)
  )
  terminal.parser.registerCsiHandler({ prefix: '<', final: 'u' }, params =>
    tracker.pop(params)
  )
  // A real kitty terminal clears its keyboard flags on full (RIS) and soft
  // (DECSTR) reset — without this, a TUI killed before it could send its
  // disable sequence would leave the tracker stuck active with no way out,
  // since the backend replay buffer re-sends the enable on every reload.
  // These observers return false so xterm still processes the reset itself.
  terminal.parser.registerEscHandler({ final: 'c' }, () => {
    tracker.reset()
    return false
  })
  terminal.parser.registerCsiHandler({ intermediates: '!', final: 'p' }, () => {
    tracker.reset()
    return false
  })
  return tracker
}

type ModifierKeys = Pick<
  KeyboardEvent,
  'shiftKey' | 'altKey' | 'ctrlKey' | 'metaKey'
>

// CSI 13 ; modifiers u, where modifiers is 1 + a bitfield of
// shift=1, alt=2, ctrl=4, super=8.
export function kittyEnterSequence(e: ModifierKeys): string {
  const modifiers =
    1 +
    (e.shiftKey ? 1 : 0) +
    (e.altKey ? 2 : 0) +
    (e.ctrlKey ? 4 : 0) +
    (e.metaKey ? 8 : 0)
  return `\x1b[13;${modifiers}u`
}
