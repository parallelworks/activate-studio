import { useSyncExternalStore } from 'react'

/**
 * Whether this computer's piko is being started for a message the page
 * sent. Where its daemon is not running, the server starts it and holds the
 * message until it answers, up to a bound (server-go
 * chat/pwcodesendstart.go). A send that takes longer than a moment asks the
 * server whether it is starting piko, once a second until the send ends, so
 * the session can say so meanwhile.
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

let sending = 0

/** watchStart is p, a send to this computer's piko, asking meanwhile
 *  whether piko is being started for it. */
export function watchStart<T>(p: Promise<T>): Promise<T> {
  sending++
  let done = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const ask = async () => {
    try {
      const r = await fetch('/api/chat/pwcode/starting')
      const d = r.ok ? await r.json() as { starting?: boolean } : null
      if (!done && d) set(!!d.starting)
    } catch { /* asked again in a second */ }
    if (!done) timer = setTimeout(() => { void ask() }, STARTING_EVERY_MS)
  }
  timer = setTimeout(() => { void ask() }, STARTING_FIRST_MS)
  return p.finally(() => {
    done = true
    clearTimeout(timer)
    if (--sending === 0) set(false)
  })
}

/** The notice's words. */
export const PIKO_STARTING = 'piko is starting. Your message goes as soon as it runs; Stop ends the wait, and the message is not sent.'
