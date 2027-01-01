import { getChatLibrary, getChatTools, getLabelScope } from '../labelScope'

/**
 * The chat's Scope as a running piko chat's messages carry it (server-go
 * chat/pwcodescope.go). piko's view sends the person's messages straight
 * to the session, not through the chat stream that sends the Scope with
 * each turn, so each message, steer and command from it names the Scope
 * the page had when the person sent it: the libraries, the labels, and the
 * kinds of tools left on under +, Tools. The session's tool calls are held
 * to it from then on, and the session is told of a change with the next
 * message. A change the person makes in the Scope menu with such a chat
 * open is sent at once (tellChatScope), and counts from the session's next
 * tool call. Opening a chat sends nothing, so a chat open in another tab or
 * browser keeps its Scope until a message is sent there.
 */
export const SCOPE_HEADER = 'X-Studio-Scope'

/** The Scope as the chat stream's body names it. */
function scopeBody(): { library: unknown; labelScope: string[]; tools?: string[] } {
  const tools = getChatTools()
  return { library: getChatLibrary(), labelScope: getLabelScope(), ...(tools ? { tools } : {}) }
}

/** The Scope as a message from piko's view carries it, now. */
export function scopeHeaderNow(): string {
  return encodeURIComponent(JSON.stringify(scopeBody()))
}

// The changes of each chat on their way: one at a time, so an older one
// never lands after a newer, and of those waiting only the newest goes.
const telling = new Map<string, { next: string | null }>()

/** A change the person made in the open chat's Scope menu: it counts from
 *  the chat's next tool call. Nothing comes of a failure: the chat's next
 *  message carries the Scope anyway. */
export function tellChatScope(conversationId: string): void {
  const body = JSON.stringify(scopeBody())
  const going = telling.get(conversationId)
  if (going) { going.next = body; return }
  const q = { next: body as string | null }
  telling.set(conversationId, q)
  void (async () => {
    while (q.next !== null) {
      const b = q.next
      q.next = null
      await fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/scope`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: b,
      }).catch(() => undefined)
    }
    telling.delete(conversationId)
  })()
}
