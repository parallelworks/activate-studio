import { AUTO_REQUEST } from './ownRequest'

/** Reads of the same address under way at once share one request and its
 *  answer. Many parts of the page ask for the counts, the labels and the
 *  configuration as they mount; each asking for itself takes more of the
 *  few connections a browser opens to a Studio at a plain http address,
 *  and what the page shows waits behind them.
 *
 *  Nothing is kept past the request under way: the next read once it is
 *  answered is a request of its own. A read asked after one of the events
 *  below (a change the page made or was told of) does not join one begun
 *  before it. Nor does one asked more than JOIN_MS after the read under
 *  way began, so a request that never ends holds up only those asked with
 *  it. */
const JOIN_MS = 5_000
const underway = new Map<string, { p: Promise<unknown>; at: number }>()

export function sharedRead<T>(key: string, read: () => Promise<T>): Promise<T> {
  const had = underway.get(key)
  if (had && Date.now() - had.at < JOIN_MS) return (had.p as Promise<T>).then(copy)
  const p = read()
  const entry = { p, at: Date.now() }
  underway.set(key, entry)
  const done = () => { if (underway.get(key) === entry) underway.delete(key) }
  p.then(done, done)
  return p.then(copy)
}

/** The reads that many parts ask for as they mount (the counts and the
 *  labels; the configuration is config.ts's). */
const SHARED_ROUTES = new Set(['/api/kb/stats', '/api/tags'])
export const sharesReads = (path: string): boolean => SHARED_ROUTES.has(path.split('?')[0])

/** An answer as it came, for api.ts and live.ts alike. */
export interface Answer { status: number; ok: boolean; text: string }
export function readAnswer(path: string): Promise<Answer> {
  return sharedRead(path, async () => {
    // The counts and the labels, read as parts mount: never a person's act.
    const res = await fetch(path, { headers: AUTO_REQUEST })
    return { status: res.status, ok: res.ok, text: await res.text() }
  })
}

/** Lets go of every read under way: the next asks again. */
export function forgetSharedReads(): void { underway.clear() }

// Each caller has its own copy, so one that changes what it got does not
// change another's.
const copy = <T>(v: T): T => (v !== null && typeof v === 'object' ? structuredClone(v) : v)

// What a change says to read again. These listeners are added as the
// module loads, before any part's, so the first part to read again after
// the event starts a request and the others join it.
const CHANGE_EVENTS = ['ade-kb-changed', 'ade-tags-changed', 'ade:config-changed', 'ade:model-access-changed']
if (typeof window !== 'undefined') for (const e of CHANGE_EVENTS) window.addEventListener(e, forgetSharedReads)
