/**
 * A sync of the main library's index ended: Sync now answered, or the index
 * status shows a newer last sync (indexActivity.ts, lastSweepAt), as after
 * a timed sync. What a sync finds that is not a change of the index (a
 * folder in it held because its drive is not connected, or back again) is
 * only in the lists of libraries, so the views that show a library's state
 * read theirs again: the app's configuration (the switcher, Details,
 * Status) and Settings' list of libraries.
 */
export const INDEX_SYNCED_EVENT = 'studio:index-synced'

/** How long the news of a sync waits for another: Sync now's answer and
 *  the index status read just after it, which shows the same sync, are
 *  one reading of the lists. */
const GATHER_MS = 250
let pending: ReturnType<typeof setTimeout> | null = null

export function indexSynced(): void {
  if (typeof window === 'undefined' || pending) return
  pending = setTimeout(() => {
    pending = null
    // A test's page can be gone by now.
    if (typeof window === 'undefined') return
    window.dispatchEvent(new Event(INDEX_SYNCED_EVENT))
  }, GATHER_MS)
}

/** Calls `fn` after each sync; returns the unsubscribe. */
export function onIndexSynced(fn: () => void): () => void {
  window.addEventListener(INDEX_SYNCED_EVENT, fn)
  return () => window.removeEventListener(INDEX_SYNCED_EVENT, fn)
}
