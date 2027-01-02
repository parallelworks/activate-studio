import { useSyncExternalStore } from 'react'

/** What the page knows of a reply that runs, by chat: when it began, and
 *  what its model was last heard to do. The Studio's own replies say it
 *  (server-go chat, modelwait.go: the stream's `model` event, and what
 *  GET .../generating has of a reply found running); a piko chat's first
 *  one by what its stream brings. Nothing is known of an outside harness. */
export interface ModelWait {
  /** When the message was sent, by this page's clock. */
  began: number
  /** asked: nothing of the answer has come. thinks, writes: what came last.
   *  again: the endpoint was too busy, and the Studio waits to ask again.
   *  none: the page lost the reply. '': not told. */
  phase: 'asked' | 'thinks' | 'writes' | 'again' | 'none' | ''
  /** The model has sent something for this reply. */
  spoke: boolean
  piko: boolean
}

const waits = new Map<string, ModelWait>()
/** When each chat's model was last asked or heard. Apart from the rest, as
 *  it moves with every word and nothing is drawn again for it. */
const heardAt = new Map<string, number>()
/** When anything last came of each chat's reply, the stream's keepalives
 *  (every 3 s) and each read of one found running too. */
const linkAt = new Map<string, number>()
const LINK_MS = 15_000
const subs = new Set<() => void>()

function set(id: string, next: ModelWait): void {
  const was = waits.get(id)
  if (was && was.phase === next.phase && was.spoke === next.spoke && was.piko === next.piko && was.began === next.began) return
  waits.set(id, next)
  for (const fn of subs) fn()
}

function drop(id: string): void {
  heardAt.delete(id)
  linkAt.delete(id)
  if (!waits.delete(id)) return
  for (const fn of subs) fn()
}

/** The replies this page streams, each by a number of its own: one that
 *  ends late leaves a later one's alone. */
let runs = 0
const own = new Map<string, number>()

/** A message was sent, and its reply begins. Returns the way to say that it
 *  ended, after which nothing is kept of it. */
export function replyBegan(id: string): () => void {
  const run = ++runs
  own.set(id, run)
  heardAt.set(id, Date.now())
  linkHeard(id)
  set(id, { began: Date.now(), phase: '', spoke: false, piko: false })
  return () => { if (own.get(id) === run) { own.delete(id); drop(id) } }
}

/** The reply's model was asked (`asked`), or sent something. */
export function modelHeard(id: string, phase: ModelWait['phase'], piko = false): void {
  const was = waits.get(id)
  if (!was) return
  heardAt.set(id, Date.now())
  set(id, { ...was, phase, spoke: was.spoke || phase === 'thinks' || phase === 'writes', piko: was.piko || piko })
}

/** What GET .../generating says of the model of a reply found running. */
export interface GeneratingModel { phase?: string; spoke?: boolean; beganMs?: number; heardMs?: number }

/** No reply runs in the chat now, unless this page just sent for one. */
export function noneRuns(id: string): void { if (!own.has(id)) drop(id) }

export function modelFound(id: string, m: GeneratingModel | undefined): void {
  if (!m || typeof m.beganMs !== 'number') return
  const now = Date.now()
  linkHeard(id)
  heardAt.set(id, now - (m.heardMs ?? 0))
  // The same start each time it is read, whatever the request took.
  const began = now - m.beganMs, was = waits.get(id)
  set(id, { began: was && Math.abs(was.began - began) < 5_000 ? was.began : began, phase: (m.phase ?? '') as ModelWait['phase'], spoke: !!m.spoke, piko: false })
}

export function linkHeard(id: string): void { linkAt.set(id, Date.now()) }

/** The Studio is heard for the chat's reply. Without that a silence may be
 *  the connection's, not the model's. */
export const linkUp = (id: string): boolean => Date.now() - (linkAt.get(id) ?? 0) < LINK_MS

export const lastHeard = (id: string): number => heardAt.get(id) ?? Date.now()

export function useModelWait(id: string | null | undefined): ModelWait | undefined {
  return useSyncExternalStore(fn => { subs.add(fn); return () => { subs.delete(fn) } }, () => (id ? waits.get(id) : undefined))
}
