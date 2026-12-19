import { startEffortPreference } from '@parallelworks/piko'
import { EFFORT_WORDS } from '../labelScope'

// The model a new pw code chat runs on, picked in its composer before the
// first message (NewChatModel.tsx). The first message carries it, and the
// Studio makes the chat's session with it (server-go chat, pwcodeSession);
// a chat whose session exists picks in the session's own composer.

export interface NewChatPick { model: string; allocation?: string | null }

/** The key of a chat that has no conversation yet. */
export const NEW_CHAT = ''

const picks = new Map<string, NewChatPick>()
const EVENT = 'ade-pwcode-new-model'

export function pickedModel(conversationId: string | null | undefined): NewChatPick | undefined {
  return picks.get(conversationId ?? NEW_CHAT) ?? (conversationId ? picks.get(NEW_CHAT) : undefined)
}

/** Sets the pick, or a part of it (the allocation alone, say). */
export function pickModel(conversationId: string | null | undefined, change: Partial<NewChatPick>): void {
  const key = conversationId ?? NEW_CHAT
  picks.set(key, { model: '', ...picks.get(key), ...change })
  window.dispatchEvent(new CustomEvent(EVENT))
}

/** Keeps the person's pick for their next new chats, in any browser (server-go
 *  chat, pwcodelast.go), as it is made: a page loaded again before the first
 *  message starts with it. machine is the one the chat is set to start on.
 *  Nothing is said of a failure: the first message carries the pick anyway. */
export async function rememberPick(pick: NewChatPick, machine: string): Promise<boolean> {
  if (!pick.model) return false
  try {
    const r = await fetch('/api/chat/pwcode/model', {
      method: 'PUT', keepalive: true, headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model: pick.model, ...(pick.allocation != null ? { allocation: pick.allocation } : {}), machine }),
    })
    return r.ok
  } catch { return false }
}

/** Forgets the pick: the chat is to start on another machine, which does
 *  not run it. */
export function clearModelPick(conversationId: string | null | undefined): void {
  picks.delete(conversationId ?? NEW_CHAT)
  window.dispatchEvent(new CustomEvent(EVENT))
}

/** The effort new pw code sessions start at, kept by the slider
 *  (code/parts.tsx); '' is pw code's own. */
function startEffort(): string {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(`studio.code.${startEffortPreference.key}`) ?? '""')
    return typeof v === 'string' && Object.hasOwn(EFFORT_WORDS, v) ? v : ''
  } catch { return '' }
}

/** What a message to the Studio carries for the session it makes: the
 *  pick of a chat with no conversation yet moves to the one it gets. */
export function firstMessagePick(conversationId: string | null | undefined): { pwcodeModel?: string; pwcodeAllocation?: string | null; pwcodeEffort?: string } {
  const level = startEffort()
  const effort = level ? { pwcodeEffort: level } : {}
  const p = pickedModel(conversationId)
  if (!p?.model) return effort
  if (conversationId && !picks.has(conversationId)) {
    picks.set(conversationId, p)
    picks.delete(NEW_CHAT)
  }
  return { pwcodeModel: p.model, ...(p.allocation !== undefined ? { pwcodeAllocation: p.allocation } : {}), ...effort }
}

export function onPick(cb: () => void): () => void {
  window.addEventListener(EVENT, cb)
  return () => window.removeEventListener(EVENT, cb)
}
