import type { PwCodeSendNow } from '@parallelworks/piko'

/** The session view's Send now, from piko's offer: shown while the running
 *  turn has steered text it has not read, and marked on the messages being
 *  sent while the request is on its way. */
export function sendNowProps(sendNow: PwCodeSendNow) {
  return {
    onSendQueuedNow: sendNow.available ? () => { void sendNow.send() } : undefined,
    sendingQueuedNow: sendNow.pendingIds ?? sendNow.sending,
  }
}
