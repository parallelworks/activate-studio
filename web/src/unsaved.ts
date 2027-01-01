import { useSyncExternalStore } from 'react'

/**
 * Text being edited in the Library and not saved yet. What would put it
 * away (another file, the list, another library, a rename or delete of the
 * file) goes through leaveUnsaved, which asks first. Another page of the
 * Studio does not: the Library stays as it was behind it. What leaves the
 * page itself (a restart, a reload, another address, a sign-in) asks
 * through leavePage before it starts, and a move the person did not ask
 * for waits through whenSaved.
 */
import { tellUnsaved } from './nativeShell'
import { holdUpdateForText } from './updateHold'

export interface Held {
  path: string
  /** Asks what to do with it, and runs `then` once it is saved or dropped.
   *  `stay` runs where the person keeps editing instead. With `page`, the
   *  page is about to go: a save that meets a change made elsewhere keeps
   *  editing, as `stay`, rather than going on once that is settled. */
  ask: (then: () => void, o?: { stay?: () => void; page?: boolean }) => void
}

let held: Held | null = null
const listeners = new Set<() => void>()
const told = () => { for (const fn of [...listeners]) fn() }

/** Holds h until the function returned is called. The app's window is told
 *  each time (tellUnsaved), and on Windows an update waits for it
 *  (updateHold.ts). */
export function holdUnsaved(h: Held): () => void {
  held = h
  tellUnsaved(true)
  holdUpdateForText(true)
  told()
  return () => {
    if (held !== h) return
    held = null
    tellUnsaved(false)
    holdUpdateForText(false)
    told()
  }
}

/** Runs `then` now when nothing unsaved is in the way, else asks. With
 *  `paths`, only what one of them is, or holds, is in the way. */
export function leaveUnsaved(then: () => void, paths?: string[]): void {
  const h = held
  if (!h || (paths && !paths.some(p => p === h.path || h.path.startsWith(`${p}/`)))) { then(); return }
  h.ask(then)
}

/** The event that brings the Library, with the text not saved, to the
 *  front (App): sent where the person keeps editing after leavePage asked
 *  from another page, such as Settings. */
export const SHOW_UNSAVED = 'ade-show-unsaved'

/** Before something that takes the page away (a restart, a reload, another
 *  address, a sign-in): true at once when nothing is unsaved, else asks and
 *  is true once the text is saved or discarded, false where the person
 *  keeps editing (or a save meets a change made elsewhere), who is then
 *  taken back to the text (SHOW_UNSAVED). */
export function leavePage(): Promise<boolean> {
  const h = held
  if (!h) return Promise.resolve(true)
  return new Promise(resolve => h.ask(() => resolve(true), {
    stay: () => { window.dispatchEvent(new CustomEvent(SHOW_UNSAVED)); resolve(false) },
    page: true,
  }))
}

/** Runs `fn` once nothing unsaved is in the way: now, or when the text is
 *  saved or discarded. For a move the person did not ask for, which never
 *  raises a question of its own. Returns what calls it off. A release is
 *  looked at again a moment later (a microtask) before `fn` runs: the
 *  editor lets go and holds again in one go where only the file's path
 *  changes, and the text is still there then. */
export function whenSaved(fn: () => void): () => void {
  if (!held) { fn(); return () => {} }
  let off = false, looking = false
  const check = () => {
    if (held || looking) return
    looking = true
    queueMicrotask(() => {
      looking = false
      if (off || held) return
      off = true
      listeners.delete(check)
      fn()
    })
  }
  listeners.add(check)
  return () => { off = true; listeners.delete(check) }
}

/** The file whose edit is not saved, or null. */
export function unsavedPath(): string | null { return held?.path ?? null }

function subscribe(fn: () => void): () => void {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}

/** unsavedPath, followed. */
export function useUnsavedPath(): string | null {
  return useSyncExternalStore(subscribe, unsavedPath, unsavedPath)
}

/** For the desktop window (desktop/wails, App.showStartHere): whether text
 *  being edited is not saved. A Restart or Reopen that takes a while then
 *  leaves the page where it is, with the text, and does not show its own
 *  page in its place. */
declare global { interface Window { __studioUnsaved?: () => boolean } }
if (typeof window !== 'undefined') window.__studioUnsaved = () => held !== null
