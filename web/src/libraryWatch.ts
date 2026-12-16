import { api } from './api'
import { reloadAppConfig } from './config'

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

function librariesChanged(): void {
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
function builtNow(): void {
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

/** For tests: forget a watch left running. */
export function resetLibraryWatchForTests(): void { watching = false }
