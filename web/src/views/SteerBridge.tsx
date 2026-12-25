import { useEffect, useRef } from 'react'
import { toast } from '@parallelworks/ui'
import { useChat } from '@parallelworks/ui/ai'

/** How long a steer's post may take before the rest wait for the turn. */
export const STEER_WITHIN_MS = 10_000

/** Said where the reply refused a message as too long for its model and the
 *  server gave no words of its own. */
export const STEER_REFUSED = 'This message is too long to add to the reply while it works, so it is sent as its own message when the reply ends.'

/** How long after a reply ends the page's chat can be read again: ui reads
 *  no chat it streamed to in the half second after (ChatProvider). */
export const REREAD_AFTER_MS = 700

type Queued = { id: string; content?: unknown; attachments?: unknown[]; retryOf?: unknown }
type Shown = { id?: unknown; role?: unknown; error?: unknown; content?: unknown; attachments?: unknown[] }

/** The attachment ids of a message's files. */
function fileIds(attachments: unknown[] | undefined): string[] {
  return (attachments ?? []).map(a => (a as { id?: unknown })?.id).filter((id): id is string => typeof id === 'string' && id !== '')
}

/** The person's last message where its reply failed, by id, its words and
 *  its files: the turn the queue waited for. */
function failedTurn(messages: readonly unknown[] | undefined): { id: string; text: string; files: string[] } | undefined {
  const last = [...(messages ?? [])].reverse().find(m => (m as Shown)?.role === 'user') as Shown | undefined
  if (!last || !last.error || typeof last.id !== 'string') return undefined
  return { id: last.id, text: typeof last.content === 'string' ? last.content : '', files: fileIds(last.attachments) }
}

/**
 * Steering: a message sent while a reply is running waits in the chat's
 * queue until the reply ends. This hands it to the running reply as well,
 * which takes it in before its next step (POST /api/chat/steer); once the
 * server says it did (a steer event), it leaves the queue.
 *
 * The messages go one at a time, in the queue's order, each once the one
 * before is answered, so the reply takes them in the order they were sent.
 * Where one cannot go (it has attachments, its post failed or took more
 * than STEER_WITHIN_MS, the reply ended, or the person went to another
 * chat), it and those after it stay queued and go after the reply as a
 * turn, in their order. One the reply refused as too long for its model
 * stays queued too, and so does each posted after it, which the reply
 * refuses as well: the server holds them, and keeps those this page does
 * not send after the reply (it was closed or reloaded) as messages not
 * sent. A refusal is said once, in one line, with the server's why. A
 * message the person takes back after its post is taken back from the
 * reply too, if it has not taken it in yet, or from those it refused.
 *
 * Where the reply failed, nothing sends the queue after it, and the chat's
 * queue on the server may never have had a message (a post the browser
 * held until the reply's request ended is refused). So each still queued
 * is kept in the chat as a message not sent, after the one that failed,
 * with its files and its own Retry (POST /api/chat/steer with unsent), in
 * order, and leaves the queue; the chat is read again to show them. The
 * failed message's words and files go too: a chat that does not have it (piko was
 * refused before the turn was kept) keeps it first. One
 * the server will not keep stays queued, with those after it.
 */
export function SteerBridge() {
  const { queuedMessages, isStreaming, currentConversation, removeQueuedMessage, loadConversation } = useChat()
  const conversationId = currentConversation?.id
  const turn = failedTurn(currentConversation?.messages)
  const failed = turn?.id
  const failedText = turn?.text ?? ''
  const failedFiles = turn?.files ?? []
  const queued = (queuedMessages ?? []) as Queued[]
  // The chat as it is now, for the posts that run on.
  const now = useRef({ conversationId, isStreaming, queued })
  now.current = { conversationId, isStreaming, queued }
  // The reply the posts are for, counted, and one where the rest wait.
  const reply = useRef({ n: 0, conversationId: undefined as string | undefined, streaming: false, halted: -1, running: false })
  // Posted, and of those taken by the server for the reply: by chat.
  const posted = useRef(new Set<string>())
  const taken = useRef(new Map<string, string>())
  // The posts on their way, and when the last reply ended; those kept as
  // not sent, or on their way to be.
  const loop = useRef<Promise<void>>(Promise.resolve())
  const ended = useRef(0)
  const keeping = useRef(new Set<string>())
  const mounted = useRef(true)
  useEffect(() => { mounted.current = true; return () => { mounted.current = false } }, [])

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

  // The reply refused one as too long for its model: it stays queued for
  // the turn after the reply, and the server holds it until then (taken,
  // so that one taken out of the queue is taken back); said once a reply.
  const said = useRef(-1)
  useEffect(() => {
    const on = (e: Event) => {
      const { id, why } = ((e as CustomEvent).detail ?? {}) as { id?: string; why?: string }
      if (!id) return
      const r = reply.current
      if (said.current === r.n) return
      said.current = r.n
      toast.info(why || STEER_REFUSED)
    }
    window.addEventListener('ade-steer-refused', on)
    return () => window.removeEventListener('ade-steer-refused', on)
  }, [])

  useEffect(() => {
    const r = reply.current
    if (isStreaming && (!r.streaming || r.conversationId !== conversationId)) r.n++
    if (r.streaming && !isStreaming) ended.current = Date.now()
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
    loop.current = (async () => {
      try {
        while (goes()) {
          const next = now.current.queued.find(q => !posted.current.has(q.id))
          if (!next) return
          const text = typeof next.content === 'string' ? next.content.trim() : ''
          // It goes as a turn, and those after it with it: so does a
          // Retry, which names the message it stands for.
          if (!text || (next.attachments?.length ?? 0) > 0 || typeof next.retryOf === 'string') { reply.current.halted = mine; return }
          posted.current.add(next.id)
          if (await postSteer(conversationId, next.id, text)) taken.current.set(next.id, conversationId)
          else { reply.current.halted = mine; return }
        }
      } finally {
        reply.current.running = false
      }
    })()
  }, [queuedMessages, isStreaming, conversationId]) // eslint-disable-line react-hooks/exhaustive-deps

  // The reply failed: what is still queued is kept as not sent.
  useEffect(() => {
    if (isStreaming || !conversationId || !failed) return
    const held = queued.filter(q => !keeping.current.has(q.id))
    if (!held.length) return
    for (const q of held) keeping.current.add(q.id)
    const chat = conversationId
    void (async () => {
      // A post on its way first, so that the server knows what it took.
      await loop.current
      let kept = 0
      for (const q of held) {
        const text = typeof q.content === 'string' ? q.content.trim() : ''
        const retryOf = typeof q.retryOf === 'string' ? q.retryOf : undefined
        if (!(await keepUnsent(chat, q.id, text, fileIds(q.attachments), { id: failed, text: failedText, files: failedFiles }, retryOf))) break
        removeQueuedMessage(q.id)
        kept++
      }
      if (!kept) return
      await new Promise(r => setTimeout(r, Math.max(0, ended.current + REREAD_AFTER_MS - Date.now())))
      if (mounted.current && now.current.conversationId === chat && !now.current.isStreaming) void loadConversation(chat)
    })()
  }, [queuedMessages, isStreaming, conversationId, failed]) // eslint-disable-line react-hooks/exhaustive-deps
  return null
}

/** Keeps a queued message as not sent after the failed message after
 *  (whose words and files keep it too where the chat does not have it),
 *  true when the chat has it. A Retry names the message it stands for
 *  (retryOf). */
async function keepUnsent(conversationId: string, id: string, text: string, attachmentIds: string[], after: { id: string; text: string; files: string[] }, retryOf?: string): Promise<boolean> {
  try {
    const res = await fetch('/api/chat/steer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        conversationId, id, text, unsent: true, after: after.id, afterText: after.text,
        ...(attachmentIds.length ? { attachmentIds } : {}), ...(after.files.length ? { afterAttachmentIds: after.files } : {}),
        ...(retryOf ? { retryOf } : {}),
      }),
    })
    if (!res.ok) return false
    const body = await res.json() as { kept?: boolean }
    return body.kept === true
  } catch {
    return false
  }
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
