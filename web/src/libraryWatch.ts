import { api } from './api'
import { knownLibraries, readLibraries, reloadAppConfig } from './config'
import { watch } from './live'

/**
 * After a library is added, the page's library list (the app config, which
 * the Library switcher, Search and Query read) is read again each time one
 * finishes building, and once more when none is building, wherever the
 * library was added from. Settings, Libraries does this while it is open;
 * a library added from the Library page's dialog was otherwise missing from
 * the switcher until the app restarted.
 */
const building = (state: string | undefined) => state === 'building' || state === 'updating'

/** Sent on window when a library was added, or one that was building is
 *  ready: lists of libraries that stay mounted while hidden (Settings,
 *  Indexing, Libraries and Feature previews, the Library's tree) read
 *  theirs again. Without it a library added from the Library page was
 *  missing from them until the app restarted. */
export const LIBRARIES_CHANGED_EVENT = 'studio:libraries-changed'

export function librariesChanged(): void {
  window.dispatchEvent(new Event(LIBRARIES_CHANGED_EVENT))
}

/** Calls `fn` on each LIBRARIES_CHANGED_EVENT; returns the unsubscribe. */
export function onLibrariesChanged(fn: () => void): () => void {
  window.addEventListener(LIBRARIES_CHANGED_EVENT, fn)
  return () => window.removeEventListener(LIBRARIES_CHANGED_EVENT, fn)
}

let watching = false

/** A library finished building: the page's list is read again, the lists
 *  of libraries read theirs, and the views that read an index (the
 *  Library's tree, whose All libraries folders leave out a library until
 *  its index is built) read it again. */
export function builtNow(): void {
  reloadAppConfig()
  librariesChanged()
  window.dispatchEvent(new Event('ade-kb-changed'))
}

export function reloadWhenLibrariesBuilt(opts: { everyMs?: number; forMs?: number } = {}): void {
  librariesChanged()
  if (watching) return
  watching = true
  const every = opts.everyMs ?? 3000
  const until = Date.now() + (opts.forMs ?? 60 * 60 * 1000)
  let ready: Set<string> | null = null
  // The last answer of each list: one that fails this time is taken as it
  // last was, never as empty, which would read as nothing building and end
  // the watch before the library is ready.
  let lastUser: Awaited<ReturnType<typeof api.userLibraries>>['libraries'] | null = null
  let lastHere: Awaited<ReturnType<typeof api.libraries>>['libraries'] | null = null
  const tick = async () => {
    const [gotUser, gotHere] = await Promise.all([
      api.userLibraries().then(r => r.libraries ?? [], () => null),
      api.libraries().then(r => r.libraries ?? [], () => null),
    ])
    const user = (lastUser = gotUser ?? lastUser)
    const here = (lastHere = gotHere ?? lastHere)
    // Until both lists have answered once, nothing is concluded.
    if (user && here) {
      const now = new Set([
        ...(user ?? []).filter(l => l.state === 'ready').map(l => l.id),
        ...(here ?? []).filter(l => l.build && !building(l.build.state) && l.caps.index).map(l => l.id),
      ])
      if (ready && [...now].some(id => !ready!.has(id))) builtNow()
      ready = now
      const pending = (user ?? []).some(l => building(l.state)) || (here ?? []).some(l => !!l.build && building(l.build.state))
      // Once more when none is building: a build that ended before the
      // first look was never seen to.
      if (!pending) { watching = false; builtNow(); return }
    }
    if (Date.now() > until) { watching = false; return }
    setTimeout(() => void tick(), every)
  }
  void tick()
}

/** A library was added, from wherever: the page's list is read now, and
 *  again as it finishes building, when it joins the switcher, the Library's
 *  tree, Search and Query. */
export function libraryAdded(): void {
  reloadAppConfig()
  reloadWhenLibrariesBuilt()
}

// What two readings of the libraries are compared on: all of each
// library, but what only one of the two lists carries (the listing's
// build, with its counts and times, and its folders; the configuration's
// download and export choices), and empty values.
const NOT_COMPARED = new Set(['build', 'indexRoot', 'sourceRoot', 'readThrough', 'fullDownload', 'fullExport'])

function settled(v: unknown, top: boolean): unknown {
  if (Array.isArray(v)) return v.map(x => settled(x, false))
  if (!v || typeof v !== 'object') return v
  const o = v as Record<string, unknown>
  return Object.fromEntries(Object.keys(o).sort()
    .filter(k => o[k] != null && !(top && NOT_COMPARED.has(k)))
    .map(k => [k, settled(o[k], false)]))
}

/** The libraries as compared: each library by id, in id order. */
export function librariesKey(list: readonly unknown[] | undefined | null): string {
  if (!list) return 'null'
  const one = (l: unknown) => settled(l, true) as { id?: string }
  return JSON.stringify(list.map(one).sort((a, b) => String(a.id).localeCompare(String(b.id))))
}

// For each place the libraries are read from, what was last told from
// there: a list that stays unlike what the page shows (a library one list
// has and the other not) is told once, not at every reading.
const told = new Map<string, string>()

/** A list of the libraries just read; `from` names where from. Where it is
 *  not what the page shows, the page reads its configuration again and
 *  every list of libraries reads its own, as after a change made here: a
 *  folder that went away or came back, an Access changed in another tab.
 *  Where it is the same, or differs only in what moves on its own (a
 *  count, a time), nothing happens. Says whether it told. */
export function librariesRead(from: string, list: readonly unknown[] | undefined): boolean {
  const shown = knownLibraries()
  // Before the page has read its configuration there is nothing to follow.
  if (!list || !shown) return false
  const now = librariesKey(list)
  if (now === librariesKey(shown)) { told.delete(from); return false }
  if (told.get(from) === now) return false
  told.set(from, now)
  reloadAppConfig()
  librariesChanged()
  return true
}

/** How often the listing is read while the page shows: the Status panel's
 *  own reading of it, which this shares while the panel is open. */
export const LISTING_EVERY_MS = 60_000

/** The page follows the libraries as they change outside it: the listing
 *  every minute while the page shows (live.ts: one reading for every part
 *  that follows it, the Status panel's included, and none while hidden),
 *  and once as it comes back to the front. Returns the stop. */
export function followLibraries(): () => void {
  const w = watch<{ libraries?: unknown[] }>('/api/libraries', LISTING_EVERY_MS, d => { librariesRead('listing', d?.libraries) }, undefined, true)
  const back = followLibrariesOnReturn()
  return () => { w.stop(); back() }
}

/** Another tab or window of the Studio may change the libraries (add or
 *  remove one, or change its Access) while this one is away, and nothing
 *  here would show it until something was clicked. As the page comes back
 *  to the front (shown again, or its window focused after another had it),
 *  it reads the libraries once; where they are not what the page shows, it
 *  reads them again as after a change made here. Nothing is read while it
 *  is away or between, and nothing more where they are the same. Returns
 *  the stop. */
export function followLibrariesOnReturn(): () => void {
  let away = false
  let looking = false
  const leave = () => { away = true }
  const back = () => {
    if (!away || looking || document.visibilityState === 'hidden') return
    away = false
    looking = true
    readLibraries()
      .then(now => { librariesRead('config', now) }, () => {})
      .finally(() => { looking = false })
  }
  const onVisibility = () => (document.visibilityState === 'hidden' ? leave() : back())
  document.addEventListener('visibilitychange', onVisibility)
  window.addEventListener('blur', leave)
  window.addEventListener('focus', back)
  return () => {
    document.removeEventListener('visibilitychange', onVisibility)
    window.removeEventListener('blur', leave)
    window.removeEventListener('focus', back)
  }
}

/** For tests: forget a watch left running. */
export function resetLibraryWatchForTests(): void { watching = false; told.clear() }
