import { useSyncExternalStore } from 'react'
import { lastPikoOffer, type PikoOffer } from './pikoOffer'
import { STUDIO_MACHINE } from './newChatStart'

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
const listeners = new Set<() => void>()
function tell(): void { for (const l of [...listeners]) l() }
function set(key: string, v: PikoSaid): void {
  if (said.get(key) === v) return
  said.set(key, v)
  tell()
}
const ofSession = (id: string) => `s:${id}`
const ofChat = (id: string) => `c:${id}`

/** The server said piko is gone for this session or this chat. */
export function markPikoGone(at: { session?: string; conversation?: string }): void {
  if (at.session) set(ofSession(at.session), 'gone')
  if (at.conversation) set(ofChat(at.conversation), 'gone')
}

/** pw is back: every chat here asks piko again. */
export function forgetPikoGone(): void {
  if (!said.size) return
  said.clear()
  tell()
}

/** What is known of a chat: gone where its session or the chat was said
 *  gone, else its session's ask. */
export function pikoSaid(session: string, conversation?: string): PikoSaid | undefined {
  if (conversation && said.get(ofChat(conversation)) === 'gone') return 'gone'
  return said.get(ofSession(session))
}

export function usePikoSaid(session: string, conversation?: string): PikoSaid | undefined {
  return useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => pikoSaid(session, conversation))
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
  if (conversation) said.delete(ofChat(conversation))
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
