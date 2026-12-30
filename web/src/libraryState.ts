import type { LibraryGone, UserLibrary } from './api'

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

/** What the Studio knows of the viewer's libraries on other computers
 *  without asking them: what their cards would say is wrong, and those of
 *  a computer nothing has reached or tried since the Studio started. */
export interface LibrariesKnown { gone: LibraryGone[]; unasked: string[] }

const EVENT = 'studio:libraries-looked'

/** The cards were told how their libraries are: what shows the same reads
 *  what the Studio knows again. */
export const tellLibrariesLooked = (): void => { window.dispatchEvent(new Event(EVENT)) }
export function onLibrariesLooked(fn: () => void): () => void {
  window.addEventListener(EVENT, fn)
  return () => window.removeEventListener(EVENT, fn)
}
