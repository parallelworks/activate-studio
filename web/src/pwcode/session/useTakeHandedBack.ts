import type { SessionViewHandle } from '@parallelworks/ui/ai'
import { type RefObject, useEffect, useRef } from 'react'

/** Takes a message a turn failed or stopped on before the model read it back
 *  into the session view's composer as it comes back, as the terminal puts
 *  one in its box, and not only on ↑, where it is no longer drawn in the
 *  chat. */
export function useTakeHandedBack(
  view: RefObject<SessionViewHandle | null>,
  composer: { handedBack: number; handedBackShown: boolean; dropShownHandedBack: () => void },
  { shown = true, holdsImages = false, hold = false, letGo }: {
    shown?: boolean
    holdsImages?: boolean
    /** A message a stop gave back waits, not taken, while the chat is asked
     *  whether it keeps it (stoppedTurns.ts, useStopHold). */
    hold?: boolean
    /** The chat keeps it: the next take lets go of it (useKeptRecall), and
     *  only what else waits comes back. */
    letGo?: () => void
  } = {},
) {
  const latest = useRef({ composer, holdsImages, letGo })
  latest.current = { composer, holdsImages, letGo }
  const handedBack = shown ? composer.handedBack : 0
  const letting = !!letGo
  useEffect(() => {
    const current = view.current
    if (handedBack === 0 || !current || hold) return
    // A failed turn's message still drawn where it was sent stands in the
    // chat as sent: the box stays empty, and it is let go (it stays in the
    // chat and behind ↑). Only one not shown comes back into the box; what
    // else waits comes back as the count drops.
    const { composer: { handedBackShown, dropShownHandedBack } } = latest.current
    if (handedBackShown) {
      dropShownHandedBack()
      return
    }
    latest.current.letGo?.()
    void current.recall()
  }, [view, handedBack, hold, letting])
}
