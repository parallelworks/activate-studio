import { useEffect, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import { lastPikoOffer, openPikoSetup, usePikoOffer, type PikoOffer } from './pikoOffer'
import { openInstallPW } from '../components/PikoWindows'
import { STUDIO_MACHINE } from './newChatStart'
import { askPiko, forgetPikoGone, offerSaysGone, usePikoSaid } from './pikoGoneMark'

/**
 * piko gone from this computer: pw removed by Remove piko, or by hand, and
 * nothing answers for the chat. Only the server says so, for that chat
 * (server-go pwcode.PikoGone, flagged pikoGone: where nothing answered and
 * a start found pw nowhere); a piko that answers is never called gone,
 * found by the Studio or not. Where the offer says pw is not here, a chat
 * opened is asked once first (pikoGoneMark.ts), and shown meanwhile as it
 * was, without the session's live parts. A chat said gone shows its own
 * line, with Install piko where the offer has it, and asks piko nothing
 * more (no live feed to reconnect, no reads) until pw is back: the offer
 * then names it installed, and the chat goes on where it was.
 */
export const PIKO_GONE = 'piko is not on this computer any more.'

/** How a piko chat on machine shows: its session, being asked, or piko
 *  gone. Only this computer's are asked: a session elsewhere has its own
 *  piko. */
export function usePikoGone(machine: string, session: string, conversation?: string): { shows: 'session' | 'asking' | 'gone'; offer: PikoOffer | null } {
  const offer = usePikoOffer()
  const said = usePikoSaid(session, conversation)
  const here = machine === STUDIO_MACHINE
  const back = !!offer?.installed && offer.state !== 'missing'
  useEffect(() => { if (back) forgetPikoGone() }, [back])
  // Opened where the offer last said pw is not here: asked once, and shown
  // being asked until then (no session view to say "Reconnecting").
  const [ask] = useState(() => here && said === undefined && offerSaysGone(lastPikoOffer()))
  useEffect(() => { if (ask) void askPiko(session, conversation) }, [ask, session, conversation])
  if (!here || back) return { shows: 'session', offer }
  if (said === 'gone') return { shows: 'gone', offer }
  if (said === 'asking' || (said === undefined && ask)) return { shows: 'asking', offer }
  return { shows: 'session', offer }
}

/** The chat's line while piko is gone, with Install piko where the offer
 *  has it (the same dialog as everywhere; on Windows, Install pw
 *  yourself). With the offer off, the line alone. */
export function PikoGoneLine({ offer }: { offer: PikoOffer | null }) {
  const install = offer?.state === 'missing'
  return (
    <NoticeCard tone="neutral">
      <span className="piko-gone" data-testid="piko-gone">
        {PIKO_GONE}
        {install && <>{' '}<Button size="sm" variant="secondary" onClick={() => (offer?.activateOnly ? openInstallPW() : openPikoSetup())}>{offer?.activateOnly ? 'Install pw yourself' : 'Install piko'}</Button></>}
      </span>
    </NoticeCard>
  )
}
