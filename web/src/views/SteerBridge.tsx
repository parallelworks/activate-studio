import { useEffect, useRef } from 'react'
import { useChat } from '@parallelworks/ui/ai'

/** How long a steer's post may take before the rest wait for the turn. */
export const STEER_WITHIN_MS = 10_000

type Queued = { id: string; content?: unknown; attachments?: unknown[] }

/**
 * Steering: a message sent while a reply is running waits in the chat's
 * queue until the reply ends. This hands it to the running reply as well,
 * which takes it in before its next step (POST /api/chat/steer); once the
 * server says it did (a steer event), it leaves the queue.
 *
 * The messages go one at a time, in the queue's order, each once the one
 * before is answered, so the reply takes them in the order they were sent.
 * Where one cannot go (it has attachments, its post failed or took more
 * than STEER_WITHIN_MS, the reply ended, the person went to another chat),
 * it and those after it stay queued and go after the reply as a turn, in
 * their order. A message the person takes back after its post is taken
 * back from the reply too, if it has not taken it in yet.
 */
export function SteerBridge() {
  const { queuedMessages, isStreaming, currentConversation, removeQueuedMessage } = useChat()
  const conversationId = currentConversation?.id
  const queued = (queuedMessages ?? []) as Queued[]
  // The chat as it is now, for the posts that run on.
  const now = useRef({ conversationId, isStreaming, queued })
  now.current = { conversationId, isStreaming, queued }
  // The reply the posts are for, counted, and one where the rest wait.
  const reply = useRef({ n: 0, conversationId: undefined as string | undefined, streaming: false, halted: -1, running: false })
  // Posted, and of those taken by the server for the reply: by chat.
  const posted = useRef(new Set<string>())
  const taken = useRef(new Map<string, string>())

  useEffect(() => {
    const on = (e: Event) => {
      const id = String((e as CustomEvent).detail ?? '')
      if (!id) return
      taken.current.delete(id)
      removeQueuedMessage(id)
    }
    window.addEventListener('ade-steer-applied', on)
    return () => window.removeEventListener('ade-steer-applied', on)
  }, [removeQueuedMessage])

  useEffect(() => {
    const r = reply.current
    if (isStreaming && (!r.streaming || r.conversationId !== conversationId)) r.n++
    r.streaming = isStreaming
    r.conversationId = conversationId
    if (!isStreaming) {
      taken.current.clear()
      return
    }
    // Taken back while the reply runs: the reply leaves it too.
    for (const [id, chat] of taken.current) {
      if (chat === conversationId && !queued.some(q => q.id === id)) {
        taken.current.delete(id)
        void fetch('/api/chat/steer', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ conversationId: chat, id, withdraw: true }),
        }).catch(() => {})
      }
    }
    if (r.running || r.halted === r.n || !conversationId) return
    const mine = r.n
    const goes = () => {
      const s = now.current
      return s.isStreaming && s.conversationId === conversationId && reply.current.n === mine && reply.current.halted !== mine
    }
    r.running = true
    void (async () => {
      try {
        while (goes()) {
          const next = now.current.queued.find(q => !posted.current.has(q.id))
          if (!next) return
          const text = typeof next.content === 'string' ? next.content.trim() : ''
          // It goes as a turn, and those after it with it.
          if (!text || (next.attachments?.length ?? 0) > 0) { reply.current.halted = mine; return }
          posted.current.add(next.id)
          if (await postSteer(conversationId, next.id, text)) taken.current.set(next.id, conversationId)
          else { reply.current.halted = mine; return }
        }
      } finally {
        reply.current.running = false
      }
    })()
  }, [queuedMessages, isStreaming, conversationId]) // eslint-disable-line react-hooks/exhaustive-deps
  return null
}

/** Posts a steer, true when the server took it for the running reply. */
async function postSteer(conversationId: string, id: string, text: string): Promise<boolean> {
  const ctl = new AbortController()
  const timer = setTimeout(() => ctl.abort(), STEER_WITHIN_MS)
  try {
    const res = await fetch('/api/chat/steer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ conversationId, id, text }), signal: ctl.signal,
    })
    if (!res.ok) return false
    const body = await res.json() as { queued?: boolean }
    return body.queued === true
  } catch {
    return false
  } finally {
    clearTimeout(timer)
  }
}
