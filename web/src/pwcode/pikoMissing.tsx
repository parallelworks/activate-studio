import { useSyncExternalStore } from 'react'
import { Callout } from '@parallelworks/ui'
import { usePikoOffer } from './pikoOffer'
import { PikoNextStep } from '../components/PikoSetup'

/**
 * A chat whose message for piko was refused, or answered by the Studio in
 * piko's place, because piko is not installed on this computer (server-go
 * chat pikoNotInstalled: the stream's error or engine_fallback carries
 * install). At the top of the chat, where the chat view's other piko
 * notices stand (the endpoint's key notice among them, EndpointStopNotice
 * outside a session), Install piko, while the offer still says piko is
 * missing; a later reply that goes through without it takes it away.
 */
const missing = new Set<string>()
const listeners = new Set<() => void>()
const tell = () => { for (const l of [...listeners]) l() }

export function setPikoMissing(conversationId: string | null | undefined, on: boolean): void {
  if (!conversationId || missing.has(conversationId) === on) return
  if (on) missing.add(conversationId)
  else missing.delete(conversationId)
  tell()
}

function usePikoMissing(conversationId: string | null): boolean {
  return useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => !!conversationId && missing.has(conversationId))
}

/** At the top of a chat piko was refused in, or answered for, for not
 *  being here. */
export function PikoMissingNotice({ conversationId }: { conversationId: string | null }) {
  return usePikoMissing(conversationId) ? <PikoMissingLine /> : null
}

function PikoMissingLine() {
  const offer = usePikoOffer()
  if (offer?.state !== 'missing') return null
  return (
    <div className="cred-banner pwcode-notice" data-testid="piko-missing-notice">
      <Callout variant="bar" tone="warning" title="piko is not installed on this computer" action={<PikoNextStep offer={offer} />}>
        <p>Once it is installed, piko is in the menu at the top right.</p>
      </Callout>
    </div>
  )
}
