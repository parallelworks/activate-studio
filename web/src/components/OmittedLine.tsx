import { Fragment } from 'react'

/** A library a search or a query left out, or searched only in part, and
 *  why (server/src/omissions.ts). */
export interface Omission {
  id: string
  label: string
  reason: string
  /** Searched in part (by name, say, but not its words). */
  partial: boolean
  /** Stopped at the search time limit (Settings, Indexing, Sync and search). */
  timeLimit?: boolean
  /** Only folders of its index that its account may not open, which on a
   *  large shared disk is as it should be: said without a warning's color. */
  quiet?: boolean
}

/** A time of today, or with its date. */
function whenText(d: Date): string {
  const time = { hour: 'numeric', minute: '2-digit' } as const
  return d.toDateString() === new Date().toDateString()
    ? d.toLocaleTimeString(undefined, time)
    : d.toLocaleString(undefined, { month: 'short', day: 'numeric', ...time })
}

/** Where the search time limit is set. */
export const TIME_LIMIT_SETTING = '#view=settings:sync-search'

/** The key Settings, Indexing, Libraries reads to bring a library's row into view. */
export const FOCUS_LIBRARY_KEY = 'studio.focusLibrary'

/** The event a mounted Settings, Indexing, Libraries listens for. */
export const FOCUS_LIBRARY_EVENT = 'studio:focus-library'

/** Opens Settings, Indexing, Libraries at a library's row: one that mounts reads the
 *  key, one already mounted (Settings opened before) hears the event. */
export function openLibraryRow(id: string): void {
  try { sessionStorage.setItem(FOCUS_LIBRARY_KEY, id) } catch { /* the row is not brought into view */ }
  location.hash = '#view=settings:libraries'
  window.dispatchEvent(new CustomEvent(FOCUS_LIBRARY_EVENT, { detail: id }))
}

/**
 * One line under the results naming every library a search or a query
 * left out, or searched only in part, with the reason; each name opens the
 * library's row in Settings, Indexing, Libraries. A library stopped at the
 * search time limit adds a button to that setting. Nothing when nothing was
 * left out. An earlier search's line, met again, says when that was (`at`).
 * Where all it says is `quiet`, it has no warning's color.
 */
export function OmittedLine({ omitted, what = 'search', at }: { omitted?: Omission[] | null; what?: 'search' | 'query'; at?: Date | null }) {
  if (!omitted?.length) return null
  const out = omitted.filter(o => !o.partial)
  const part = omitted.filter(o => o.partial)
  const list = (os: Omission[]) => os.map((o, i) => (
    <Fragment key={o.id}>
      {i > 0 && '; '}
      {/* A button: the app takes clicks on #view= links before a handler here would run. */}
      <button type="button" className="omitted-lib" title="Open in Settings, Indexing, Libraries" onClick={() => openLibraryRow(o.id)}>{o.label}</button> ({o.reason})
    </Fragment>
  ))
  return (
    <p className={omitted.every(o => o.quiet) ? 'omitted-line quiet' : 'omitted-line'} role="status">
      {at && <>Last search, {whenText(at)}: </>}
      {out.length > 0 && <span>Left out: {list(out)}.</span>}
      {out.length > 0 && part.length > 0 && ' '}
      {part.length > 0 && <span>{what === 'query' ? 'Answered in part' : 'Searched in part'}: {list(part)}.</span>}
      {omitted.some(o => o.timeLimit) && <>
        {' '}
        <button type="button" className="omitted-lib" title="Settings, Indexing, Sync and search" onClick={() => { location.hash = TIME_LIMIT_SETTING }}>Change the search time limit</button>
      </>}
    </p>
  )
}
