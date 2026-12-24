import { useState } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import './NotSent.css'

/** A message of the person's that did not reach the session. */
export interface Unsent { id: string; text: string }

type Stored = { id?: unknown; role?: unknown; content?: unknown; unsent?: unknown; sentAgainAs?: unknown; attachments?: unknown }

/**
 * The person's messages the chat's record holds as not sent (a turn that
 * did not reach piko), and not sent again since (sentAgainAs, which the
 * server sets when a message with the same words follows). The session
 * never had them, so its view would not show them: they are listed here.
 * A chat kept before sentAgainAs may hold the message sent again after it
 * with no name on it: one with the same words sent later counts as that.
 * One with files is not listed: the view sends words only, so its Retry
 * would send it without them.
 */
export function unsentOf(messages: readonly unknown[] | undefined): Unsent[] {
  const all = (messages ?? []) as readonly Stored[]
  return all.flatMap((x, i) => {
    if (typeof x.id !== 'string' || x.id.startsWith('note-') || x.role !== 'user' || x.unsent !== true || x.sentAgainAs) return []
    if (Array.isArray(x.attachments) && x.attachments.length) return []
    const text = typeof x.content === 'string' ? x.content : ''
    if (!text.trim()) return []
    if (all.slice(i + 1).some(y => y.role === 'user' && y.unsent !== true && y.content === text)) return []
    return [{ id: x.id, text }]
  })
}

/**
 * Over the session's composer: each message that did not reach the
 * session, its words, that it was not sent, and Retry, which sends it at
 * the end of the session as the composer sends a message. One sent goes
 * from the list; one the session did not take stays.
 */
export function NotSent({ messages, send, disabled }: {
  messages: readonly Unsent[]
  /** The composer's send: whether the session took it. */
  send: (text: string) => Promise<boolean>
  disabled?: boolean
}) {
  const [gone, setGone] = useState<readonly string[]>([])
  const [sending, setSending] = useState<string | null>(null)
  const shown = messages.filter(m => !gone.includes(m.id))
  if (!shown.length) return null
  const retry = async (m: Unsent) => {
    setSending(m.id)
    const took = await send(m.text).catch(() => false)
    setSending(null)
    if (took) setGone(g => [...g, m.id])
  }
  return (
    <>
      {shown.map(m => (
        <NoticeCard key={m.id} testId="not-sent">
          <div role="group" aria-label="Not sent" className="pwcode-not-sent">
            <p className="pwcode-not-sent-text">{m.text}</p>
            <p className="pwcode-not-sent-note muted">Not sent. Retry sends it at the end of this session.</p>
            <Button variant="outline" size="xs" disabled={disabled || sending !== null} aria-busy={sending === m.id} onClick={() => void retry(m)}>Retry</Button>
          </div>
        </NoticeCard>
      ))}
    </>
  )
}
