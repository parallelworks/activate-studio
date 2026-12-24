import { useState } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import './NotSent.css'

/** A file a message came with, as the chat keeps it. */
export interface UnsentFile { id: string; name: string }

/** A message of the person's that did not reach the session. */
export interface Unsent { id: string; text: string; files: UnsentFile[] }

type Stored = { id?: unknown; role?: unknown; content?: unknown; unsent?: unknown; sentAgainAs?: unknown; dismissed?: unknown; attachments?: unknown }

function filesOf(attachments: unknown): UnsentFile[] {
  if (!Array.isArray(attachments)) return []
  return attachments.flatMap(a => {
    const f = a as { id?: unknown; filename?: unknown }
    if (typeof f?.id !== 'string' || !f.id) return []
    const name = typeof f.filename === 'string' && f.filename ? f.filename : f.id.split('/').pop() || f.id
    return [{ id: f.id, name }]
  })
}

/**
 * The person's messages the chat's record holds as not sent (a turn that
 * did not reach piko), not sent again since (sentAgainAs, which the
 * server sets when a message with the same words and files follows), and
 * not put away (dismissed, which the chat keeps). The session never had
 * them, so its view would not show them: they are listed here. A chat
 * kept before sentAgainAs may hold the message sent again after it with
 * no name on it: one with the same words, and no files, sent later
 * counts as that.
 */
export function unsentOf(messages: readonly unknown[] | undefined): Unsent[] {
  const all = (messages ?? []) as readonly Stored[]
  return all.flatMap((x, i) => {
    if (typeof x.id !== 'string' || x.id.startsWith('note-') || x.role !== 'user' || x.unsent !== true || x.sentAgainAs || x.dismissed === true) return []
    const text = typeof x.content === 'string' ? x.content : ''
    const files = filesOf(x.attachments)
    if (!text.trim() && !files.length) return []
    if (!files.length && all.slice(i + 1).some(y => y.role === 'user' && y.unsent !== true && y.content === text)) return []
    return [{ id: x.id, text, files }]
  })
}

/**
 * Over the session's composer: each message that did not reach the
 * session, its words and files, that it was not sent, Retry, which sends
 * it at the end of the session, and Dismiss, which puts it away. A
 * message of words alone goes as the composer sends one; one with files
 * goes through the chat's stream with them (resend). One sent or put
 * away goes from the list; one the session did not take stays.
 */
export function NotSent({ messages, send, resend, dismiss, disabled }: {
  messages: readonly Unsent[]
  /** The composer's send: whether the session took it. */
  send: (text: string) => Promise<boolean>
  /** Sends a message with its files: whether the session took it. */
  resend: (m: Unsent) => Promise<boolean>
  /** Puts a message away, kept by the chat: whether it was. */
  dismiss: (m: Unsent) => Promise<boolean>
  disabled?: boolean
}) {
  const [gone, setGone] = useState<readonly string[]>([])
  const [busy, setBusy] = useState<string | null>(null)
  const shown = messages.filter(m => !gone.includes(m.id))
  if (!shown.length) return null
  const act = async (m: Unsent, how: (m: Unsent) => Promise<boolean>) => {
    setBusy(m.id)
    const done = await how(m).catch(() => false)
    setBusy(null)
    if (done) setGone(g => [...g, m.id])
  }
  const retry = (m: Unsent) => (m.files.length ? resend(m) : send(m.text))
  return (
    <>
      {shown.map(m => (
        <NoticeCard key={m.id} testId="not-sent">
          <div role="group" aria-label="Not sent" className="pwcode-not-sent">
            {m.text.trim() && <p className="pwcode-not-sent-text">{m.text}</p>}
            {m.files.length > 0 && (
              <ul className="pwcode-not-sent-files" aria-label="Files">
                {m.files.map(f => <li key={f.id}>{f.name}</li>)}
              </ul>
            )}
            <p className="pwcode-not-sent-note muted">
              {m.files.length ? 'Not sent. Retry sends it, with its files, at the end of this session.' : 'Not sent. Retry sends it at the end of this session.'}
            </p>
            <span className="pwcode-not-sent-actions">
              <Button variant="outline" size="xs" disabled={disabled || busy !== null} aria-busy={busy === m.id} onClick={() => void act(m, retry)}>Retry</Button>
              <Button variant="ghost" size="xs" disabled={busy !== null} onClick={() => void act(m, dismiss)}>Dismiss</Button>
            </span>
          </div>
        </NoticeCard>
      ))}
    </>
  )
}
