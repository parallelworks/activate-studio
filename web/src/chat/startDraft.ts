/**
 * The words of a new chat's first message, once the chat has them, are not
 * the start screen's draft. ui's ChatInput puts the words of a message that
 * failed back where they were sent from, and for a first message that is the
 * start screen, under its stored draft: every New chat then opened with them,
 * after Retry had sent them, and after a restart, and what was typed joined
 * onto them. The Studio keeps a message as soon as its stream opens, sent or
 * not (a message piko did not take has the chat's Not sent card), so from
 * then on its words are the chat's: a start screen draft holding just those
 * words is forgotten, as a New chat opens, as the page loads, and just after
 * the message ends. A message that never reached the Studio is in no chat,
 * and stays in the start screen's box, as before.
 */

/** ui's ChatInput's stored draft of the start screen (its chatDraft). */
const START_DRAFT = 'aiChatDraft:new'
/** The first messages the Studio kept, by their words. */
const KEPT = 'studioSentFromStart'
/** How many are kept, and for how long. */
const MOST = 20
const DAYS_MS = 7 * 24 * 60 * 60 * 1000

interface Sent { text: string; at: number }

function readSent(now = Date.now()): Sent[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEPT) ?? '[]') as unknown
    return Array.isArray(v) ? v.filter((s): s is Sent => typeof s?.text === 'string' && typeof s?.at === 'number' && now - s.at <= DAYS_MS) : []
  } catch {
    return []
  }
}

/** The start screen's stored draft, as ui's chatDraft keeps it: JSON with
 *  its text, or the bare text of older versions. */
function startDraftText(): string | null {
  let raw: string | null
  try { raw = localStorage.getItem(START_DRAFT) } catch { return null }
  if (raw === null) return null
  try {
    const d = JSON.parse(raw) as { text?: unknown }
    if (d && typeof d === 'object' && typeof d.text === 'string') return d.text
  } catch { /* the bare text */ }
  return raw
}

/** The start screen's stored draft, where it holds the words of a first
 *  message a chat has kept, goes. */
export function forgetSentStartDraft(): void {
  const text = startDraftText()?.trim()
  if (!text) return
  if (readSent().some(s => s.text === text)) {
    try { localStorage.removeItem(START_DRAFT) } catch { /* no storage */ }
  }
}

/** The Studio kept a new chat's first message (its stream opened): its
 *  words are the chat's from now on. */
export function keptFromStart(text: string): void {
  const t = text.trim()
  if (!t) return
  const now = Date.now()
  const sent = [...readSent(now).filter(s => s.text !== t), { text: t, at: now }].slice(-MOST)
  try { localStorage.setItem(KEPT, JSON.stringify(sent)) } catch { /* no storage */ }
}

/** As the message ends: ui puts a failed message's words back once the
 *  send has failed, a moment after the stream ends. */
export function forgetSoon(): void {
  for (const ms of [0, 250, 1000]) setTimeout(forgetSentStartDraft, ms)
}

/** Chats made on this page whose first message is still to go. */
const fresh = new Set<string>()

/** A chat was made here (the adapter's create): made from the start screen. */
export function madeFromStart(conversationId: string): void {
  fresh.add(conversationId)
}

/** Whether this message is the first of a chat made from the start screen
 *  on this page, taken once. */
export function firstFromStart(conversationId: string | null | undefined): boolean {
  return !!conversationId && fresh.delete(conversationId)
}

// A draft left from before (the page closed with it, or a version without
// this) is forgotten as the page loads.
if (typeof window !== 'undefined') forgetSentStartDraft()
