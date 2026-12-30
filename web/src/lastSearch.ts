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
