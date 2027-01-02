import { type ReactNode, useEffect, useRef, useState } from 'react'
import type { PwCodeConversation, PwCodeSessionActivity, TranscriptState } from '@parallelworks/piko'
import { nameCut, QuietLine, runningStep, stepWord } from '../../components/ModelWaitLine'

/** piko says it asks a model again that failed, in a notice. */
const AGAIN = /\bRetrying in about\b/

/**
 * What a piko session's turn waits for, from its feed: the word for its
 * activity line (none where the line's own stands), and the quiet line
 * once the model has shown nothing for a while. The quiet line is there
 * only where nothing but the model can be what the turn waits for: no step
 * or subagent runs, nothing waits for the person, and the feed is up. piko
 * tells nothing while its model writes a tool call (only, once a turn, that
 * the answer began: prompt_read), which the line allows for.
 */
export function useSessionWait({ conversation, transcript, activity, approvals, model }: {
  conversation: Pick<PwCodeConversation, 'subscribe' | 'subagents'>
  transcript: TranscriptState | null
  activity: PwCodeSessionActivity | null
  approvals: number
  /** The model's name as the chat's picker shows it. */
  model: string
}): { word: string | undefined; quiet: ReactNode } {
  // When something last came; before anything has in this visit, the turn's
  // start where it has nothing yet, else since this view was opened.
  const last = useRef(0)
  const began = useRef(0)
  const [readOf, setReadOf] = useState<string | null>(null)
  const { subscribe } = conversation
  useEffect(() => {
    began.current = Date.now()
    return subscribe(ev => {
      const type = ev.type as string
      if (type === 'heartbeat' || type === 'state') return
      last.current = Date.now()
      if (type === 'prompt_read') setReadOf(ev.turnId ?? '')
      else if (type === 'user_message' || type === 'turn_start') setReadOf(null)
    })
  }, [subscribe])
  const startedAt = activity?.kind === 'working' ? activity.startedAt : null
  const parts = transcript?.streaming?.parts ?? []
  const none = parts.length === 0
  const from = useRef({ startedAt, none })
  from.current = { startedAt, none }
  const [heard] = useState(() => () => {
    if (last.current) return last.current
    const start = from.current.none && from.current.startedAt ? Date.parse(from.current.startedAt) : NaN
    return Number.isFinite(start) ? start : began.current
  })
  if (activity?.kind !== 'working' || activity.word || !transcript || approvals > 0) return { word: undefined, quiet: null }
  const name = nameCut(model || 'the model')
  const quiet = <QuietLine name={name} heard={heard} told={false} started={!none} />
  const step = runningStep(parts)
  if (step) return { word: stepWord(step), quiet: null }
  const end = parts.at(-1)
  const held = conversation.subagents.some(s => s.status === 'running')
  if (!end) return { word: readOf === null ? `Waiting for ${name}` : undefined, quiet: held ? null : quiet }
  if (end.kind === 'reasoning') return { word: 'Thinking', quiet }
  if (end.kind === 'notice' || end.kind === 'warning' || end.kind === 'error') return { word: AGAIN.test(end.text) ? 'Trying again' : undefined, quiet: null }
  if (end.kind === 'subagent' || end.kind === 'approval') return { word: undefined, quiet: null }
  return { word: undefined, quiet: held ? null : quiet }
}
