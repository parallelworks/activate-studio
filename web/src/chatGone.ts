import { toast } from '@parallelworks/ui'

/** What the page says of a chat the Studio does not have: deleted since,
 *  or never there for this person. Someone else's chat gets the same
 *  words, which say nothing of whose it was. */
export const CHAT_GONE = 'This chat is no longer on the Studio.'

/** The error a failed request for a chat answers with: the Studio's "not
 *  found" for a chat in CHAT_GONE's words, any other as its status and
 *  text, as before. */
export function chatRequestError(status: number, text: string): Error {
  if (status === 404) {
    try {
      if ((JSON.parse(text) as { error?: unknown } | null)?.error === 'conversation not found') return new Error(CHAT_GONE)
    } catch { /* not JSON */ }
  }
  return new Error(`${status} ${text}`)
}

/** A chat in the list is no longer there (renamed or downloaded from a list
 *  shown before it went): the page says so, and reads the list again,
 *  without it. */
export function chatGoneFromList(): void {
  toast.error(CHAT_GONE)
  window.dispatchEvent(new Event('ade:chats-changed'))
}

/** Said when a message sent to a chat the Studio no longer has was kept in
 *  a new chat of the person's (server-go chat/gonekept.go), by the chat
 *  stream or by the chat's piko session (chat/pwcodegonechat.go): detail
 *  is the chat it was sent to (from), the new chat (to) and what the
 *  Studio said, with the words of the message where the page has them. */
export const KEPT_IN_EVENT = 'ade:chat-kept-in'

export type KeptIn = { from?: string; to: string; said: string; /** The kept message's words, where the page knows them. */ text?: string }

/** Said when another message is kept in a chat the page has open already
 *  (detail: its conversationId), so its view reads the chat again and
 *  shows it, not sent, with Retry. */
export const KEPT_MORE_EVENT = 'ade:chat-kept-more'
