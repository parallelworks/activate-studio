import { useEffect, useState, useSyncExternalStore } from 'react'
import { isClaudeModel } from '@parallelworks/code'
import { useEngine } from '../chatEngine'
import { type NewChatPick, onPick, pickedModel } from './newChatPick'
import { onStart, startOf } from './newChatStart'

/** A model ACTIVATE lists (provider:upstream/name), the same on any machine. */
const PLATFORM_MODEL = /^[^:/]+:[^/]*\//

/**
 * The model a new pw code chat's first message goes to: the one picked in
 * its composer, else the one Settings names or the person chose last, from
 * what the Studio said of the chat (chatEngine.ts). '' where pw code
 * decides. The composer's picker and the status panel's Model card show it.
 */
export function useNewChatModel(conversationId: string | null): { model: string; pick: NewChatPick | undefined } {
  const info = useEngine(conversationId).info
  const [pick, setPick] = useState(() => pickedModel(conversationId))
  useEffect(() => {
    setPick(pickedModel(conversationId))
    return onPick(() => setPick(pickedModel(conversationId)))
  }, [conversationId])
  const chosen = useSyncExternalStore(onStart, () => startOf(conversationId)).machine
  const set = info?.model || info?.lastModel || ''
  // Another machine runs Claude's models only with Claude Code, and not one
  // last chosen that a machine has of its own.
  const runs = !chosen || (isClaudeModel(set) ? !!(chosen.claudeCodeAllowed && chosen.claudeInstalled) : !!info?.model || PLATFORM_MODEL.test(set))
  return { model: pick?.model || (runs ? set : ''), pick }
}
