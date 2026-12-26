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
