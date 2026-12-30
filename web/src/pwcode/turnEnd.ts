import type { ChatMessage } from '@parallelworks/ui/ai'
import { tookTime } from '../workedFor'

type Part = NonNullable<ChatMessage['parts']>[number]

/** The line piko ends a turn with, "✻ Worked for 12s · done 3:12 PM" (its
 *  verb varies). One that also says what goes on, such as a background
 *  command still running, does not match and stays in the thread. */
const LINE = /^✻ \S+ for (.+?) · done ([^·]+)$/

const ending = (p: Part): string | null => {
  if (p.kind !== 'notice' || !('turnEnd' in p) || typeof p.text !== 'string') return null
  const m = LINE.exec(p.text)
  if (!m) return null
  const at = m[2]!.trim()
  return tookTime(m[1]!) ? `Worked for ${m[1]}, done ${at}` : `Done ${at}`
}

/** Whether the list ends on a reply whose turn has ended, with its line:
 *  that one stays in view (styles.css, data-ended). */
export const endedLast = (list: readonly ChatMessage[] | undefined): boolean => {
  const last = list?.at(-1)
  return !!last && last.role !== 'user' && !!last.parts?.some(p => ending(p))
}

/** A session's messages without the line under each reply that says how
 *  long it took and when it ended: that goes with the reply's details,
 *  beside its model, which show as the pointer or the focus is on it. The
 *  list itself where nothing changed. */
export function withoutTurnEnds<L extends readonly ChatMessage[] | undefined>(list: L): L {
  if (!list?.some(m => m.role !== 'user' && m.parts?.some(p => ending(p)))) return list
  return list.flatMap(m => {
    const said = m.role === 'user' ? [] : (m.parts ?? []).map(ending).filter((s): s is string => !!s)
    if (!said.length) return [m]
    const parts = m.parts!.filter(p => !ending(p))
    // Nothing but the line: there is no reply to hang it on.
    if (!parts.length && !m.content) return []
    return [{ ...m, parts, model: [m.model, said.at(-1)].filter(Boolean).join(' · ') }]
  }) as unknown as L
}
