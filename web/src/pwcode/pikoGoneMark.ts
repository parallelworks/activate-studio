import { useSyncExternalStore } from 'react'
import { readPikoOffer, type PikoOffer } from './pikoOffer'

/** That the server said piko is gone from this computer (server-go
 *  pwcode.PikoGone, a problem or stream error with pikoGone), until pw is
 *  back (pikoGone.tsx). */
let marked = false
const listeners = new Set<() => void>()
function tell(): void { for (const l of [...listeners]) l() }

export function markPikoGone(): void {
  if (marked) return
  marked = true
  tell()
}

/** pw is back: chats here ask piko again. */
export function forgetPikoGone(): void {
  if (!marked) return
  marked = false
  tell()
}

/** Whether a problem's or stream error's members say piko is gone. */
export function saysPikoGone(p: unknown): boolean {
  return !!p && typeof p === 'object' && (p as { pikoGone?: unknown }).pikoGone === true
}

export function usePikoGoneMark(): boolean {
  return useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => marked)
}

/** The offer says pw is not on this computer. */
export function offerSaysGone(offer: PikoOffer | null): boolean {
  return offer?.state === 'missing' && !offer.installed
}

/** A session's live feed on this computer closed: the offer is read once,
 *  and piko is marked gone where it says pw is not here, so the chat stops
 *  reconnecting to a piko that is not there (pw removed while it was
 *  open). With the offer off it cannot say; the next read or send does. */
export function feedClosed(): void {
  if (marked) return
  void readPikoOffer().then(o => { if (offerSaysGone(o)) markPikoGone() })
}
