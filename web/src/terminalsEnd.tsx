import { useEffect, useState, useSyncExternalStore } from 'react'
import { ConfirmModal } from '@parallelworks/ui'
import { updatesApi } from './api'
import { tellWindowClose } from './nativeShell'

/**
 * A restart of the Studio ends every open terminal on it, everyone's, and
 * whatever runs there. Update now, Roll back and the other buttons that
 * restart it say so beforehand where one is open (TerminalsEndNote), and ask
 * first where one is in use: a program running in it, or a terminal whose
 * program the Studio cannot see, such as one on another computer
 * (askTerminalsEnd). The count is the server's (GET /api/updates/terminals):
 * a number only, for someone who may update the Studio. Anyone else, and a
 * server from before, reads null, and nothing here shows.
 *
 * Closing the app's window on Linux stops the Studio, and asks the same
 * way first (onWindowClose).
 *
 * It is read when a reader appears, when the window is focused, and before
 * a restart or a close, never on a timer.
 */

/** Every open terminal; those in use; and of those, the ones the Studio
 *  cannot see into, where a program may run or not. */
export interface TerminalsOpen { open: number; inUse: number; unseen: number }

let known: TerminalsOpen | null = null
let readAt = 0
let reading: Promise<TerminalsOpen | null> | null = null
const listeners = new Set<() => void>()

/** The count, read again unless read in the last two seconds or `fresh`. */
export function readTerminals(fresh = false): Promise<TerminalsOpen | null> {
  if (reading) return reading
  if (!fresh && readAt && Date.now() - readAt < 2000) return Promise.resolve(known)
  reading = updatesApi.terminals().then(t => {
    known = t
    readAt = Date.now()
    reading = null
    listeners.forEach(fn => fn())
    return t
  })
  return reading
}

/** For tests: forgets the count. */
export function resetTerminalsEnd(): void {
  known = null
  readAt = 0
  reading = null
  asking = null
  askListeners.forEach(fn => fn())
}

const onFocus = () => { void readTerminals() }

function subscribe(fn: () => void): () => void {
  listeners.add(fn)
  if (listeners.size === 1) window.addEventListener('focus', onFocus)
  return () => {
    listeners.delete(fn)
    if (listeners.size === 0) window.removeEventListener('focus', onFocus)
  }
}

/** The open terminals, read as the reader appears and when the window is
 *  focused; null until read, and for someone who may not update. */
export function useTerminalsOpen(): TerminalsOpen | null {
  useEffect(() => { void readTerminals() }, [])
  return useSyncExternalStore(subscribe, () => known, () => known)
}

const terminals = (n: number) => (n === 1 ? 'An open terminal' : `${n} open terminals`)

/** What a restart does to the open terminals, '' with none. */
export function terminalsEndText(t: TerminalsOpen | null): string {
  if (!t || t.open === 0) return ''
  const ends = `${terminals(t.open)} on this Studio ${t.open === 1 ? 'ends' : 'end'} when it restarts.`
  if (t.inUse === 0) return ends
  const running = t.inUse - t.unseen
  const where = (n: number) => (n === t.open ? (n === 1 ? 'it' : n === 2 ? 'both' : 'all of them') : `${n} of them`)
  if (running === 0) return `${ends} A program may be running in ${where(t.unseen)}.`
  if (t.unseen === 0) return `${ends} A program is running in ${where(running)}.`
  return `${ends} A program is running in ${running} of them, and may be in ${t.unseen} more.`
}

/** Said under a button that restarts the Studio, where a terminal is open. */
export function TerminalsEndNote({ className = 'muted key-note' }: { className?: string }) {
  const text = terminalsEndText(useTerminalsOpen())
  return text ? <p className={className} data-testid="terminals-end">{text}</p> : null
}

interface Asking { t: TerminalsOpen; action: string; label: string; stops: boolean; resolve: (go: boolean) => void }
let asking: Asking | null = null
const askListeners = new Set<() => void>()
let hosts = 0

/** Before a restart: true at once where no terminal is in use (or the
 *  count is not this person's to read); else asks, naming how many, and is
 *  true where the person goes on. `action` begins the sentence ("Updating"),
 *  `label` is the button that goes on ("Update now"). `stops`: the Studio
 *  stops rather than restarts; `onAsk` runs as the question opens. */
export async function askTerminalsEnd(action: string, label: string, opts: { stops?: boolean; onAsk?: () => void } = {}): Promise<boolean> {
  const t = await readTerminals(true)
  if (!t || t.inUse === 0 || hosts === 0) return true
  asking?.resolve(false)
  opts.onAsk?.()
  return new Promise(resolve => {
    asking = { t, action, label, stops: !!opts.stops, resolve }
    askListeners.forEach(fn => fn())
  })
}

/** The app's window on Linux is closing (desktop/wails, closeask.go): it
 *  closes at once where no terminal is in use, else once the person goes
 *  on. A window that hears nothing within two seconds closes. */
async function onWindowClose(): Promise<void> {
  const go = await askTerminalsEnd('Closing the window', 'Close', { stops: true, onAsk: () => tellWindowClose('asking') })
  tellWindowClose(go ? 'close' : 'stay')
}

const CLOSE_EVENT = 'studio-shell-close'
const onClose = () => { void onWindowClose() }

function answer(go: boolean) {
  const a = asking
  asking = null
  askListeners.forEach(fn => fn())
  a?.resolve(go)
}

/** The question askTerminalsEnd asks, once in the app. */
export function TerminalsEndAsk() {
  const [, render] = useState(0)
  useEffect(() => {
    if (hosts++ === 0) window.addEventListener(CLOSE_EVENT, onClose)
    const fn = () => render(n => n + 1)
    askListeners.add(fn)
    return () => {
      if (--hosts === 0) window.removeEventListener(CLOSE_EVENT, onClose)
      askListeners.delete(fn)
    }
  }, [])
  const a = asking
  if (!a) return null
  const n = a.t.inUse
  return (
    <ConfirmModal open onClose={() => answer(false)}
      title={n === 1 ? 'End a terminal in use?' : `End ${n} terminals in use?`}
      description={`${a.action} ${a.stops ? 'stops' : 'restarts'} the Studio, which ends every open terminal on it. A program is running in ${n === 1 ? 'one of them' : `${n} of them`}, or may be where the Studio cannot see, such as on another computer. It stops and is not started again.`}
      confirmLabel={a.label}
      cancelLabel="Not now"
      onConfirm={() => answer(true)} />
  )
}
