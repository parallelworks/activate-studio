/**
 * Voice mode: at most one spoken conversation, on the chat that was open
 * when it started (or on the chat its first request makes, when none was).
 * The composer's Voice button starts and ends it, and the bar over the
 * composer shows it (components/VoiceMode.tsx). Opening another chat ends
 * it; the chat it was on stays an ordinary chat to type in.
 */

import { useSyncExternalStore } from 'react'
import { askChat, currentAnswerer, onAnswerers, openConversation, speakable, voiceInstructions } from './answer'
import { VoiceSession } from './session'

export interface VoiceMode {
  session: VoiceSession
  /** The chat it talks in; null until the first request makes one. */
  conversationId: string | null
}

let mode: VoiceMode | null = null
const listeners = new Set<() => void>()
const notify = () => { for (const fn of listeners) fn() }

function subscribe(fn: () => void): () => void {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}

/** The voice mode running, or the one that just ended with something to
 *  say; null otherwise. */
export function useVoiceMode(): VoiceMode | null {
  return useSyncExternalStore(subscribe, () => mode)
}

export function voiceMode(): VoiceMode | null { return mode }

/** Starts voice mode on the open chat. Call it from the click that asks
 *  for it: the speaker may only start from one. */
export function startVoiceMode(): VoiceSession {
  endVoiceMode()
  const a = currentAnswerer()
  const session = new VoiceSession({
    instructions: voiceInstructions(a?.messages ?? []),
    answer: async ask => speakable(await askChat(ask.heard || ask.request, ask.signal)),
  })
  mode = { session, conversationId: a?.conversationId ?? null }
  session.subscribe(v => {
    // A conversation that ended by itself with nothing to say goes away.
    if (mode?.session === session && v.phase === 'ended' && !v.message) clearVoiceMode()
  })
  notify()
  void session.start()
  return session
}

/** Ends voice mode. */
export function endVoiceMode() {
  const m = mode
  if (!m) return
  mode = null
  m.session.stop()
  notify()
}

/** Takes away a conversation that ended with a message, once read. */
export function clearVoiceMode() {
  if (!mode) return
  if (mode.session.active) mode.session.stop()
  mode = null
  notify()
}

/** How long the open chat may differ from voice mode's before it ends:
 *  a new pw code chat passes from one composer to the other. */
const LEAVE_MS = 2000
let leaving: number | undefined

onAnswerers(() => {
  const m = mode
  if (!m || !m.session.active) return
  const open = openConversation()
  if (open && !m.conversationId) {
    mode = { ...m, conversationId: open }
    notify()
    return
  }
  if (open === m.conversationId) {
    window.clearTimeout(leaving)
    leaving = undefined
    return
  }
  if (leaving === undefined) {
    leaving = window.setTimeout(() => {
      leaving = undefined
      if (mode === m && openConversation() !== m.conversationId) endVoiceMode()
    }, LEAVE_MS)
  }
})
