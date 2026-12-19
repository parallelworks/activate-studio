import { useEffect, useState, useSyncExternalStore } from 'react'
import { isClaudeModel } from '@parallelworks/code'
import { useEngine } from '../chatEngine'
import { type NewChatPick, onPick, pickedModel } from './newChatPick'
import { type MachineFacts, onStart, startOf } from './newChatStart'

/** A model ACTIVATE lists (provider:upstream/name), the same on any machine. */
const PLATFORM_MODEL = /^[^:/]+:[^/]*\//

/** Whether another machine runs a model chosen before: Claude's only with
 *  Claude Code there, and not one some machine has of its own. */
export function runsThere(model: string, on: MachineFacts): boolean {
  return isClaudeModel(model) ? !!(on.claudeCodeAllowed && on.claudeInstalled) : PLATFORM_MODEL.test(model)
}

/**
 * The model a new pw code chat's first message goes to: the one picked in
 * its composer, else the one the person chose last, else the one Settings
 * names, from what the Studio said of the chat (chatEngine.ts). '' where pw
 * code decides. The composer's picker and the status panel's Model card show it.
 */
export function useNewChatModel(conversationId: string | null): { model: string; pick: NewChatPick | undefined } {
  const info = useEngine(conversationId).info
  const [pick, setPick] = useState(() => pickedModel(conversationId))
  useEffect(() => {
    setPick(pickedModel(conversationId))
    return onPick(() => setPick(pickedModel(conversationId)))
  }, [conversationId])
  const chosen = useSyncExternalStore(onStart, () => startOf(conversationId)).machine
  const last = info?.lastModel || '', set = info?.model || ''
  const runs = (model: string) => !!model && (!chosen || runsThere(model, chosen))
  // What Settings names is the administrator's word for any machine but one
  // that cannot run Claude's.
  const start = runs(last) ? last : set && (!isClaudeModel(set) || runs(set)) ? set : ''
  return { model: pick?.model || start, pick }
}
