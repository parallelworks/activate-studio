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
 * them there, behind it; words with a picture in the box stay there, with
 * the picture, until the queue has gone (the chat's queue takes no picture
 * of the session's), and a line over the box says why. Returns the box's
 * send.
 */
export function useQueuedToSession({ conversationId, open, send, putBack, holdsImages, notify }: {
  conversationId: string | undefined
  /** The session's composer takes a message. */
  open: boolean
  send: (text: string) => Promise<boolean>
  /** Puts one the session did not take in its box. */
  putBack: (text: string) => void
  /** The session's box has pictures for its next message. */
  holdsImages: boolean
  /** Says a line over the box; '' takes it away. */
  notify: (text: string) => void
}): (text: string) => Promise<boolean> {
  const { queuedMessages, isStreaming, currentConversation, removeQueuedMessage, sendMessage } = useChat()
  const ours = !!conversationId && currentConversation?.id === conversationId
  const queued = (ours ? queuedMessages ?? [] : []) as Queued[]
  const latest = useRef({ send, putBack, sendMessage, queued, holdsImages, notify })
  latest.current = { send, putBack, sendMessage, queued, holdsImages, notify }
  // The queued messages handed to the composer, each sent once the one
  // before has been (a command waits for the session's list of them, and
  // a message after it would pass it), until the last is.
  const handing = useRef<Promise<unknown>>(Promise.resolve())
  // The line over the box, said while the queue holds what goes first.
  const told = useRef(false)
  useEffect(() => {
    if (told.current && !queued.length) { told.current = false; notify('') }
  }, [queued.length, notify])

  useEffect(() => {
    if (!ours || !open || !isStreaming || !queued.length) return
    for (const q of queued) {
      const text = typeof q.content === 'string' ? q.content : ''
      if (!text.trim() || (q.attachments?.length ?? 0) > 0) break
      removeQueuedMessage(q.id)
      // One not taken goes back in the box, and those after it still go.
      handing.current = handing.current
        .then(() => latest.current.send(text))
        .then(took => { if (!took) latest.current.putBack(text) }, () => latest.current.putBack(text))
    }
  }, [ours, open, isStreaming, queuedMessages]) // eslint-disable-line react-hooks/exhaustive-deps

  return useCallback(async (text: string) => {
    await handing.current
    const s = latest.current
    // Behind one still queued (with files): it goes after the reply, and
    // this after it.
    if (s.queued.length) {
      if (s.holdsImages) {
        told.current = true
        s.notify('This message has a picture, so it stays in the box until the message with files you sent before it has gone, after the reply. Send it then.')
        return false
      }
      return (await s.sendMessage(text)) !== false
    }
    return s.send(text)
  }, [])
}
