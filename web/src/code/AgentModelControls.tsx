import { lastModelPreference, type PwCodeApi, type PwCodePanel, type PwCodePlatformModelList, useLastModelPreference, useModelPicker } from '@parallelworks/piko'
import { Combobox } from '@parallelworks/ui'
import { AllocationSelector, type BoundSetting, EffortPicker, useChat, useChatConfig } from '@parallelworks/ui/ai'
import { ChevronDownIcon } from '@parallelworks/ui/icons'
import { describeError } from '../pwcode/describeError'
import { useSavedPreference } from './parts'

/** The model last chosen for a new session, kept in this browser. */
export function useLastAgentModel() {
  return useLastModelPreference(useSavedPreference(lastModelPreference))
}

/** The package's choice that opens the Claude accounts. */
const ACCOUNTS = 'claude-code-accounts'

/**
 * The picker's entries with Claude's group named for what its models run on,
 * the machine's own Claude Code account and not ACTIVATE, so a search for
 * "claude code" or the machine finds them too. Its accounts choice is left
 * out where nothing opens for it.
 */
export function claudeNamed(entries: ReturnType<typeof useModelPicker>['entries'], machineName: string | undefined, accounts: boolean): typeof entries {
  return entries.map(e => {
    if (!('items' in e) || !e.items.some(i => i.value === ACCOUNTS)) return e
    return { ...e, label: machineName ? `Claude Code on ${machineName}` : 'Claude Code', items: accounts ? e.items : e.items.filter(i => i.value !== ACCOUNTS) }
  })
}

/**
 * The model, effort and allocation a session runs with, chosen as PW Code
 * on the web chooses them (its AgentModelControls, without the Claude
 * account chip): the platform's models from `platform`, else from the
 * surrounding ChatProvider's adapter (useChat), and Claude's models from the machine where it runs
 * Claude Code, through api. Used by the Code page's start and a pw code
 * chat's session composer.
 */
export function AgentModelControls({ api, platform, machine, machineName, sessionId, claudeReady, canStart, model, modelNames, effort, allocation, account, panel, onPanelChange, onAccounts }: {
  /** The client whose claude-code/models route the picker reads. */
  api: Pick<PwCodeApi, 'useClaudeModels' | 'useAntigravityModels'>
  /** The platform models pw code can run, in place of the surrounding
   *  ChatProvider's: a chat's are the Studio's, which may
   *  be an OpenAI-compatible endpoint's that pw code cannot use. */
  platform?: PwCodePlatformModelList | undefined
  machine: string
  /** Its name, which the group of its Claude models says. */
  machineName?: string | undefined
  sessionId?: string | undefined
  /** The machine runs Claude Code and allows it. */
  claudeReady: boolean
  canStart: boolean
  model: BoundSetting
  modelNames?: Readonly<Record<string, string>> | undefined
  /** Left out where the composer has its own effort control. */
  effort?: BoundSetting | undefined
  allocation: BoundSetting
  /** The Claude account Claude's models are listed for. */
  account: string | undefined
  /** Which picker is open: 'models' is this one's. */
  panel: PwCodePanel | null
  onPanelChange: (open: boolean) => void
  /** Opens the Claude account panel, where the host has one. */
  onAccounts?: () => void
}) {
  const { models, providerIssues, refreshModels, isLoadingModels, modelsError, currentUser } = useChat()
  const { strings } = useChatConfig()
  const { remember } = useLastAgentModel()
  const picker = useModelPicker(api, {
    machine,
    sessionId,
    claudeReady,
    // Antigravity is not offered: the Studio passes no Antigravity route on
    // and does not start a session on one of its models, so the picker
    // neither asks the machine for them nor lists them.
    antigravityReady: false,
    canStart,
    account,
    open: panel === 'models',
    model,
    allocation,
    platform: platform ?? { models, providerIssues, isLoading: isLoadingModels, error: modelsError, refresh: refreshModels },
    reader: currentUser?.username ?? '',
    names: modelNames,
    errorMessage: describeError,
    remember,
    onAccounts: onAccounts ?? (() => {}),
  })
  return (
    <>
      <Combobox
        items={claudeNamed(picker.entries, machineName, !!onAccounts)}
        value={model.value}
        disabled={model.disabled}
        open={panel === 'models'}
        onOpenChange={open => {
          if (open) picker.opened()
          onPanelChange(open)
        }}
        onValueChange={value => picker.pick(value ?? '')}
        aria-label={strings.modelPicker.choose}
        placeholder={strings.modelPicker.search}
        trigger={
          <button type="button" data-testid="agents-model-chip" className="code-setting-chip">
            <span className="code-chip-label">{picker.label}</span>
            <ChevronDownIcon className="code-chip-caret" aria-hidden />
          </button>
        }
      />
      {effort && <EffortPicker effort={effort.value} onPick={effort.onChange} disabled={effort.disabled} className="code-setting-chip code-effort-chip" />}
      {picker.allocation && <AllocationSelector model={model.value} allocation={picker.allocation} />}
    </>
  )
}
