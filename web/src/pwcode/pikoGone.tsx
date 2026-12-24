import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import { lastPikoOffer, openPikoSetup, PIKO_SETUP_CLOSED_EVENT, pikoOfferReadAt, usePikoOffer, type PikoOffer } from './pikoOffer'
import { openInstallPW } from '../components/PikoWindows'
import { STUDIO_MACHINE } from './newChatStart'
import { askPiko, forgetPikoGone, offerSaysGone, pikoDoubted, pikoGoneAt, pikoGoneImages, pikoSaid, usePikoSaid, usePikoSending } from './pikoGoneMark'
import type { ComposerImage, SavedImage } from './session/useComposerImages'
import { accountsHref } from '../accounts'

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
  const sending = usePikoSending(session)
  const here = machine === STUDIO_MACHINE
  // pw is back where an offer read after the server said piko is gone
  // names it installed: the server's word wins over an offer read before.
  const readAt = pikoOfferReadAt(offer)
  const goneAt = said === 'gone' ? pikoGoneAt(session, conversation) : undefined
  // A pw.exe the Studio does not run until it is chosen (Windows) is not
  // piko back, nor a pw the server went on saying gone for (pikoDoubted).
  const back = !!offer?.installed && !offer.notUsed && offer.state !== 'missing' && (goneAt === undefined || readAt > goneAt) && !pikoDoubted(offer)
  useEffect(() => { if (back) forgetPikoGone(readAt, offer) }, [back, readAt]) // eslint-disable-line react-hooks/exhaustive-deps
  // Opened again where it was said gone with that pw doubted: asked once.
  useEffect(() => { if (here && pikoSaid(session, conversation) === 'gone' && pikoDoubted(lastPikoOffer())) void askPiko(session, conversation, true) }, []) // eslint-disable-line react-hooks/exhaustive-deps
  // Opened where the offer last said pw is not here: asked once, and shown
  // being asked until then (no session view to say "Reconnecting").
  const [ask] = useState(() => here && said === undefined && offerSaysGone(lastPikoOffer()))
  useEffect(() => { if (ask) void askPiko(session, conversation) }, [ask, session, conversation])
  // In view as the offer turns to pw not here (Remove piko in Settings, its
  // feed closed while the offer still named pw): asked once.
  const offerGone = here && offerSaysGone(offer)
  const wasGone = useRef(offerSaysGone(lastPikoOffer()))
  useEffect(() => {
    if (!offer) return
    const turned = offerGone && !wasGone.current
    wasGone.current = offerGone
    const now = pikoSaid(session, conversation)
    if (turned && now !== 'gone' && now !== 'asking') void askPiko(session, conversation)
  }, [offer, offerGone, session, conversation])
  // A send still answered keeps the session's view, which puts back in its
  // box what is refused (pikoGoneMark.ts whileSending).
  if (!here || back || sending) return { shows: 'session', offer }
  if (said === 'gone') return { shows: 'gone', offer }
  if (said === 'asking' || (said === undefined && ask)) return { shows: 'asking', offer }
  return { shows: 'session', offer }
}

/** The pictures kept for a session's box while piko is gone
 *  (pikoGoneImages), drawn as its composer draws them; one taken out is
 *  not kept. They go back in the session's box once piko is. */
export function useKeptWhileGone(session: string): { images: ComposerImage[]; remove: (key: string) => void } {
  const [saved, setSaved] = useState<SavedImage[]>([])
  useEffect(() => {
    let live = true
    void pikoGoneImages.get(session)?.then(s => { if (live) setSaved(s) })
    return () => { live = false }
  }, [session])
  const images = useMemo(() => saved.map(({ ref, preview }) => ({ key: ref.placeholder, placeholder: ref.placeholder, previewUrl: `data:${preview.mime};base64,${preview.data}`, mime: preview.mime, saved: true })), [saved])
  const remove = useCallback((key: string) => {
    const left = saved.filter(s => s.ref.placeholder !== key)
    setSaved(left)
    if (left.length > 0) pikoGoneImages.set(session, Promise.resolve(left))
    else pikoGoneImages.delete(session)
  }, [saved, session])
  return { images, remove }
}

/** The chat's line while piko is gone, with Install piko where the offer
 *  has it (the same dialog as everywhere; on Windows, Install pw
 *  yourself). With the offer off, the line alone. */
export function PikoGoneLine({ offer, session, conversation }: { offer: PikoOffer | null; session?: string; conversation?: string }) {
  const install = offer?.state === 'missing'
  // A pw.exe the Studio does not run until it is chosen (Windows): chosen
  // where Settings, piko chooses it.
  const choose = !install && !!offer?.activateOnly && !!offer.notUsed && !!offer.installed
  return (
    <NoticeCard tone="neutral">
      <span className="piko-gone" data-testid="piko-gone">
        {PIKO_GONE}
        {choose && <>{' '}<Button size="sm" variant="secondary" onClick={() => { location.hash = accountsHref('activate') }}>Choose it in Settings</Button></>}
        {install && <>{' '}<Button size="sm" variant="secondary" onClick={e => (offer?.activateOnly ? openInstallPW() : installFrom({ session, conversation }))}>{offer?.activateOnly ? 'Install pw yourself' : 'Install piko'}</Button></>}
      </span>
    </NoticeCard>
  )
}

/** Opens the install dialog from a chat's line: as it closes, the chat's
 *  box has the focus again (the session's own once piko is back, as the
 *  dialog says what was typed is still there), where nothing else on the
 *  page took it. */
function installFrom(chat: { session?: string; conversation?: string }) {
  if (chat.session || chat.conversation) window.addEventListener(PIKO_SETUP_CLOSED_EVENT, () => focusBoxOf(chat), { once: true })
  openPikoSetup()
}
// The chat's view may be drawn anew meanwhile (the session's own once piko
// is back, or another session's where the chat moved to piko's endpoint),
// so its box is looked for by chat, else by session, for a few seconds.
function focusBoxOf(chat: { session?: string; conversation?: string }, tries = 100) {
  setTimeout(() => {
    const now = document.activeElement
    // Still in the dialog as it goes: looked at again a moment later.
    const closing = !!now?.closest('[data-testid="piko-setup-dialog"]')
    if (now && now !== document.body && now.isConnected && !closing) return
    const views = [...document.querySelectorAll<HTMLElement>('.pwcode-session')]
    const view = views.find(e => !!chat.conversation && e.dataset.conversation === chat.conversation) ?? views.find(e => !!chat.session && e.dataset.session === chat.session)
    const box = view?.querySelector<HTMLTextAreaElement>('textarea:not([disabled])')
    if (box && !closing) box.focus()
    else if (tries > 0) focusBoxOf(chat, tries - 1)
  }, 50)
}
