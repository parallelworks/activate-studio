/**
 * The chat open on the Assistant page, kept so that a reload, a restart of
 * the app and an update come back to it, and to New chat where that was
 * what was open.
 *
 * A tab keeps it in session storage, as lastLocation.ts keeps the address:
 * a reload keeps the tab, as does a tab the browser puts away and loads
 * again, or brings back with the rest after a restart, while a tab or
 * window opened by hand starts with New chat and leaves the first one's
 * chat to it. The app's own window starts a new web view each time it
 * opens, with nothing of the tab before, so there, and in a Home Screen app
 * on an iPhone or iPad (one window only, started afresh when the system has
 * closed it), the chat is also kept in local storage, for the next start.
 *
 * Each is kept with the person it was open for (keptByPerson.ts), and put
 * back only for the person the browser was last signed in as, and kept for
 * them once the Studio says who the page is for.
 */
import { pagePerson, recordedPerson } from '../keptByPerson'
import { inAppWindow } from '../nativeShell'

const KEY = 'studio.chat.open'
/** A chat's id, as the page's address takes it (ChatView). */
const ID = /^[0-9a-f-]{8,}$/i

export type KeptChat = { chat: string; by: string }

function session(): Storage | null {
  try { return window.sessionStorage } catch { return null }
}
function local(): Storage | null {
  try { return window.localStorage } catch { return null }
}

/** Where the page runs in a window of its own that starts afresh: the
 *  app's, or a Home Screen app's. */
function ownWindow(): boolean {
  try { return inAppWindow() || (navigator as Navigator & { standalone?: boolean }).standalone === true } catch { return false }
}

function read(s: Storage | null): KeptChat | null {
  try {
    const v = JSON.parse(s?.getItem(KEY) ?? 'null') as Partial<KeptChat> | null
    if (!v || typeof v.chat !== 'string' || typeof v.by !== 'string') return null
    if (v.chat && !ID.test(v.chat)) return null
    return { chat: v.chat, by: v.by }
  } catch { return null }
}

/** The chat now open on the page ('' or null: New chat), kept for this tab
 *  and, in a window of its own, for its next start. */
export function keepOpenChat(id: string | null): void {
  const v = JSON.stringify({ chat: id ?? '', by: pagePerson() ?? recordedPerson() ?? '' })
  try { session()?.setItem(KEY, v) } catch { /* storage unavailable */ }
  if (ownWindow()) try { local()?.setItem(KEY, v) } catch { /* storage unavailable */ }
}

/** The address of the chat open now, as the page last kept it, for the
 *  chat page's address (App.tsx); '' for New chat. */
export function openChatHash(): string {
  const k = read(session())
  return k?.chat ? `#chat=${k.chat}` : ''
}

/** The chat this page opens on where its address names none: the one the
 *  tab had open, else, in a window of its own, the one open there last.
 *  None where that was New chat, or was kept for someone else. */
export function keptChat(): KeptChat | null {
  const k = read(session()) ?? (ownWindow() ? read(local()) : null)
  if (!k?.chat) return null
  if (k.by && k.by !== (recordedPerson() ?? '')) return null
  return k
}

/** For tests: nothing kept (test/setup.ts removes the key itself). */
export function forgetKeptChatForTests(): void {
  try { session()?.removeItem(KEY) } catch { /* none */ }
  try { local()?.removeItem(KEY) } catch { /* none */ }
}
