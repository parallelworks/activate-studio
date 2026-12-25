/**
 * What the session view's Not sent card asks the server: Retry for a
 * message with files, through the chat's stream (POST /api/chat/stream)
 * with its files, as the chat sends a message with files, so the files
 * go with it and there is one way such a message reaches piko; and
 * Dismiss, which the chat keeps, so the card stays away on every browser.
 */

import { forgetChat, readChat } from '../../chatRecord'
import { getChatLibrary, getLabelScope, getPersona } from '../../labelScope'
import type { Unsent } from './NotSent'

/** The chat's open end, where a message sent now follows: its active
 *  branch, else its last message (as the server's openAt). */
function openEnd(record: { activeBranchId?: unknown; messages?: unknown[] }): string | null {
  if (typeof record.activeBranchId === 'string' && record.activeBranchId) return record.activeBranchId
  const last = record.messages?.[record.messages.length - 1] as { id?: unknown } | undefined
  return typeof last?.id === 'string' ? last.id : null
}

function messageId(): string {
  return typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `retry-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

/**
 * Sends m again, its words and its files, at the end of the chat through
 * the chat's stream: the server records it, names m sent again, and sends
 * it to the chat's session, where the view shows it. Whether piko took
 * it: false where the stream said it was not sent (the chat then holds
 * the copy as not sent, and the card comes back), or ended before the
 * turn began. Settles once the turn has begun; the turn runs on past the
 * request.
 */
export async function resendThroughStream(conversationId: string, m: Unsent, signal?: AbortSignal): Promise<boolean> {
  forgetChat(conversationId)
  const record = await readChat(conversationId)
  const stop = new AbortController()
  const abort = () => stop.abort()
  signal?.addEventListener('abort', abort)
  try {
    const res = await fetch('/api/chat/stream', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        model: '',
        messages: [{ role: 'user', content: m.text, attachment_ids: m.files.map(f => f.id) }],
        conversationId,
        userMessageId: messageId(),
        parentMessageId: openEnd(record),
        labelScope: getLabelScope(),
        library: getChatLibrary(),
        agent: getPersona(),
        // A chat the view shows is piko's; this is for one kept before
        // the chat kept what answers it.
        newChatEngine: 'pwcode',
        opensSession: true,
      }),
      signal: stop.signal,
    })
    if (!res.ok || !res.body) return false
    return await begun(res.body)
  } catch {
    return false
  } finally {
    signal?.removeEventListener('abort', abort)
    // The turn goes on without this request: its reply is kept in the
    // chat, and the view shows it from the session.
    stop.abort()
  }
}

/** Reads the stream's events until the turn has begun (true), or the
 *  stream said the message was not sent (false). A stream that ends
 *  before the turn's first event is false too: the message may never
 *  have left, so its card stays. */
async function begun(body: ReadableStream<Uint8Array>): Promise<boolean> {
  const reader = body.getReader()
  const text = new TextDecoder()
  let buf = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return false
    buf += text.decode(value, { stream: true })
    let at: number
    while ((at = buf.indexOf('\n\n')) >= 0) {
      const block = buf.slice(0, at)
      buf = buf.slice(at + 2)
      const event = block.split('\n').find(l => l.startsWith('event:'))?.slice(6).trim() ?? ''
      if (event === 'error') return false
      // The session the chat is in comes first; anything after it is
      // the turn's own.
      if (event && event !== 'pwcode') return true
    }
  }
}

/** Puts m away: the chat keeps it, not sent, and offers it no more. */
export async function dismissUnsent(conversationId: string, id: string): Promise<boolean> {
  const res = await fetch(`/api/chat/conversations/${encodeURIComponent(conversationId)}/messages/${encodeURIComponent(id)}/dismiss`, { method: 'POST' })
    .catch(() => null)
  return !!res?.ok
}
