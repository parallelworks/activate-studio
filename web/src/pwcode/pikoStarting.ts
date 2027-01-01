import { useEffect, useSyncExternalStore } from 'react'

/**
 * Whether this computer's piko is being started for what the page sends.
 * Where its daemon is not running, the server starts it and holds a
 * message, or a picture attached for one, until it answers, up to a bound
 * (server-go chat/pwcodesendstart.go). While a send or an upload takes
 * longer than a moment, the page asks the server whether it is starting
 * piko for that session, once a second until it ends, so the session's
 * view can say so meanwhile, with Do not send, which ends the wait
 * (endWait). Another chat's view is not told.
 */
const startingNow = new Set<string>()
const listeners = new Set<() => void>()
const keyOf = (machine: string, session: string) => `${machine}/${session}`
function set(key: string, v: boolean): void {
  if (startingNow.has(key) === v) return
  if (v) startingNow.add(key)
  else startingNow.delete(key)
  for (const l of listeners) l()
}
function subscribe(l: () => void): () => void {
  listeners.add(l)
  return () => { listeners.delete(l) }
}

/** Whether a send to the session waits for piko to start, for its view to
 *  show. */
export function usePikoStarting(machine: string, session: string): boolean {
  const key = keyOf(machine, session)
  return useSyncExternalStore(subscribe, () => startingNow.has(key), () => false)
}

/** How long a send runs before the page asks, and how often after. */
export const STARTING_FIRST_MS = 800
export const STARTING_EVERY_MS = 1000

// One asking per session for all that wait there: active counts them,
// round tells an ask from an earlier round apart.
interface Asking { active: number, round: number, timer?: ReturnType<typeof setTimeout> }
const asking = new Map<string, Asking>()
async function ask(machine: string, session: string, a: Asking, r: number): Promise<void> {
  const key = keyOf(machine, session)
  try {
    const res = await fetch(`/api/chat/pwcode/starting?${new URLSearchParams({ machine, session })}`)
    const d = res.ok ? await res.json() as { starting?: boolean } : null
    if (r === a.round && a.active > 0 && d) set(key, !!d.starting)
  } catch { /* asked again in a second */ }
  if (r === a.round && a.active > 0) a.timer = setTimeout(() => { void ask(machine, session, a, r) }, STARTING_EVERY_MS)
}
function begin(machine: string, session: string): void {
  const key = keyOf(machine, session)
  let a = asking.get(key)
  if (!a) asking.set(key, a = { active: 0, round: 0 })
  if (a.active++ > 0) return
  const r = ++a.round
  const now = a
  now.timer = setTimeout(() => { void ask(machine, session, now, r) }, STARTING_FIRST_MS)
}
function end(machine: string, session: string): void {
  const key = keyOf(machine, session)
  const a = asking.get(key)
  if (!a || --a.active > 0) return
  a.round++
  clearTimeout(a.timer)
  asking.delete(key)
  set(key, false)
}

/** watchStart is p, a send to the session on this computer's piko, asking
 *  meanwhile whether piko is being started for it. */
export function watchStart<T>(machine: string, session: string, p: Promise<T>): Promise<T> {
  begin(machine, session)
  return p.finally(() => end(machine, session))
}

/** Asks the same while busy holds (a picture being saved with the
 *  session, which also waits for piko to start). */
export function usePikoStartingWhile(machine: string, session: string, busy: boolean): void {
  useEffect(() => {
    if (!busy) return
    begin(machine, session)
    return () => end(machine, session)
  }, [machine, session, busy])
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

// The server's words for a message not sent as piko was not running
// (server-go chat, pwcodesendstart.go): each speaks of that message alone.
const NOT_RUNNING = [
  /^Not sent: the wait for piko to start was ended\.$/,
  /^piko did not start within \S+, so this was not sent\./,
  /^piko did not start on this computer, so this was not sent\./,
  /^piko started and stopped again before it took this message, so it was not sent\.$/,
]

/** Whether a notice says a message was not sent as piko was not running:
 *  once a later message goes, it says nothing true any more. */
export function notSentAsNotRunning(text: unknown): boolean {
  return typeof text === 'string' && NOT_RUNNING.some(r => r.test(text))
}

// The server's words for piko not answering (server-go chat, pwcodereach.go
// notAnswering), here, for a viewer of a shared Studio, or on another machine.
const NOT_ANSWERING = [
  /^piko on this computer is not answering now\./,
  /^piko does not answer for you on this Studio's machine now\./,
  /^piko on \S+ does not answer for you now\./,
]

/** Whether a notice says piko does not answer now: once it answers (a
 *  message taken, a turn ended, the session drawn again), it is not so. */
export function saysNotAnswering(text: unknown): boolean {
  return typeof text === 'string' && NOT_ANSWERING.some(r => r.test(text))
}
