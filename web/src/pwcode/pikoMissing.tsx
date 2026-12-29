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
// By chat: whether its message was refused (Retry sends it once piko is
// installed), else the Studio answered in piko's place.
const missing = new Map<string, boolean>()
const listeners = new Set<() => void>()
const tell = () => { for (const l of [...listeners]) l() }

/** refused: the chat's message was refused for it (a stream error, or a
 *  message read back so), where the Studio did not answer in piko's place. */
export function setPikoMissing(conversationId: string | null | undefined, on: boolean, refused = false): void {
  if (!conversationId || (on ? missing.get(conversationId) === refused : !missing.has(conversationId))) return
  if (on) missing.set(conversationId, refused)
  else missing.delete(conversationId)
  tell()
}

function usePikoMissing(conversationId: string | null): boolean | undefined {
  return useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => (conversationId ? missing.get(conversationId) : undefined))
}

/** At the top of a chat piko was refused in, or answered for, for not
 *  being here. */
export function PikoMissingNotice({ conversationId }: { conversationId: string | null }) {
  const refused = usePikoMissing(conversationId)
  return refused === undefined ? null : <PikoMissingLine refused={refused} />
}

function PikoMissingLine({ refused }: { refused: boolean }) {
  const offer = usePikoOffer()
  if (offer?.state !== 'missing') return null
  return (
    <div className="cred-banner pwcode-notice" data-testid="piko-missing-notice">
      <Callout variant="bar" tone="warning" title="piko is not installed on this computer" action={<PikoNextStep offer={offer} />}>
        <p>{refused ? 'Once it is installed, Retry sends your message.' : 'Once it is installed, piko is in the menu at the top of the chat.'}</p>
      </Callout>
    </div>
  )
}
