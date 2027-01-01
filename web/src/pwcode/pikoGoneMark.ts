import { useSyncExternalStore } from 'react'
import { lastPikoOffer, PIKO_OFFER_EVENT, pikoOfferReads, readPikoOfferAgain, type PikoOffer } from './pikoOffer'
import { STUDIO_MACHINE } from './newChatStart'
import type { KeptImages } from './session/useComposerImages'

/**
 * What the server said of a piko chat on this computer whose piko may be
 * gone (pikoGone.tsx), by session and by conversation: being asked, it
 * answers, or piko is gone (server-go pwcode.PikoGone, a problem or a
 * stream error with pikoGone). Only the server's word marks a chat gone,
 * and only that chat's: the account's daemon and the endpoint daemon are
 * two, and a chat whose daemon answers goes on. That pw is not found here
 * (the offer) makes the page ask once, and decides nothing.
 */
export type PikoSaid = 'asking' | 'answers' | 'gone'

const said = new Map<string, PikoSaid>()
// The offer reads made before each chat was said gone: an offer read after
// it may say pw is back, one read before may not (pikoGone.tsx).
const goneAt = new Map<string, number>()
const listeners = new Set<() => void>()
function tell(): void { for (const l of [...listeners]) l() }
function set(key: string, v: PikoSaid): boolean {
  if (said.get(key) === v) return false
  said.set(key, v)
  if (v === 'gone') goneAt.set(key, pikoOfferReads())
  else goneAt.delete(key)
  tell()
  return true
}
const ofSession = (id: string) => `s:${id}`
const ofChat = (id: string) => `c:${id}`
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

/** The pw an offer names, by its path and version; '' where none. */
const pwOf = (o: PikoOffer | null): string => (o?.installed ? `${o.installed.path}\n${o.installed.version}` : '')
// The pw an offer named as it last took chats back from gone, and one the
// server went on saying piko is gone for after that (a pw found that will
// not start: its interpreter gone, say). An offer naming that pw takes no
// chat back (pikoGone.tsx), so the two never take turns without end, until
// another pw is named, the offer may have changed (Install, Remove), the
// person asks again (a send, the chat opened again), or the page is loaded.
let backBy = ''
let doubted = ''
/** The server went on saying piko is gone where this offer names pw. */
export function pikoDoubted(o: PikoOffer | null): boolean { return !!doubted && pwOf(o) === doubted }
function trustAgain(): void {
  if (!backBy && !doubted) return
  backBy = ''
  doubted = ''
  tell()
}
if (typeof window !== 'undefined') window.addEventListener(PIKO_OFFER_EVENT, trustAgain)

/** The server said piko is gone for this session or this chat. Where the
 *  page's offer still names pw here, it is read again, once, so the chat's
 *  line offers Install piko; where that pw took chats back already, it is
 *  doubted instead. */
export function markPikoGone(at: { session?: string; conversation?: string }): void {
  const bySession = !!at.session && set(ofSession(at.session), 'gone')
  const byChat = !!at.conversation && set(ofChat(at.conversation), 'gone')
  if (!(bySession || byChat)) return
  const last = lastPikoOffer()
  if (offerSaysGone(last)) return
  const pw = pwOf(last)
  if (pw && pw === backBy) {
    if (doubted !== pw) { doubted = pw; tell() }
  } else void readPikoOfferAgain()
}

/** pw is back, as the offer of read `readAt` says (every read where left
 *  out): every chat here asks piko again, but one the server said gone
 *  after that read. */
export function forgetPikoGone(readAt = Infinity, by: PikoOffer | null = null): void {
  let changed = false
  let back = false
  for (const key of [...said.keys()]) {
    const at = goneAt.get(key)
    if (at !== undefined && at >= readAt) continue
    back ||= said.get(key) === 'gone'
    said.delete(key)
    goneAt.delete(key)
    changed = true
  }
  if (back && by) backBy = pwOf(by)
  if (changed) tell()
}

/** The offer reads made before this chat was said gone, where it was. */
export function pikoGoneAt(session: string, conversation?: string): number | undefined {
  return (conversation !== undefined ? goneAt.get(ofChat(conversation)) : undefined) ?? goneAt.get(ofSession(session))
}

// Sends from a session's view still waiting for the server's answer.
const sending = new Map<string, number>()
/**
 * Keeps the session's view while what it sent is answered: where the
 * answer is piko gone, the view puts the words (and pictures) back in its
 * box, and its draft, before the chat's line takes its place and reads the
 * draft; so a message refused is never lost, whatever comes first of the
 * refusal and the mark. Let go a task after the answer, once the box has
 * them.
 */
export function whileSending<T>(session: string, send: Promise<T>): Promise<T> {
  sending.set(session, (sending.get(session) ?? 0) + 1)
  const done = () => {
    setTimeout(() => {
      const n = (sending.get(session) ?? 1) - 1
      if (n > 0) sending.set(session, n)
      else sending.delete(session)
      tell()
    }, 0)
  }
  send.then(done, done)
  return send
}
export function usePikoSending(session: string): boolean {
  return useSyncExternalStore(subscribe, () => sending.has(session))
}

/** Pictures waiting in a session's box as piko went from this computer,
 *  and those of a message refused, by session, until its view opens again:
 *  the chat's line shows them meanwhile (pikoGone.tsx). */
export const pikoGoneImages: KeptImages = new Map()

/** What is known of a chat: gone where its session or the chat was said
 *  gone, else its session's ask. */
export function pikoSaid(session: string, conversation?: string): PikoSaid | undefined {
  if (conversation && said.get(ofChat(conversation)) === 'gone') return 'gone'
  return said.get(ofSession(session))
}

export function usePikoSaid(session: string, conversation?: string): PikoSaid | undefined {
  return useSyncExternalStore(subscribe, () => pikoSaid(session, conversation))
}

/** Whether a problem's or stream error's members say piko is gone. */
export function saysPikoGone(p: unknown): boolean {
  return !!p && typeof p === 'object' && (p as { pikoGone?: unknown }).pikoGone === true
}

/** The offer says pw is not on this computer. */
export function offerSaysGone(offer: PikoOffer | null): boolean {
  return offer?.state === 'missing' && !offer.installed
}

/** The session this computer's session read or feed is of, from its path. */
export function sessionOfPath(path: string): string | undefined {
  const m = new RegExp(`/(?:api|ws)/code/machines/${STUDIO_MACHINE}/sessions/([^/?]+)`).exec(path)
  return m ? decodeURIComponent(m[1]) : undefined
}

/**
 * Reads the session once and keeps what the server said: gone where it
 * says pikoGone, else that it answers (any other failure is the session
 * view's to show). `quiet` keeps a chat said gone as it is meanwhile (its
 * send asking again), where an ask otherwise shows the chat being asked.
 */
export async function askPiko(session: string, conversation?: string, quiet = false): Promise<PikoSaid> {
  const key = ofSession(session)
  if (said.get(key) === 'asking') return 'asking'
  if (!quiet) set(key, 'asking')
  let gone = false
  try {
    const r = await fetch(`/api/code/machines/${STUDIO_MACHINE}/sessions/${encodeURIComponent(session)}`, { headers: { Accept: 'application/json' } })
    gone = r.status === 503 && saysPikoGone(await r.json().catch(() => null))
  } catch { /* the session view says what failed */ }
  if (gone) {
    set(key, 'gone')
    return 'gone'
  }
  if (conversation && said.delete(ofChat(conversation))) { goneAt.delete(ofChat(conversation)); tell() }
  set(key, 'answers')
  return 'answers'
}

/**
 * A session's live feed on this computer closed after it had opened (one
 * that never opens asks nothing, so a feed that cannot connect is no loop).
 * Where the offer says pw is not here, the session is asked once, and the
 * chat shows itself being asked at once (in the same turn as the feed's
 * close, so no "Reconnecting" shows) until the server answers: gone, its
 * line; it answers, the session again. With the offer off or pw found,
 * nothing.
 */
export function feedClosed(path: string): void {
  const session = sessionOfPath(path)
  if (!session || !offerSaysGone(lastPikoOffer())) return
  const now = said.get(ofSession(session))
  if (now === 'asking' || now === 'gone') return
  void askPiko(session)
}
