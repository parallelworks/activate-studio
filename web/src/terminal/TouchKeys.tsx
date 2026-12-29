import { useEffect, useRef, useState } from 'react'
import { CloseIcon } from '@parallelworks/ui/icons'
import type { CtrlMode, RowKey, TermHandle } from './Terminal'

/**
 * The row of keys a touch screen shows under the terminal: the keys an
 * iPad's and a phone's keyboard do not have (esc, tab, ctrl, the arrows) and
 * a few that take a second page there. A press keeps the terminal's focus,
 * so the on-screen keyboard stays up; held, an arrow repeats. ctrl is down
 * for the next key, from the row or the keyboard, and twice locks it down
 * until it is pressed again. With a keyboard attached the row can be put
 * away, and stays away in this browser.
 */

const KEYS_KEY = 'ade-terminal-keys'
const REPEAT_AFTER_MS = 400
const REPEAT_EVERY_MS = 60

const ROW: { key: RowKey; label: string; name: string; repeats?: boolean }[] = [
  { key: 'esc', label: 'esc', name: 'Escape' },
  { key: 'tab', label: 'tab', name: 'Tab' },
  { key: 'up', label: '↑', name: 'Up', repeats: true },
  { key: 'down', label: '↓', name: 'Down', repeats: true },
  { key: 'left', label: '←', name: 'Left', repeats: true },
  { key: 'right', label: '→', name: 'Right', repeats: true },
  { key: '/', label: '/', name: 'Slash' },
  { key: '~', label: '~', name: 'Tilde' },
  { key: '|', label: '|', name: 'Vertical bar' },
  { key: '-', label: '-', name: 'Hyphen' },
]

/** Whether the row shows, as stored; given a value, stores it first. */
export function touchKeysShown(set?: boolean): boolean {
  try {
    if (set !== undefined) localStorage.setItem(KEYS_KEY, set ? 'shown' : 'away')
    return localStorage.getItem(KEYS_KEY) !== 'away'
  } catch {
    return set ?? true
  }
}

/** Whether the main pointer is a finger: a phone or a tablet, a keyboard
 *  attached or not. Followed as it changes. */
export function useTouchScreen(): boolean {
  const query = '(pointer: coarse)'
  const [touch, setTouch] = useState(() => typeof matchMedia === 'function' && matchMedia(query).matches)
  useEffect(() => {
    if (typeof matchMedia !== 'function') return
    const m = matchMedia(query)
    const on = () => setTouch(m.matches)
    m.addEventListener?.('change', on)
    return () => m.removeEventListener?.('change', on)
  }, [])
  return touch
}

export function TouchKeys({ pane, handleOf, onPutAway }: {
  /** The pane in front, whose view the keys go to. */
  pane: number
  /** A pane's view, while it is there. */
  handleOf: (pane: number) => TermHandle | undefined
  onPutAway: () => void
}) {
  const handle = () => handleOf(pane)
  const [ctrl, setCtrl] = useState<CtrlMode>('off')
  const ctrlRef = useRef<CtrlMode>('off')
  const repeat = useRef<{ wait: number; every: number } | null>(null)
  const changeCtrl = (mode: CtrlMode) => {
    ctrlRef.current = mode
    setCtrl(mode)
    handle()?.setCtrl(mode, () => { ctrlRef.current = 'off'; setCtrl('off') })
  }
  // Another pane in front: ctrl goes with the row, and the view left lets
  // go of it. The row leaving (put away, a mouse or trackpad taking over,
  // no pane) lets go too, or keys typed later would still take ctrl.
  useEffect(() => {
    handleOf(pane)?.setCtrl(ctrlRef.current, () => { ctrlRef.current = 'off'; setCtrl('off') })
    return () => { handleOf(pane)?.setCtrl('off') }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pane])
  const stop = () => {
    if (!repeat.current) return
    clearTimeout(repeat.current.wait)
    clearInterval(repeat.current.every)
    repeat.current = null
  }
  useEffect(() => stop, [])
  const send = (key: RowKey) => {
    const h = handle()
    if (!h) return
    h.press(key, ctrlRef.current !== 'off')
    if (ctrlRef.current === 'once') changeCtrl('off')
  }
  const down = (e: React.PointerEvent, key: RowKey, repeats?: boolean) => {
    // The terminal keeps its focus, and the on-screen keyboard stays up.
    e.preventDefault()
    stop()
    send(key)
    if (!repeats) return
    const wait = window.setTimeout(() => {
      if (repeat.current) repeat.current.every = window.setInterval(() => send(key), REPEAT_EVERY_MS)
    }, REPEAT_AFTER_MS)
    repeat.current = { wait, every: 0 }
  }
  return (
    <div className="terminal-keys" role="toolbar" aria-label="Keys">
      {ROW.slice(0, 2).map(k => (
        <button
          key={k.key}
          type="button"
          className="terminal-key"
          aria-label={k.name}
          onPointerDown={e => down(e, k.key, k.repeats)}
          onPointerUp={stop}
          onPointerCancel={stop}
          onPointerLeave={stop}
          onContextMenu={e => e.preventDefault()}
          // Enter or Space on the button itself, with no pointer.
          onClick={e => { if (e.detail === 0) send(k.key) }}
        >{k.label}</button>
      ))}
      <button
        type="button"
        className={`terminal-key terminal-key-ctrl${ctrl !== 'off' ? ' down' : ''}${ctrl === 'lock' ? ' locked' : ''}`}
        aria-label={ctrl === 'lock' ? 'Control, locked down' : 'Control'}
        aria-pressed={ctrl !== 'off'}
        title={ctrl === 'lock' ? 'Ctrl is locked down: press to let go' : ctrl === 'once' ? 'Ctrl is down for the next key: press again to lock it' : 'Ctrl for the next key; twice locks it'}
        onPointerDown={e => { e.preventDefault(); changeCtrl(ctrl === 'off' ? 'once' : ctrl === 'once' ? 'lock' : 'off') }}
        onClick={e => { if (e.detail === 0) changeCtrl(ctrl === 'off' ? 'once' : ctrl === 'once' ? 'lock' : 'off') }}
      >ctrl</button>
      {ROW.slice(2).map(k => (
        <button
          key={k.key}
          type="button"
          className="terminal-key"
          aria-label={k.name}
          onPointerDown={e => down(e, k.key, k.repeats)}
          onPointerUp={stop}
          onPointerCancel={stop}
          onPointerLeave={stop}
          onContextMenu={e => e.preventDefault()}
          // Enter or Space on the button itself, with no pointer.
          onClick={e => { if (e.detail === 0) send(k.key) }}
        >{k.label}</button>
      ))}
      <button
        type="button"
        className="terminal-key terminal-keys-away"
        aria-label="Put the keys away"
        title="Put the keys away (with a keyboard attached). Terminal actions, Show the row of keys, brings them back."
        onPointerDown={e => e.preventDefault()}
        onClick={() => { stop(); touchKeysShown(false); onPutAway() }}
      ><CloseIcon /></button>
    </div>
  )
}
