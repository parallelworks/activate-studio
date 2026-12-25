import { useSyncExternalStore } from 'react'
import type { PwCodeSendNow } from '@parallelworks/piko'
import { lacksSendNow, onSendNowSupport } from './sendNowSupport'

/** The session view's Send now, from piko's offer: shown while the running
 *  turn has steered text it has not read, and marked on the messages being
 *  sent while the request is on its way; not on a machine whose piko
 *  refused it for want of it (sendNowSupport). */
export function sendNowProps(sendNow: PwCodeSendNow, machine: string) {
  return {
    onSendQueuedNow: sendNow.available && !lacksSendNow(machine) ? () => { void sendNow.send() } : undefined,
    sendingQueuedNow: sendNow.pendingIds ?? sendNow.sending,
  }
}

/** sendNowProps, drawn again when the machine is found to lack Send now. */
export function useSendNowProps(sendNow: PwCodeSendNow, machine: string) {
  useSyncExternalStore(onSendNowSupport, () => lacksSendNow(machine))
  return sendNowProps(sendNow, machine)
}
