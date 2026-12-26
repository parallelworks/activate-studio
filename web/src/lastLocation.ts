/**
 * Remember where the user was, so a refresh returns them there.
 *
 * All navigation state lives in the hash (#view=, #open=, #chat=), which
 * survives a refresh in a normal tab because the address bar holds it. In
 * the platform frame it does not: refreshing the page reloads this app from
 * its bare src, the hash is gone, and the app opens on the default view.
 * The last hash is kept here and put back before React reads it.
 */

import { itemInAddress } from './itemLinks'
import { pagePerson, recordedPerson } from './keptByPerson'

const KEY = 'ade-last-hash'
/** Whose place it is: the person signed in as it was kept ('' no one). A
 *  place is not put back for anyone else (keptByPerson.ts). */
const BY = 'ade-last-hash-by'
/** The place put back as this page loaded, if one was. */
let restored: string | null = null

/**
 * Session storage, not local: a refresh keeps the tab, so the restore does
 * what it is for, while a new tab starts on the default view. Remembering
 * across tabs meant the bare URL always reopened the last file, with no way
 * to get back to the top level, and a file deleted since then reopened as
 * an error every time.
 */
function store(): Storage | null {
  try { return window.sessionStorage } catch { return null }
}

/** Record the hash the app itself navigated to. */
export function rememberHash(hash: string): void {
  try {
    const by = pagePerson()
    // Until the page knows who is signed in, the place is not said to be
    // anyone's, and is not kept over one that is.
    if (by === undefined && store()?.getItem(BY)) return
    store()?.setItem(KEY, hash || '')
    if (by === undefined) store()?.removeItem(BY)
    else store()?.setItem(BY, by)
  } catch { /* storage unavailable */ }
}

/** Forget it, when what it points at is gone, or as the person signs out. */
export function forgetHash(): void {
  try { store()?.removeItem(KEY); store()?.removeItem(BY) } catch { /* storage unavailable */ }
}

/** As /api/config says who is signed in: a place kept for someone else is
 *  forgotten, and, where it was put back as this page loaded (first), left.
 *  A visitor's place goes into the sign-in, as what they typed does. */
export function settleHashFor(person: string, first: boolean): void {
  let by: string | null = null
  try { by = store()?.getItem(BY) ?? null } catch { return }
  if (by === null || by === person) return
  if (by === '') {
    try { store()?.setItem(BY, person) } catch { /* storage unavailable */ }
    return
  }
  forgetHash()
  if (!first || restored === null || location.hash !== restored) return
  restored = null
  const from = location.href
  try {
    history.replaceState(null, '', location.pathname + location.search)
    window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL: from, newURL: location.href }))
  } catch { /* no history */ }
}

/** Must run before the first render: components read location.hash in their
 *  state initializers, and replaceState fires no event to correct them. */
export function restoreLastHash(): void {
  try {
    // A link to an item is followed, not replaced by where the tab last was.
    if (location.hash || itemInAddress(location)) return
    const last = store()?.getItem(KEY)
    if (!last || !last.startsWith('#')) return
    // Someone else has signed in on this browser since (another tab said).
    const by = store()?.getItem(BY)
    if (by && by !== recordedPerson()) { forgetHash(); return }
    history.replaceState(null, '', location.pathname + location.search + last)
    restored = last
  } catch { /* storage unavailable, or a hash we cannot restore */ }
}

export function rememberHashChanges(): void {
  // Not a link to an item: what it opened is what to come back to.
  const save = () => { if (!itemInAddress({ search: '', hash: location.hash })) rememberHash(location.hash) }
  // pushState and replaceState fire no event, so the app's own navigation is
  // caught on the way out as well as on hashchange.
  window.addEventListener('hashchange', save)
  window.addEventListener('pagehide', save)
  window.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') save() })
}
