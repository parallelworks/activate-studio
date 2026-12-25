import { useEffect, useSyncExternalStore } from 'react'

/**
 * Whether this computer's piko is being started for what the page sends.
 * Where its daemon is not running, the server starts it and holds a
 * message, or a picture attached for one, until it answers, up to a bound
 * (server-go chat/pwcodesendstart.go). While a send or an upload takes
 * longer than a moment, the page asks the server whether it is starting
 * piko, once a second until it ends, so the session can say so meanwhile,
 * with Do not send, which ends the wait (endWait).
 */
let startingNow = false
const listeners = new Set<() => void>()
function set(v: boolean): void {
  if (startingNow === v) return
  startingNow = v
  for (const l of listeners) l()
}
function subscribe(l: () => void): () => void {
  listeners.add(l)
  return () => { listeners.delete(l) }
}

/** Whether a send waits for piko to start, for a component to show. */
export function usePikoStarting(): boolean {
  return useSyncExternalStore(subscribe, () => startingNow, () => false)
}

/** How long a send runs before the page asks, and how often after. */
export const STARTING_FIRST_MS = 800
export const STARTING_EVERY_MS = 1000

// One asking for all that wait: active counts them, round tells an ask
// from an earlier round apart.
let active = 0
let round = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function ask(r: number): Promise<void> {
  try {
    const res = await fetch('/api/chat/pwcode/starting')
    const d = res.ok ? await res.json() as { starting?: boolean } : null
    if (r === round && active > 0 && d) set(!!d.starting)
  } catch { /* asked again in a second */ }
  if (r === round && active > 0) timer = setTimeout(() => { void ask(r) }, STARTING_EVERY_MS)
}
function begin(): void {
  if (active++ > 0) return
  const r = ++round
  timer = setTimeout(() => { void ask(r) }, STARTING_FIRST_MS)
}
function end(): void {
  if (--active > 0) return
  round++
  clearTimeout(timer)
  set(false)
}

/** watchStart is p, a send to this computer's piko, asking meanwhile
 *  whether piko is being started for it. */
export function watchStart<T>(p: Promise<T>): Promise<T> {
  begin()
  return p.finally(end)
}

/** Asks the same while busy holds (a picture being saved with the
 *  session, which also waits for piko to start). */
export function usePikoStartingWhile(busy: boolean): void {
  useEffect(() => {
    if (!busy) return
    begin()
    return end
  }, [busy])
}

/** Do not send: ends every send to the session waiting for piko to start.
 *  Each comes back not sent. */
export async function endWait(machine: string, session: string): Promise<void> {
  try {
    await fetch('/api/chat/pwcode/starting/end', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ machine, session }),
    })
  } catch { /* the send ends at the bound */ }
}

/** The notice's words, and its button. */
export const PIKO_STARTING = 'piko is starting. What you send goes as soon as it runs.'
export const DO_NOT_SEND = 'Do not send'
