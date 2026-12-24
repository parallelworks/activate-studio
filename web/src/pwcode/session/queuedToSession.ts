import { useChat } from '@parallelworks/ui/ai'
import { useCallback, useEffect, useRef } from 'react'

type Queued = { id: string; content?: unknown; attachments?: unknown[] }

/**
 * Messages a chat queued while its first reply runs, where the chat's piko
 * session view takes over before that reply ends. They wait in the chat's
 * queue (SteerBridge offers them to the reply, which only the Studio's own
 * engine takes in), and would go to piko after the reply, behind anything
 * sent from the session's box meanwhile, which goes at once.
 *
 * Here they go to the session's composer as the view opens, in the order
 * sent, before anything sent from its box: the composer gives a running
 * turn each as direction, or sends it as a message where it cannot. One
 * with files cannot go that way: it stays queued for the turn after the
 * reply, with those after it, and what is sent from the box meanwhile joins
 * them there, behind it. Returns the box's send.
 */
export function useQueuedToSession({ conversationId, open, send, putBack }: {
  conversationId: string | undefined
  /** The session's composer takes a message. */
  open: boolean
  send: (text: string) => Promise<boolean>
  /** Puts one the session did not take in its box. */
  putBack: (text: string) => void
}): (text: string) => Promise<boolean> {
  const { queuedMessages, isStreaming, currentConversation, removeQueuedMessage, sendMessage } = useChat()
  const ours = !!conversationId && currentConversation?.id === conversationId
  const queued = (ours ? queuedMessages ?? [] : []) as Queued[]
  const latest = useRef({ send, putBack, sendMessage, queued })
  latest.current = { send, putBack, sendMessage, queued }
  // The queued messages handed to the composer, until each is sent.
  const handing = useRef<Promise<unknown>>(Promise.resolve())

  useEffect(() => {
    if (!ours || !open || !isStreaming || !queued.length) return
    for (const q of queued) {
      const text = typeof q.content === 'string' ? q.content : ''
      if (!text.trim() || (q.attachments?.length ?? 0) > 0) break
      removeQueuedMessage(q.id)
      const sent = latest.current.send(text).then(
        took => { if (!took) latest.current.putBack(text) },
        () => latest.current.putBack(text),
      )
      handing.current = Promise.all([handing.current, sent])
    }
  }, [ours, open, isStreaming, queuedMessages]) // eslint-disable-line react-hooks/exhaustive-deps

  return useCallback(async (text: string) => {
    await handing.current
    const s = latest.current
    // Behind one still queued (with files): it goes after the reply, and
    // this after it.
    if (s.queued.length) return (await s.sendMessage(text)) !== false
    return s.send(text)
  }, [])
}
