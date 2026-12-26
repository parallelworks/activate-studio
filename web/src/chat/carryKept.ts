import { readDraft } from '@parallelworks/ui/ai'
import type { KeptIn } from '../chatGone'

/** ui's ChatInput keeps a box's unsent text under aiChatDraft:<its key>
 *  (its chatDraft; only readDraft is exported), as JSON with its age. */
const DRAFT = 'aiChatDraft:'
const MOST = 10_000

/**
 * The page moves from a chat no longer on the Studio to the new chat its
 * message was kept in (chatGone.ts KEPT_IN_EVENT): what was typed in the
 * old chat's box meanwhile goes to the new chat's box, where that holds
 * nothing, and is no longer the old box's. The words of the kept message,
 * which ui may have put back in the box, are left out: the new chat holds
 * that message already. The old box is the chat's piko session view's
 * where the chat showed one (session), else its own thread's.
 */
export function carryTypedOnMove(kept: KeptIn, session?: string): void {
  if (!kept.from) return
  const from = [...(session ? [`agents:${session}`] : []), kept.from].find(k => readDraft(k).trim())
  if (!from || readDraft(kept.to).trim()) return
  const typed = withoutKept(readDraft(from), kept.text)
  try {
    // Written to the new box first: the old one goes only once the new one
    // reads back (storage full, or words over the composer's limit, leave
    // them where they were), or where it held only the kept words.
    if (typed) {
      if (typed.length > MOST) return
      localStorage.setItem(DRAFT + kept.to, JSON.stringify({ text: typed, savedAt: Date.now() }))
      if (readDraft(kept.to) !== typed) return
    }
    localStorage.removeItem(DRAFT + from)
  } catch { /* no storage: the words stay where they were */ }
}

/** The box's text less the kept message's words where ui put them back in
 *  front of what was typed (its joinTakenBack: the two, a blank line
 *  between). */
function withoutKept(box: string, text: string | undefined): string {
  const t = text?.trim()
  if (!t) return box.trim()
  const b = box.trim()
  if (b === t) return ''
  return b.startsWith(`${t}\n\n`) ? b.slice(t.length).trim() : b
}
