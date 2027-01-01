/**
 * The getting-started checklist: each person's four first steps, which the
 * server finds done from what it keeps (GET /api/me/getting-started,
 * server-go/internal/gettingstarted). Whether the card is open, folded to
 * one line or closed is the person's own, kept in this browser.
 */
import type { PublicLibrary } from './api'

export type StepId = 'signin' | 'data' | 'index' | 'pwcode'
export type StepState = 'done' | 'todo' | 'unavailable'

export interface ChecklistStep {
  id: StepId
  state: StepState
  /** Why it cannot apply here, or what it waits for. */
  why?: string
  /** Not needed to finish (signing in with ACTIVATE on a Studio of one). */
  optional?: boolean
  at?: string
}

export interface Checklist {
  /** A Studio of one, with the short form. */
  single: boolean
  steps: ChecklistStep[]
  /** Every step that counts is done or cannot apply here. */
  finished: boolean
}

export async function fetchChecklist(): Promise<Checklist | null> {
  const r = await fetch('/api/me/getting-started', { cache: 'no-store' })
  if (!r.ok) return null
  const c = await r.json() as Checklist
  return Array.isArray(c?.steps) ? c : null
}

/** How many steps that count are done, of how many. Optional steps count
 *  only once done; those that cannot apply here never count. */
export function progress(c: Checklist): { done: number; of: number } {
  let done = 0
  let of = 0
  for (const s of c.steps) {
    if (s.state === 'unavailable' || (s.optional && s.state !== 'done')) continue
    of++
    if (s.state === 'done') done++
  }
  return { done, of }
}

/** The card's count, with the steps it leaves out named beside it, so a
 *  list of four rows never reads as "of 3" alone: "1 of 3 done, 1 optional". */
export function progressText(c: Checklist): string {
  const { done, of } = progress(c)
  const optional = c.steps.filter(s => s.optional && s.state !== 'done' && s.state !== 'unavailable').length
  const unavailable = c.steps.filter(s => s.state === 'unavailable').length
  return [`${done} of ${of} done`, optional ? `${optional} optional` : '', unavailable ? `${unavailable} not available here` : '']
    .filter(Boolean).join(', ')
}

/** open: the steps show; folded: one line; closed: gone until Help brings
 *  it back. */
export type Shown = 'open' | 'folded' | 'closed'

const shownKey = (user: string) => `ade-getting-started:${user}`

/** On a phone or in a low window the card starts as its one line, so the
 *  page keeps its room; opened there, it stays open. */
const SMALL = '(max-width: 639.98px), (max-height: 639.98px)'

export function shownFor(user: string): Shown {
  let v: string | null = null
  try { v = localStorage.getItem(shownKey(user)) } catch { /* as if never set */ }
  if (v === 'folded' || v === 'closed' || v === 'open') return v
  try { return window.matchMedia?.(SMALL).matches ? 'folded' : 'open' } catch { return 'open' }
}

export function setShownFor(user: string, s: Shown): void {
  try {
    localStorage.setItem(shownKey(user), s)
  } catch { /* kept for this page only */ }
  window.dispatchEvent(new CustomEvent(SHOWN_EVENT, { detail: { user, shown: s } }))
}

/** The card's state changed, from the card or from Help. */
export const SHOWN_EVENT = 'ade:getting-started-shown'

/** What another page asks the Library to open: its Add files panel, or Add
 *  a library. The Library page is always mounted, so it hears it at once. */
export type LibraryAction = 'add-files' | 'add-library'
export const LIBRARY_ACTION_EVENT = 'ade:library-action'

export function requestLibraryAction(action: LibraryAction): void {
  window.dispatchEvent(new CustomEvent(LIBRARY_ACTION_EVENT, { detail: action }))
}

/** The library files are added to from the checklist: the person's own
 *  (My library) where they have one, else the main library where they may
 *  add to it, else the first other library they may write. */
export function libraryForFiles(libs: readonly PublicLibrary[]): PublicLibrary | null {
  return libs.find(l => l.space && l.writable)
    ?? libs.find(l => l.primary && (l.writable || l.addOnly))
    ?? libs.find(l => l.writable && !l.fromBucket)
    ?? null
}

/** The library a pw code chat from the checklist starts in: the person's
 *  own (My library), else another of theirs on a cluster; on a Studio of
 *  one, the main library, which is theirs. Null for a chat with no library
 *  chosen. */
export function libraryForChat(libs: readonly PublicLibrary[], single: boolean): PublicLibrary | null {
  return libs.find(l => l.space)
    ?? libs.find(l => l.mine && !l.fromBucket)
    ?? (single ? libs.find(l => l.primary) ?? null : null)
}
