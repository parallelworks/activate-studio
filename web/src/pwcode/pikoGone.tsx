import { useEffect } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import { openPikoSetup, usePikoOffer, type PikoOffer } from './pikoOffer'
import { openInstallPW } from '../components/PikoWindows'
import { STUDIO_MACHINE } from './newChatStart'
import { forgetPikoGone, offerSaysGone, usePikoGoneMark } from './pikoGoneMark'

/**
 * piko gone from this computer: pw removed by Remove piko, or by hand. The
 * server says so where it would have started piko for a chat on this
 * computer (server-go pwcode.PikoGone, flagged pikoGone), and the offer
 * says it where pw is not here (state missing, nothing installed). A piko
 * chat here then shows its own line, with Install piko where the offer has
 * it, and asks piko nothing more (no live feed to reconnect, no reads)
 * until pw is back: the offer then names it installed, and the chat goes
 * on where it was.
 */
export const PIKO_GONE = 'piko is not on this computer any more.'

/** Whether a piko chat on machine is to show piko gone. Only this
 *  computer's: a session elsewhere has its own piko. */
export function usePikoGone(machine: string): { gone: boolean; offer: PikoOffer | null } {
  const offer = usePikoOffer()
  const said = usePikoGoneMark()
  const back = !!offer?.installed && offer.state !== 'missing'
  useEffect(() => { if (back) forgetPikoGone() }, [back])
  const here = machine === STUDIO_MACHINE
  return { gone: here && !back && (said || offerSaysGone(offer)), offer }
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
