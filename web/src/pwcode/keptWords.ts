import { useCallback, useRef, useState } from 'react'
import type { ChatMessage } from '@parallelworks/ui/ai'

type Part = NonNullable<ChatMessage['parts']>[number]

/** The events of a session's feed this reads: piko's words of a reply as
 *  they stream (chunk), and its taking them back (retract) before it tries
 *  the model call again. */
export interface FeedEvent { type: string; content?: string }

/** What the feed has streamed of the try running now (words), and the
 *  words of a try piko took back, kept on screen while it tries again
 *  (kept): until the next try streams words of its own, or does anything
 *  else of a reply, or the turn ends with its reply. A turn that ends
 *  without one (stopped, or failed) keeps them, until the next turn: the
 *  session view keeps them on that reply from then (PWCodeSession). */
export interface KeptWords { words: string; kept: string | null }

export const NO_KEPT_WORDS: KeptWords = { words: '', kept: null }

export function keepWords(s: KeptWords, ev: FeedEvent): KeptWords {
  switch (ev.type) {
    case 'chunk':
      return { words: s.words + (ev.content ?? ''), kept: null }
    case 'retract':
      // A try that took nothing back of its own leaves the words before.
      return { words: '', kept: s.words || s.kept }
    case 'reasoning':
    case 'tool_start':
    case 'subagent_start':
      return s.kept === null && !s.words ? s : { words: '', kept: null }
    case 'error':
      return s.words ? { ...s, words: '' } : s
    case 'done':
      // A turn that ended without its reply (stopped, or failed) keeps
      // them: a done with no words of its own after the try taken back.
      return s.kept !== null && !s.words && !ev.content ? s : s === NO_KEPT_WORDS ? s : NO_KEPT_WORDS
    case 'user_message':
    case 'turn_start':
      return s === NO_KEPT_WORDS ? s : NO_KEPT_WORDS
    default:
      return s
  }
}

/** The session's feed handler with the kept words read on the way. */
export function useKeptWords<E extends FeedEvent>(onEvent: (ev: E) => void): { onEvent: (ev: E) => void; kept: string | null } {
  const state = useRef<KeptWords>(NO_KEPT_WORDS)
  const [kept, setKept] = useState<string | null>(null)
  const handle = useCallback((ev: E) => {
    const next = keepWords(state.current, ev)
    if (next.kept !== state.current.kept) setKept(next.kept)
    state.current = next
    onEvent(ev)
  }, [onEvent])
  return { onEvent: handle, kept }
}

const trailing = (p: Part) => p.kind === 'notice' || p.kind === 'warning' || p.kind === 'error'

/** A reply drawn with the kept words back where piko took them from: after
 *  what came before them, ahead of the lines that came since (its tries
 *  again, the turn's end). The message itself where none are kept. */
export function withKeptWords<M extends ChatMessage | null | undefined>(m: M, kept: string | null): M {
  if (!m || !kept || m.role === 'user') return m
  const parts = m.parts ?? []
  let at = parts.length
  while (at > 0 && trailing(parts[at - 1]!)) at--
  const before = parts[at - 1]
  const next: Part[] = before?.kind === 'text' && before.text.endsWith(kept)
    ? [...parts]
    : [...parts.slice(0, at), { kind: 'text', text: kept }, ...parts.slice(at)]
  return { ...m, parts: next } as M
}
