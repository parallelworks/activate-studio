import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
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
    const text = typeof x.content === 'string' ? x.content : ''
    const reply = typeof x.pikoMessage === 'string' && x.pikoMessage && !CARRIED.test(text) ? stoppedReply(all, at) : null
    if (reply) {
      out.push({
        message: { id: x.id, text, timestamp: stamp(x.timestamp) },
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

// What a message's words name that the chat's record does not keep: a
// picture sent with it, or a paste piko's daemon saved (piko's and the
// composer's placeholders). Such a message is never drawn from the record.
const CARRIED = /\[Image #\d+\]|\[Pasted text #\d+[^\]]*\]/

const wordsOf = (m: ChatMessage): string =>
  typeof m.content === 'string' && m.content ? m.content : (m.parts ?? []).flatMap(p => (p.kind === 'text' ? [p.text] : [])).join('')

/** The turn a stop ended, as the view drew its message as the stop came:
 *  its id there, its words as typed, and whether it holds more than the
 *  record keeps of it (a picture or a paste). */
export interface StopNote { id?: string; words: string; carries: boolean }

/** The note of the view's last message of the person's as a stop comes. */
export function stopNoteOf(messages: readonly ChatMessage[] | undefined): StopNote | null {
  for (let i = (messages?.length ?? 0) - 1; i >= 0; i--) {
    const m = messages![i]!
    if (m.role !== 'user') continue
    const words = wordsOf(m)
    const pictures = !!m.attachments?.length || (m.parts ?? []).some(p => p.kind === 'image')
    return { id: m.id, words: typedPart(words).trim(), carries: pictures || CARRIED.test(words) }
  }
  return null
}

/** Whether the record draws the turn a stop ended: by the id piko's view
 *  gave its message, else, where the view had none of piko's yet, the
 *  record's last such turn with its words. */
export function stopDrawn(turns: readonly StoppedTurn[], stop: StopNote): boolean {
  if (stop.id?.startsWith('u:')) return turns.some(t => t.own.includes(stop.id!))
  const last = turns.at(-1)
  return !!last && last.message.text.trim() === stop.words
}

/** The session's feed handler, noting a stop as it comes (`onStop` with
 *  the note of the turn it ended), and that the next turn began (null). */
export function useStopSeen<E extends { type: string }>(onEvent: (ev: E) => void, messages: readonly ChatMessage[] | undefined, onStop: (note: StopNote | null) => void) {
  const shown = useRef(messages)
  shown.current = messages
  const told = useRef(onStop)
  told.current = onStop
  return useCallback((ev: E) => {
    if (endsStopped(ev as E & { interrupted?: unknown; content?: unknown })) told.current(stopNoteOf(shown.current))
    else if (ev.type === 'user_message' || ev.type === 'turn_start') told.current(null)
    onEvent(ev)
  }, [onEvent])
}

/** What a take answers, less the first message a stop gave back (piko marks
 *  those not shown; one withdrawn from the queue has no such mark); the
 *  list itself where there is none. */
export function withoutStopped<T extends Taken>(taken: T[]): T[] {
  const at = taken.findIndex(m => m.shown === false)
  return at < 0 ? taken : taken.filter((_, i) => i !== at)
}

/** The composer's recall, and `letGoNext`, which has its next take let go
 *  of the message a stop gave back (withoutStopped): the rest comes back
 *  as ever. */
export function useKeptRecall(recall: Recall): { recall: Recall; letGoNext: () => void } {
  const armed = useRef(false)
  const kept = useMemo<Recall>(() => ({
    ...recall,
    take: async () => {
      const taken = await recall.take()
      if (!armed.current) return taken
      armed.current = false
      return withoutStopped(taken)
    },
  }), [recall])
  const letGoNext = useCallback(() => { armed.current = true }, [])
  return { recall: kept, letGoNext }
}

// How often, and how far apart, the record is read again for a stopped
// turn's reply before the message goes back into the box.
export const STOP_READS = 5
export const STOP_READ_MS = 800
const HELD = 'ade-piko-held:'

/**
 * What the box does with the message a stop gave back. It is held aside,
 * not taken, while the chat's record is read again (`hold`), and let go
 * once the record holds the turn with "Stopped.", which draws it
 * (`letGo`). Where the reads run out, the session is in no chat, or the
 * message holds a picture or a paste, it comes back into the box as any
 * message a turn gives back. Held aside it stays piko's, so a view closed
 * meanwhile hands it on as it does what was not taken; a page left
 * meanwhile keeps its words, which come back into the box as the session
 * opens again unless the record draws the turn. The note goes once that is
 * settled and nothing waits.
 */
export function useStopHold({ stop, clear, conversationId, sessionId, running, turns, record, reread, handedBack, putBack }: {
  stop: StopNote | null
  clear: () => void
  conversationId: string | undefined
  sessionId: string
  running: boolean
  turns: readonly StoppedTurn[]
  record: readonly ChatMessage[] | undefined
  reread: () => void
  handedBack: number
  putBack: (text: string) => void
}): { hold: boolean; letGo: boolean } {
  const [reads, setReads] = useState(0)
  const [gaveUp, setGaveUp] = useState(false)
  useEffect(() => { setReads(0); setGaveUp(false) }, [stop])
  const matched = !!stop && stopDrawn(turns, stop)
  const asks = !!stop && !stop.carries && !!conversationId
  const hold = asks && !matched && !gaveUp
  const letGo = asks && matched
  useEffect(() => {
    if (!hold || running) return
    const timer = window.setTimeout(() => {
      if (reads < STOP_READS) { setReads(n => n + 1); reread() } else setGaveUp(true)
    }, STOP_READ_MS)
    return () => window.clearTimeout(timer)
  }, [hold, running, reads, reread])
  useEffect(() => { if (stop && !hold && handedBack === 0) clear() }, [stop, hold, handedBack, clear])
  // A page left while the message is held aside keeps its words.
  const key = HELD + sessionId
  const holding = hold && handedBack > 0 ? stop : null
  useEffect(() => {
    if (!holding) return
    const keep = () => { try { localStorage.setItem(key, JSON.stringify({ ...holding, at: Date.now() })) } catch { /* full */ } }
    window.addEventListener('pagehide', keep)
    return () => window.removeEventListener('pagehide', keep)
  }, [holding, key])
  // They stay kept until they are back in the box or the record, read,
  // draws the turn: a page left again before that keeps them still.
  const [left] = useState(() => heldFrom(key))
  const back = useRef(false)
  useEffect(() => {
    if (!left || back.current || record === undefined) return
    back.current = true
    if (!stopDrawn(turns, left)) putBack(left.words)
    forget(key)
  }, [left, record, turns, putBack, key])
  return { hold, letGo }
}

/** The words a page left held aside, where they are kept; kept words too
 *  old, or not words, are let go. */
function heldFrom(key: string): StopNote | null {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return null
    const v = JSON.parse(raw) as StopNote & { at?: number }
    if (typeof v.words === 'string' && v.words && Date.now() - (v.at ?? 0) < 24 * 3600_000) return { id: v.id, words: v.words, carries: false }
  } catch { /* not words */ }
  forget(key)
  return null
}

function forget(key: string) {
  try { localStorage.removeItem(key) } catch { /* unavailable */ }
}
