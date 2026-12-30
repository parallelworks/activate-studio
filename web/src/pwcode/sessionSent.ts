/** A message sent to a chat's piko session from its view. The session runs
 *  the turn itself, so the chat's provider does not hear of it. */
const EVENT = 'ade-pwcode-sent'

export function announceSent(conversationId: string): void {
  window.dispatchEvent(new CustomEvent(EVENT, { detail: { conversationId } }))
}

/** Calls back as one is sent in the chat; returns the cleanup. */
export function onSent(conversationId: string, cb: () => void): () => void {
  const on = (e: Event) => { if ((e as CustomEvent<{ conversationId?: string }>).detail?.conversationId === conversationId) cb() }
  window.addEventListener(EVENT, on)
  return () => window.removeEventListener(EVENT, on)
}
