import { useEffect, useState, useSyncExternalStore } from 'react'
import { Button } from '@parallelworks/ui'
import type { PwCodePanel } from '@parallelworks/piko'
import { type BoundSetting, PermissionPicker } from '@parallelworks/ui/ai'
import { AgentModelControls } from '../code/AgentModelControls'
import { useStartEffort } from '../code/parts'
import { StudioModelControl } from '../components/StudioModelControl'
import { HarnessAgentPicker } from '../components/HarnessAgentPicker'
import { pwCode } from './api'
import { type EndpointModel, endpointModelsRead, useEndpointModels } from './endpoints'
import { engineInfo, readEngine, useEngine } from '../chatEngine'
import { type NewChatPick, pickModel, pickedModel, rememberPick } from './newChatPick'
import { type MachineFacts, modeOf, onStart, setMode, shownLimits, startOf, STUDIO_MACHINE } from './newChatStart'
import { LimitNote } from './LimitNote'
import { useOnlyHeldModel, usePlatformModels } from './session/usePlatformModels'
import { PwCodeWords } from './PWCodeSession'
import { useNewChatModel } from './useNewChatModel'
import { setPikoListed } from './ownModel'

/**
 * pw code's model picker and effort in a new pw code chat, before its first message:
 * until then the chat has no session, whose own composer picks its model,
 * and the composer's picker sets the Studio assistant's model only, so it
 * is hidden while pw code answers. It lists what the session would run on
 * (the platform's models pw code can run, and Claude's where the machine it
 * starts on runs Claude Code), starting from the model the person chose last, else
 * the one Settings names. The first message carries the pick (newChatPick.ts),
 * which is kept for the next new chats as it is made. The effort is the one new sessions start at, which the Code page's start sets too.
 */
export function NewChatModel({ conversationId }: { conversationId: string | null }) {
  const [machine, setMachine] = useState<MachineFacts>({})
  const info = useEngine(conversationId).info
  useEffect(() => {
    let gone = false
    fetch('/api/code/sessions').then(r => (r.ok ? r.json() : null))
      .then((d: { machines?: MachineFacts[] } | null) => { if (!gone) setMachine(d?.machines?.find(m => m.id === STUDIO_MACHINE) ?? {}) })
      .catch(() => {})
    void engineInfo(conversationId)
    return () => { gone = true }
  }, [conversationId])
  const { model: shown, pick } = useNewChatModel(conversationId)
  // Only the Studio's own endpoint answers now (piko for the ACTIVATE
  // account does not): ACTIVATE's group is the one line that says why, and
  // its models come back when that goes (usePlatformModels).
  const activateWhy = info?.activateWhy || ''
  const platform = usePlatformModels(activateWhy)
  const endpoints = useEndpointModels()
  // The machine the chat is set to start on, whose models these are.
  const chosen = useSyncExternalStore(onStart, () => startOf(conversationId)).machine
  const on = chosen ?? machine
  const claudeReady = !!(on.claudeCodeAllowed && on.claudeInstalled)
  // What piko itself lists here: ACTIVATE's models it runs and its own
  // list's, which may hold an endpoint the person set in piko before the
  // Studio. The empty state goes by that count (ChatView), not by the
  // Studio assistant's models.
  const platformCount = platform?.models?.length ?? 0
  const listsRead = endpointModelsRead(endpoints) && !platform?.isLoading
  const pikoCount = listsRead ? platformCount + endpoints.models.length : -1
  useEffect(() => { setPikoListed(pikoCount) }, [pikoCount])
  useEffect(() => () => setPikoListed(-1), [])
  // No model is set and there is one to choose: it is chosen, ACTIVATE's
  // or the one of piko's own list, as the Studio's endpoint's is. Those a
  // machine's own agent runs are several, so it must be known to run none first.
  const ownOnly = listsRead && platformCount === 0 && endpoints.models.length === 1 && !shown && !pick?.model ? endpoints.models[0].id : ''
  const only = useOnlyHeldModel() || ownOnly
  const alone = only && on.id && !claudeReady ? only : ''
  useEffect(() => { if (alone) pickModel(conversationId, { model: alone }) }, [alone, conversationId])
  const [panel, setPanel] = useState<PwCodePanel | null>(null)
  // The list opened asks afresh whether ACTIVATE's piko answers, not what
  // the Studio kept of that, so a page left open since it stopped
  // answering learns it at this read.
  const openModels = (open: boolean) => {
    setPanel(open ? 'models' : null)
    if (open) void readEngine(conversationId, false, true)
  }
  const { saved: effort, remember: rememberEffort } = useStartEffort()
  const choose = (change: Partial<NewChatPick>) => {
    pickModel(conversationId, change)
    const made = pickedModel(conversationId)
    if (made) void rememberPick(made, chosen?.id ?? STUDIO_MACHINE).then(kept => { if (kept) void readEngine(conversationId) })
  }
  const model: BoundSetting = { value: shown || null, onChange: v => choose({ model: v }) }
  // An allocation chosen goes with the model shown, or the one just picked.
  const billed = pick?.allocation ?? (!pick?.model && shown && shown === info?.lastModel ? info.lastAllocation || null : null)
  const allocation: BoundSetting = { value: billed, onChange: v => choose({ model: pickedModel(conversationId)?.model || shown, allocation: v }) }
  return (
    <span className="pwcode-new-model" data-testid="pwcode-new-model">
      <AgentModelControls key={chosen?.id ?? STUDIO_MACHINE} api={pwCode} platform={platform} machine={chosen?.id ?? STUDIO_MACHINE} machineName={on.name}
        claudeReady={claudeReady} canStart
        model={model} effort={{ value: effort, onChange: rememberEffort, disabled: false }} allocation={allocation} account={undefined} endpoints={endpoints} panel={panel} onPanelChange={openModels} />
      {activateWhy && <ActivateDown why={activateWhy} shown={shown} models={endpoints.models} onUse={id => choose({ model: id })} />}
    </span>
  )
}

/** What piko may do in a new chat without asking, on the line under the
 *  message box: this chat's, held to the remote permission ceiling of the
 *  machine it starts on (pw code daemon status names it). Nothing until the
 *  start's listing has said what that is (newChatStart.ts). */
export function NewChatMode({ conversationId, machine, machineName }: { conversationId: string | null; machine: string; machineName?: string }) {
  const mode = useSyncExternalStore(onStart, () => modeOf(conversationId))
  const limits = useSyncExternalStore(onStart, () => shownLimits(conversationId))
  if (!limits) return null
  return (
    <span className="pwcode-new-mode" data-testid="pwcode-new-mode">
      <PermissionPicker mode={mode} ceiling={limits.ceiling} accepted={limits.accepted} onPick={m => setMode(conversationId, m)} />
      <LimitNote machine={machine} machineName={machineName} ceiling={limits.ceiling} accepted={limits.accepted} />
    </span>
  )
}

/** The line a new chat on an ACTIVATE model has while only the Studio's own
 *  endpoint answers: why, and a press that sets the picker to the
 *  endpoint's model, leaving what is typed in the box, and puts the
 *  cursor back in it. Nothing is sent until the person sends it. */
function ActivateDown({ why, shown, models, onUse }: { why: string; shown: string; models: EndpointModel[]; onUse: (id: string) => void }) {
  const ours = models.find(m => m.ours)
  if (models.some(m => m.id === shown)) return null
  return (
    <span className="pwcode-activate-down" role="status" data-testid="pwcode-activate-down">
      {why}
      {ours && <Button size="sm" variant="secondary" data-testid="pwcode-use-endpoint" onClick={e => { const box = e.currentTarget.closest('.chat-composer')?.querySelector<HTMLTextAreaElement>('textarea:not([disabled])'); onUse(ours.id); box?.focus() }}>Use {ours.model} on your endpoint</Button>}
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

/** The composer's one control for the model and the effort: pw code's
 *  in a pw code chat with no session yet, the Studio assistant's in
 *  one it answers, and an outside harness's and its agent in one that
 *  answers. A session's own composer has its own. */
export function ComposerEngineSlot({ conversationId, hasSession }: { conversationId: string | null; hasSession: boolean }) {
  const engine = useCanvasEngine()
  const harness = useEngine(conversationId).info?.harnesses?.find(h => h.id === engine)
  if (engine !== 'pwcode') return <>
    <StudioModelControl conversationId={conversationId} />
    {harness && <HarnessAgentPicker harness={harness} conversationId={conversationId} />}
  </>
  return hasSession ? null : <PwCodeWords><NewChatModel conversationId={conversationId} /></PwCodeWords>
}
