import { useState } from 'react'
import { Button } from '@parallelworks/ui'
import { NoticeCard } from '@parallelworks/ui/ai'
import './NotSent.css'

/** A file a message came with, as the chat keeps it. */
export interface UnsentFile { id: string; name: string }

/** A message of the person's that did not reach the session; failure, the
 *  chat's words for why its turn did not finish, where it kept them. */
export interface Unsent {
  id: string; text: string; files: UnsentFile[]; failure?: string; picturesLeft?: number
  /** piko had the message (the chat keeps piko's id for it) and stopped
   *  while answering it (the chat kept its unfinished reply), keeping
   *  nothing of it: it is not said to be not sent. */
  stopped?: boolean
}

type Stored = { id?: unknown; role?: unknown; content?: unknown; unsent?: unknown; sentAgainAs?: unknown; dismissed?: unknown; attachments?: unknown; parentId?: unknown; model?: unknown; pikoMessage?: unknown; finishReason?: unknown; reasoning?: unknown; picturesLeft?: unknown }

/** How the chat's record begins the reply of a piko turn that did not
 *  finish (server-go chat.PikoUnfinished). */
export const PIKO_UNFINISHED = 'piko did not finish this reply: '

/** The chat's words for why the turn of message id did not finish: its
 *  reply, where that is piko's and says so. */
function failureOf(all: readonly Stored[], id: string): string | undefined {
  const reply = all.find(y => y.role === 'assistant' && y.parentId === id)
  return reply ? failureIn(reply) : undefined
}

/** The chat's words for why a piko reply did not finish: the reply itself,
 *  or, where piko's first words are the reply (its finish reason
 *  "unfinished", server-go chat.UnfinishedReason), the end of its details. */
function failureIn(reply: Stored): string | undefined {
  if (typeof reply.model !== 'string' || !reply.model.startsWith('piko')) return undefined
  if (typeof reply.content === 'string' && reply.content.startsWith(PIKO_UNFINISHED)) return reply.content
  if (reply.finishReason !== 'unfinished') return undefined
  const why = typeof reply.reasoning === 'string' ? reply.reasoning.lastIndexOf(PIKO_UNFINISHED) : -1
  return why >= 0 ? (reply.reasoning as string).slice(why) : PIKO_UNFINISHED.replace(/: $/, '.')
}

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
    const failure = failureOf(all, x.id)
    const m: Unsent = failure ? { id: x.id, text, files, failure } : { id: x.id, text, files }
    if (failure && typeof x.pikoMessage === 'string' && x.pikoMessage) m.stopped = true
    // A steer piko lost whose pictures the Studio does not hold
    // (server-go conversations.Message.PicturesLeft).
    if (typeof x.picturesLeft === 'number' && x.picturesLeft > 0) m.picturesLeft = x.picturesLeft
    return [m]
  })
}

type Shown = { id?: unknown; role?: unknown; content?: unknown }

/** The view's own copies (ids "own-N") the chat's Not sent cards claimed,
 *  by chat: kept for as long as the page is, as the view's transcripts are,
 *  so a chat left and opened again holds them. */
const lostCopies = new Map<string, { seen: Set<string>; claimed: Set<string> }>()
const LOST_COPIES_CHATS = 200

/**
 * The session's view keeps its own copy of what it sent (an id it gave it,
 * "own-N", not piko's) until the transcript is read anew; a steer or a
 * queued message piko's daemon lost before it landed is never read, so its
 * copy stays, as waiting and then as a message piko never had. The chat's
 * Not sent card shows it instead.
 *
 * So the first time the page sees a card of the chat's (unsentOf) with the
 * view's transcript there (the copies come with it, so the caller passes no
 * cards until then), the card claims at most one copy of its words that is
 * there at that moment, for good; one first seen with no copy there claims
 * none. Only claimed copies
 * are left out (withoutClaimed): a message sent from this page after the
 * card was seen (its Retry, or its words typed anew) is never hidden.
 */
export function claimLostCopies(chat: string | undefined, cards: readonly Unsent[], ...lists: readonly (readonly Shown[])[]): ReadonlySet<string> {
  if (!chat) return new Set()
  let c = lostCopies.get(chat)
  if (!c) {
    if (!cards.length) return new Set()
    if (lostCopies.size >= LOST_COPIES_CHATS) lostCopies.delete(lostCopies.keys().next().value as string)
    c = { seen: new Set(), claimed: new Set() }
    lostCopies.set(chat, c)
  }
  for (const card of cards) {
    if (c.seen.has(card.id)) continue
    c.seen.add(card.id)
    const want = card.text.trim()
    if (!want) continue
    for (const list of lists) {
      const copy = list.find(q => typeof q.id === 'string' && q.id.startsWith('own-') && (q.role === undefined || q.role === 'user') && !c.claimed.has(q.id)
        && typeof q.content === 'string' && q.content.trim() === want)
      // A new set with each claim, so what is drawn from it is drawn anew.
      if (copy) { c.claimed = new Set(c.claimed).add(copy.id as string); break }
    }
  }
  return c.claimed
}

/** The view's messages (waiting, or drawn), less the copies claimed. */
export function withoutClaimed<T extends { id?: unknown }>(shown: readonly T[], claimed: ReadonlySet<string>): T[] {
  if (!claimed.size || !shown.length) return shown as T[]
  return shown.filter(q => typeof q.id !== 'string' || !claimed.has(q.id))
}

/** Forgets the claims (tests). */
export function forgetLostCopies() { lostCopies.clear() }

/**
 * The chat's last message of the person's where its turn in piko did not
 * finish (its reply is the chat's line that piko did not finish it) and
 * the message reached piko (not kept as not sent): the session's view
 * shows the message and what piko kept of the turn, and over the composer
 * the chat's words for why, with Retry (Unfinished). null for anything
 * else, a chat kept before piko's ids among it.
 */
export function unfinishedOf(messages: readonly unknown[] | undefined): Unsent | null {
  const all = (messages ?? []) as readonly Stored[]
  let at = -1
  for (let i = all.length - 1; i >= 0; i--) {
    const x = all[i]!
    if (x.role === 'user' && typeof x.id === 'string' && !x.id.startsWith('note-')) { at = i; break }
  }
  const x = all[at]
  if (!x || typeof x.id !== 'string' || x.unsent === true || typeof x.pikoMessage !== 'string' || !x.pikoMessage) return null
  const failure = failureOf(all, x.id)
  const text = typeof x.content === 'string' ? x.content : ''
  return failure ? { id: x.id, text, files: filesOf(x.attachments), failure } : null
}

/** The id of the record's last message of the person's, where the Studio
 *  may mark it not sent once the session is read (its turn has piko's id
 *  and no reply but the chat's failure words, or none yet): the record is
 *  read again once the session's transcript arrives, since the mark is
 *  made as the chat is opened, after the record may have been read. */
export function mayBeLost(messages: readonly unknown[] | undefined): string | null {
  const all = (messages ?? []) as readonly Stored[]
  for (let i = all.length - 1; i >= 0; i--) {
    const x = all[i]!
    if (x.role !== 'user' || typeof x.id !== 'string' || x.id.startsWith('note-')) continue
    // A message not sent that piko never had is passed over, as the Studio
    // does, and so is a turn the person stopped before piko's first word.
    if (x.unsent === true && !x.pikoMessage) continue
    if (x.unsent === true || typeof x.pikoMessage !== 'string' || !x.pikoMessage) return null
    const replies = all.filter(r => r.role === 'assistant' && r.parentId === x.id)
    if (replies.length === 1 && replies[0]!.content === 'Stopped.' && failureIn(replies[0]!) === undefined
      && typeof replies[0]!.model === 'string' && replies[0]!.model.startsWith('piko')) continue
    return replies.every(r => failureIn(r) !== undefined) ? x.id : null
  }
  return null
}

function lastSaying(list: readonly Drawn[], text: string): number {
  const want = text.trim()
  for (let i = list.length - 1; i >= 0; i--) {
    const d = list[i]!
    if (d.role === 'user' && typeof d.content === 'string' && d.content.trim() === want) return i
  }
  return -1
}

type Drawn = { role?: string; content?: unknown; parts?: readonly { kind?: string }[] | null }

/** Whether the session's transcript has the message (its words, as the
 *  last of the person's that says them) with no failure of piko's own
 *  drawn after it: piko kept the turn but says nothing of why it ended
 *  (its daemon ended mid-reply, say). Where piko drew its error, that
 *  says it, and the chat adds nothing. */
export function pikoKeptItSilently(drawn: readonly Drawn[] | undefined, text: string): boolean {
  const list = drawn ?? []
  const at = lastSaying(list, text)
  if (at < 0) return false
  return !list.slice(at + 1).some(d => d.role === 'assistant' && (d.parts ?? []).some(p => p.kind === 'error'))
}

/**
 * Over the session's composer: the chat's words for why the last turn did
 * not finish, where piko kept the message and drew no failure of its own,
 * and Retry, which sends the message again at the end of the session, as
 * the Not sent card's does. It goes once another turn follows.
 */
export function Unfinished({ turn, retry, disabled }: {
  turn: Unsent
  /** Sends the message again: whether the session took it. */
  retry: (m: Unsent) => Promise<boolean>
  disabled?: boolean
}) {
  const [busy, setBusy] = useState(false)
  const [gone, setGone] = useState<string | null>(null)
  if (gone === turn.id) return null
  const act = async () => {
    setBusy(true)
    const done = await retry(turn).catch(() => false)
    setBusy(false)
    if (done) setGone(turn.id)
  }
  return (
    <NoticeCard testId="unfinished" tone="warning">
      <div role="group" aria-label="Reply not finished" className="pwcode-not-sent">
        <p className="pwcode-not-sent-note">{turn.failure}</p>
        <span className="pwcode-not-sent-actions">
          <Button variant="outline" size="xs" disabled={disabled || busy} aria-busy={busy} onClick={() => void act()}>Retry</Button>
        </span>
      </div>
    </NoticeCard>
  )
}

/**
 * Over the session's composer: each message that did not reach the
 * session, its words and files, that it was not sent, Retry, which sends
 * it at the end of the session, and Dismiss, which puts it away. A
 * message of words alone goes as the composer sends one; one with files
 * goes through the chat's stream with them (resend). One sent or put
 * away goes from the list; one the session did not take stays.
 */
/** What the card says Retry sends. */
function notSentLine(m: Unsent): string {
  // A turn piko stopped while answering: piko had the message.
  const head = m.stopped ? 'piko stopped while answering this and kept nothing of it.' : 'Not sent.'
  const again = m.stopped ? ' again' : ''
  if (m.picturesLeft) {
    return m.picturesLeft === 1
      ? `${head} The Studio did not keep its picture, so Retry sends its words${again} without it, at the end of this session.`
      : `${head} The Studio did not keep its ${m.picturesLeft} pictures, so Retry sends its words${again} without them, at the end of this session.`
  }
  return m.files.length ? `${head} Retry sends it${again}, with its files, at the end of this session.` : `${head} Retry sends it${again} at the end of this session.`
}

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
          <div role="group" aria-label={m.stopped ? 'Stopped while answering' : 'Not sent'} className="pwcode-not-sent">
            {m.text.trim() && <p className="pwcode-not-sent-text">{m.text}</p>}
            {m.files.length > 0 && (
              <ul className="pwcode-not-sent-files" aria-label="Files">
                {m.files.map(f => <li key={f.id}>{f.name}</li>)}
              </ul>
            )}
            {m.failure && <p className="pwcode-not-sent-note">{m.failure}</p>}
            <p className="pwcode-not-sent-note muted">
              {notSentLine(m)}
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
