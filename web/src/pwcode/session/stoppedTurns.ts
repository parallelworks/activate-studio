import { type RefObject, useCallback, useMemo, useRef } from 'react'
import type { usePwCodeComposer } from '@parallelworks/piko'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { EARLIER, typedPart } from '../carried'
import { pikoReply } from '../pikoReply'

/**
 * A turn the person stopped before piko's first word: piko keeps nothing
 * of it, so its session's view, as the terminal does, drops the message
 * and gives it back to the composer. The chat keeps it, with piko's reply
 * "Stopped." (server-go chat, pwcodechat.go), and so does the Studio's
 * view of the session: the message stays where it was sent, once, with a
 * quiet "Stopped." under it, in every window of the chat and once it is
 * opened again, and the box stays as it was. Sending the same words again
 * is a new message of the person's.
 */

/** The row id a stopped turn's message and its line have in the view;
 *  styles.css marks those rows. */
export const STOPPED_ROW = 'stopped-'
/** The chat's reply for a piko turn stopped before its first word. */
export const STOPPED = 'Stopped.'

type Recall = ReturnType<typeof usePwCodeComposer>['recall']
type Taken = { text: string; shown?: boolean | undefined }

type Stored = { id?: unknown; role?: unknown; content?: unknown; unsent?: unknown; parentId?: unknown; model?: unknown; pikoMessage?: unknown; finishReason?: unknown; timestamp?: unknown }

/** A turn of the record stopped before piko's first word, and the ids its
 *  earlier messages of the person's have in the view, nearest first. */
export interface StoppedTurn {
  message: { id: string; text: string; timestamp?: string }
  reply: { id: string; timestamp?: string }
  /** The ids piko's view gives this message, where it has it after all. */
  own: string[]
  before: string[]
}

const isOwn = (x: Stored): x is Stored & { id: string } =>
  x.role === 'user' && typeof x.id === 'string' && !x.id.startsWith('note-') && x.unsent !== true
const viewIds = (x: Stored & { id: string }): string[] =>
  [...(typeof x.pikoMessage === 'string' && x.pikoMessage ? [`u:${x.pikoMessage}`] : []), EARLIER + x.id]
const stamp = (v: unknown) => (typeof v === 'string' ? v : undefined)

/** The record's only reply to a message of the person's where it is piko's
 *  "Stopped.", as the Studio reads a lost run (pwcodehistory.go,
 *  stoppedBeforeWords). */
function stoppedReply(all: readonly Stored[], at: number): (Stored & { id: string }) | null {
  const id = all[at]!.id
  const replies = all.slice(at + 1).filter(r => r.role === 'assistant' && r.parentId === id)
  const r = replies.length === 1 ? replies[0]! : null
  if (!r || typeof r.id !== 'string' || r.content !== STOPPED || r.finishReason === 'unfinished') return null
  return pikoReply(typeof r.model === 'string' ? r.model : '') ? r as Stored & { id: string } : null
}

/** The record's turns stopped before piko's first word, in its order. */
export function stoppedTurnsOf(messages: readonly unknown[] | undefined): StoppedTurn[] {
  const all = (messages ?? []) as readonly Stored[]
  const out: StoppedTurn[] = []
  const before: string[] = []
  all.forEach((x, at) => {
    if (!isOwn(x)) return
    const reply = typeof x.pikoMessage === 'string' && x.pikoMessage ? stoppedReply(all, at) : null
    if (reply) {
      out.push({
        message: { id: x.id, text: typeof x.content === 'string' ? x.content : '', timestamp: stamp(x.timestamp) },
        reply: { id: reply.id, timestamp: stamp(reply.timestamp) },
        own: viewIds(x),
        before: [...before],
      })
    }
    before.unshift(...viewIds(x))
  })
  return out
}

/** A session's messages with the record's turns stopped before piko's first
 *  word drawn where they were sent: after the turn of the nearest earlier
 *  message of the person's the view has, before the next of the person's.
 *  One the view has after all (piko kept it) is left to it. The list
 *  itself where none is drawn. */
export function withStopped<L extends readonly ChatMessage[] | undefined>(messages: L, turns: readonly StoppedTurn[]): L {
  if (!messages || !turns.length) return messages
  const ids = new Set(messages.map(m => m.id))
  const at = new Map<number, ChatMessage[]>()
  for (const t of turns) {
    if (t.own.some(id => ids.has(id))) continue
    const anchor = t.before.find(id => ids.has(id))
    let where: number
    if (anchor) {
      const a = messages.findIndex(m => m.id === anchor)
      const next = messages.findIndex((m, i) => i > a && m.role === 'user')
      where = next < 0 ? messages.length : next
    } else if (!t.before.length) {
      // The chat's first message of the person's.
      const first = messages.findIndex(m => m.role === 'user')
      where = first < 0 ? messages.length : first
    } else {
      where = messages.length
    }
    const rows = at.get(where) ?? []
    rows.push(
      { id: STOPPED_ROW + t.message.id, role: 'user', content: t.message.text, ...(t.message.timestamp ? { timestamp: t.message.timestamp } : {}) } as ChatMessage,
      { id: STOPPED_ROW + t.reply.id, role: 'assistant', content: '', parts: [{ kind: 'notice', text: STOPPED }], ...(t.reply.timestamp ? { timestamp: t.reply.timestamp } : {}) } as ChatMessage,
    )
    at.set(where, rows)
  }
  if (!at.size) return messages
  const out: ChatMessage[] = []
  messages.forEach((m, i) => { out.push(...(at.get(i) ?? []), m) })
  out.push(...(at.get(messages.length) ?? []))
  return out as unknown as L
}

/** A feed event that ends its turn stopped, as piko's view reads one. */
export function endsStopped(ev: { type: string; interrupted?: unknown; content?: unknown }): boolean {
  if (ev.type === 'done') return !!ev.interrupted
  return ev.type === 'error' && (!!ev.interrupted || (typeof ev.content === 'string' && /context canceled$/.test(ev.content)))
}

const wordsOf = (m: ChatMessage): string =>
  typeof m.content === 'string' && m.content ? m.content : (m.parts ?? []).flatMap(p => (p.kind === 'text' ? [p.text] : [])).join('')

/** The words of the view's last message of the person's, as typed. */
export function lastTyped(messages: readonly ChatMessage[] | undefined): string | null {
  for (let i = (messages?.length ?? 0) - 1; i >= 0; i--) {
    const m = messages![i]!
    if (m.role === 'user') return typedPart(wordsOf(m)).trim()
  }
  return null
}

/** What a take answers, less the first message not drawn where it was sent
 *  that reads `words`; the list itself where none does. */
export function withoutTaken<T extends Taken>(taken: T[], words: string): T[] {
  const at = taken.findIndex(m => !m.shown && m.text.trim() === words)
  return at < 0 ? taken : taken.filter((_, i) => i !== at)
}

/**
 * The session's feed handler, for a turn stopped before piko's first word:
 * the message piko gives back, which the chat keeps, is not to come back
 * into the box, in the window that stopped it or in the one that sent it.
 * Seeing the stop notes the words of the view's last message of the
 * person's, as the view still draws it then (`stopped`), until the next
 * turn; `onStop` is told, so the record is read until it holds the turn's
 * reply.
 */
export function useStopSeen<E extends { type: string }>(onEvent: (ev: E) => void, messages: readonly ChatMessage[] | undefined, onStop?: () => void) {
  const shown = useRef(messages)
  shown.current = messages
  const stopped = useRef<string | null>(null)
  const told = useRef(onStop)
  told.current = onStop
  const handle = useCallback((ev: E) => {
    if (endsStopped(ev as E & { interrupted?: unknown; content?: unknown })) {
      stopped.current = lastTyped(shown.current)
      told.current?.()
    } else if (ev.type === 'user_message' || ev.type === 'turn_start') {
      stopped.current = null
    }
    onEvent(ev)
  }, [onEvent])
  return { onEvent: handle, stopped }
}

/** The composer's recall, where the next take after a stop lets go of the
 *  message it stopped (useStopSeen): the rest comes back as ever. */
export function useKeptRecall(recall: Recall, stopped: RefObject<string | null>): Recall {
  return useMemo<Recall>(() => ({
    ...recall,
    take: async () => {
      const taken = await recall.take()
      const words = stopped.current
      if (words === null) return taken
      const left = withoutTaken(taken, words)
      if (left !== taken) stopped.current = null
      return left
    },
  }), [recall, stopped])
}

/** Whether the record's last message of the person's has no reply yet. */
export function awaitsReply(messages: readonly ChatMessage[] | undefined): boolean {
  const all = messages ?? []
  for (let i = all.length - 1; i >= 0; i--) {
    const m = all[i]!
    if (m.role !== 'user' || m.id.startsWith('note-')) continue
    return !all.slice(i + 1).some(r => r.role === 'assistant' && (r as { parentId?: unknown }).parentId === m.id)
  }
  return false
}
