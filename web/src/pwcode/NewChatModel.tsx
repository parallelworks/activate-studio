import { useEffect, useState, useSyncExternalStore } from 'react'
import { isClaudeModel, type PwCodePicker } from '@parallelworks/code'
import { type BoundSetting, PermissionPicker } from '@parallelworks/ui/ai'
import { AgentModelControls } from '../code/AgentModelControls'
import { useStartEffort } from '../code/parts'
import { EffortPicker } from '../components/EffortPicker'
import { HarnessAgentPicker } from '../components/HarnessAgentPicker'
import { pwCode } from './api'
import { engineInfo, useEngine } from '../chatEngine'
import { onPick, pickModel, pickedModel } from './newChatPick'
import { limitsOf, type MachineFacts, modeOf, onStart, setMode, startOf, STUDIO_MACHINE } from './newChatStart'
import { usePlatformModels } from './session/usePlatformModels'
import { PwCodeWords } from './PWCodeSession'

/** A model ACTIVATE lists (provider:upstream/name), the same on any machine. */
const PLATFORM_MODEL = /^[^:/]+:[^/]*\//

/**
 * pw code's model picker and effort in a new pw code chat, before its first message:
 * until then the chat has no session, whose own composer picks its model,
 * and the composer's picker sets the Studio assistant's model only, so it
 * is hidden while pw code answers. It lists what the session would run on
 * (the platform's models pw code can run, and Claude's where the machine it
 * starts on runs Claude Code), starting from the model Settings names, else the one
 * the person chose last, and the first message carries the pick
 * (newChatPick.ts). The effort is the one new sessions start at, which the Code page's start sets too.
 * The permission mode is this chat's: it starts read-only, the most
 * restrictive, and offers the modes up to the remote permission ceiling of
 * the machine the chat starts on (pw code daemon status names it), where
 * the start's listing has said what that is (newChatStart.ts).
 */
export function NewChatModel({ conversationId }: { conversationId: string | null }) {
  const [machine, setMachine] = useState<MachineFacts>({})
  // The model Settings names, or the one the person chose last, from what
  // the Studio said of this chat (chatEngine.ts; the chat bar's engine menu
  // reads it).
  const info = useEngine(conversationId).info
  const set = info?.model || info?.lastModel || ''
  useEffect(() => {
    let gone = false
    fetch('/api/code/sessions').then(r => (r.ok ? r.json() : null))
      .then((d: { machines?: MachineFacts[] } | null) => { if (!gone) setMachine(d?.machines?.find(m => m.id === STUDIO_MACHINE) ?? {}) })
      .catch(() => {})
    void engineInfo(conversationId)
    return () => { gone = true }
  }, [conversationId])
  const [pick, setPick] = useState(() => pickedModel(conversationId))
  useEffect(() => {
    setPick(pickedModel(conversationId))
    return onPick(() => setPick(pickedModel(conversationId)))
  }, [conversationId])
  const platform = usePlatformModels()
  // The machine the chat is set to start on, whose models these are.
  const chosen = useSyncExternalStore(onStart, () => startOf(conversationId)).machine
  const mode = useSyncExternalStore(onStart, () => modeOf(conversationId))
  const limits = useSyncExternalStore(onStart, () => limitsOf(chosen?.id ?? STUDIO_MACHINE))
  const on = chosen ?? machine
  const claudeReady = !!(on.claudeCodeAllowed && on.claudeInstalled)
  const [panel, setPanel] = useState<PwCodePicker>(null)
  const { saved: effort, remember: rememberEffort } = useStartEffort()
  // Another machine runs Claude's models only with Claude Code, and not one
  // last chosen that a machine has of its own.
  const runs = !chosen || (isClaudeModel(set) ? claudeReady : !!info?.model || PLATFORM_MODEL.test(set))
  const shown = pick?.model || (runs ? set : '')
  const model: BoundSetting = { value: shown || null, onChange: v => pickModel(conversationId, { model: v }) }
  // An allocation chosen goes with the model shown, or the one just picked.
  const billed = pick?.allocation ?? (!pick?.model && shown && shown === info?.lastModel ? info.lastAllocation || null : null)
  const allocation: BoundSetting = { value: billed, onChange: v => pickModel(conversationId, { model: pickedModel(conversationId)?.model || shown, allocation: v }) }
  return (
    <span className="pwcode-new-model" data-testid="pwcode-new-model">
      <AgentModelControls key={chosen?.id ?? STUDIO_MACHINE} api={pwCode} platform={platform} machine={chosen?.id ?? STUDIO_MACHINE}
        claudeReady={claudeReady} canStart
        model={model} effort={{ value: effort, onChange: rememberEffort, disabled: false }} allocation={allocation} account={undefined} panel={panel} onPanelChange={setPanel} />
      {limits && (
        <span className="pwcode-new-mode" data-testid="pwcode-new-mode">
          <PermissionPicker mode={mode} ceiling={limits.ceiling} accepted={limits.accepted} onPick={m => setMode(conversationId, m)} />
        </span>
      )}
    </span>
  )
}

/** What answers the open chat: the chat bar's engine menu marks the canvas
 *  with it (PWCodeEngine.tsx). '' where it shows no menu. */
function useCanvasEngine(): string {
  const read = () => document.querySelector('.chat-canvas')?.getAttribute('data-engine') ?? ''
  const [on, setOn] = useState(read)
  useEffect(() => {
    setOn(read())
    const canvas = document.querySelector('.chat-canvas')
    if (!canvas) return
    const mo = new MutationObserver(() => setOn(read()))
    mo.observe(canvas, { attributes: true, attributeFilter: ['data-engine'] })
    return () => mo.disconnect()
  }, [])
  return on
}

/** Whether pw code answers the open chat. */
export function useAnsweredByPWCode(): boolean {
  return useCanvasEngine() === 'pwcode'
}

/** What the composer has beside the model picker: pw code's model and effort
 *  in a pw code chat with no session yet, the Studio assistant's effort in
 *  one it answers, and an outside harness's effort and agent in one that
 *  answers. A session's own composer has its own. */
export function ComposerEngineSlot({ conversationId, hasSession }: { conversationId: string | null; hasSession: boolean }) {
  const engine = useCanvasEngine()
  const harness = useEngine(conversationId).info?.harnesses?.find(h => h.id === engine)
  if (engine !== 'pwcode') return <>
    <EffortPicker conversationId={conversationId} />
    {harness && <HarnessAgentPicker harness={harness} conversationId={conversationId} />}
  </>
  return hasSession ? null : <PwCodeWords><NewChatModel conversationId={conversationId} /></PwCodeWords>
}
