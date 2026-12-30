/** What the last search of a library on another computer was told, where it
 *  was refused or, `partial`, left part of it out
 *  (server-go/internal/libraries/lastsearch.go). */
export interface LastSearch { at: string; reason: string; partial: boolean }

/** By library; null for one whose last search went through. */
export type LastSearches = Record<string, LastSearch | null>

const EVENT = 'studio:last-search'

/** A search's answer says it of the libraries it covered: the cards in
 *  Settings, where that page is open behind this one, follow it with no
 *  request of their own. */
export function tellLastSearch(last: LastSearches | undefined): void {
  if (last) window.dispatchEvent(new CustomEvent(EVENT, { detail: last }))
}

export function onLastSearch(fn: (last: LastSearches) => void): () => void {
  const on = (e: Event) => fn((e as CustomEvent<LastSearches>).detail)
  window.addEventListener(EVENT, on)
  return () => window.removeEventListener(EVENT, on)
}

const ANSWERED = 'studio:library-answered'

/** Libraries that answered just now: a folder listed or a file read there,
 *  or a card that turned Ready (a Check that passed). What the Library tree
 *  could not list there is read again (Explorer). */
export function tellAnswered(ids: readonly (string | null | undefined)[]): void {
  const some = ids.filter((id): id is string => !!id)
  if (some.length) window.dispatchEvent(new CustomEvent(ANSWERED, { detail: some }))
}

/** fn with the libraries that answered (tellAnswered), and those a search
 *  went through, in part or whole (tellLastSearch). */
export function onReached(fn: (ids: string[]) => void): () => void {
  const answered = (e: Event) => fn((e as CustomEvent<string[]>).detail)
  const searched = (e: Event) => {
    const last = (e as CustomEvent<LastSearches>).detail
    const ids = Object.keys(last).filter(id => last[id] === null || last[id]?.partial)
    if (ids.length) fn(ids)
  }
  window.addEventListener(ANSWERED, answered)
  window.addEventListener(EVENT, searched)
  return () => { window.removeEventListener(ANSWERED, answered); window.removeEventListener(EVENT, searched) }
}
