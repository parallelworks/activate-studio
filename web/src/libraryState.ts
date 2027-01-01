import type { LibraryGone, SettingsLibrary, UserLibrary } from './api'
import type { LastSearches } from './lastSearch'

/**
 * What is wrong with a library on another computer, in the words of its
 * card in Settings. The status panel shows the same, from what the Studio
 * already knows (GET /api/user-libraries/known), so neither says a library
 * is well where the other does not.
 */
export function lostText(g: LibraryGone): string {
  return g.unreached === 'sign-in' ? 'Sign-in refused' : g.unreached ? 'Not reachable'
    : g.folderGone ? 'Folder gone' : g.indexGone ? 'Index gone' : 'Cannot be read'
}

/** Its last search got nothing from it: it is not Ready, whatever its last
 *  Check said. */
export const LAST_SEARCH_FAILED = 'Last search failed'
export const lastSearchFailed = (l: Pick<UserLibrary, 'lastSearch'>): boolean => !!l.lastSearch && !l.lastSearch.partial

/** What is wrong with a library the Studio builds here (a folder's, a
 *  copy's, a bucket's), in its card's words and colour; null where nothing
 *  is, and while it is built. `usable`: its files are here and searched as
 *  they were, so it is no library that cannot be used. */
export interface BuiltWrong { tone: 'error' | 'warning'; text: string; usable: boolean }
export function builtWrong(l: BuiltHere): BuiltWrong | null {
  const { build: b, copyOf: c, bucket: k } = l
  if (!b || b.state === 'building' || b.state === 'updating') return null
  const kept = (text: string): BuiltWrong => ({ tone: 'warning', text, usable: true })
  if (b.state === 'failed') return { tone: 'error', text: 'Failed', usable: false }
  if (!l.caps.index) return k?.waits ? null : { tone: 'error', text: 'Index not found', usable: false }
  if (k) return k.error && !k.waits ? kept('Ready; the last listing failed') : null
  if (c?.error || b.error) return kept('Ready; the last pass failed')
  return c?.sourceEmpty ? kept('Location folder empty') : null
}
/** What builtWrong reads of a library, which /api/libraries has. */
export type BuiltHere = Pick<SettingsLibrary, 'caps' | 'build' | 'copyOf' | 'bucket'>

/** What the Studio knows of the viewer's libraries on other computers
 *  without asking them: what their cards would say is wrong, those nothing
 *  has looked at since the Studio started, those whose Check is
 *  under way, pressed on any page, and what the last search of each came
 *  to. */
export interface LibrariesKnown { gone: LibraryGone[]; unasked: string[]; checking?: string[]; lastSearch?: LastSearches }

const EVENT = 'studio:libraries-looked'

/** The cards were told how their libraries are: what shows the same reads
 *  what the Studio knows again. */
export const tellLibrariesLooked = (): void => { window.dispatchEvent(new Event(EVENT)) }
export function onLibrariesLooked(fn: () => void): () => void {
  window.addEventListener(EVENT, fn)
  return () => window.removeEventListener(EVENT, fn)
}
