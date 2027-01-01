import { lastModelPreference, type PwCodeApi, type PwCodePanel, type PwCodePlatformModelList, useLastModelPreference, useModelPicker } from '@parallelworks/piko'
import { Combobox } from '@parallelworks/ui'
import { AllocationSelector, type BoundSetting, useChat, useChatConfig } from '@parallelworks/ui/ai'
import { DEFAULT_EFFORT, EFFORT_LEVELS } from '@parallelworks/ui/ai/headless'
import { ChevronDownIcon } from '@parallelworks/ui/icons'
import { describeError } from '../pwcode/describeError'
import { type EndpointModels, endpointGroups, endpointLabel, notServed, refreshEndpointModels } from '../pwcode/endpoints'
import { NOT_OFFERED } from '../pwcode/modelGone'

/** The platform's models, whose refresh reads piko's list again too. */
function withEndpoints<P extends { refresh: () => void }>(p: P): P {
  return { ...p, refresh: () => { p.refresh(); void refreshEndpointModels() } }
}
import { useSavedPreference } from './parts'
import { effortGroup, effortOf, MODEL_SEARCH, modelAndEffort, openAtTop } from './effortGroup'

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
 * The entries with the platform's empty group saying why it is empty in
 * the list's own words, where it failed with some: ACTIVATE's line while
 * piko for the account does not answer (usePlatformModels), or why its
 * list could not be read, in place of the package's general one.
 */
export function platformSaid(entries: ReturnType<typeof useModelPicker>['entries'], list: Pick<PwCodePlatformModelList, 'models' | 'error'>): typeof entries {
  const said = list.models.length === 0 && list.error ? describeError(list.error) : ''
  if (!said) return entries
  let done = false
  return entries.map(e => {
    if (done || !('items' in e) || e.items.length) return e
    done = true
    return { ...e, description: said }
  })
}

/**
 * The model and effort a session runs with, in one control whose menu has
 * both, and the allocation that pays for it, else chosen as PW Code on the
 * web chooses them (its AgentModelControls, without the account chip): the platform's models from `platform`, else from the
 * surrounding ChatProvider's adapter (useChat), and Claude's models from the machine where it runs
 * Claude Code, through api. Used by the Code page's start and a pw code
 * chat's session composer.
 */
export function AgentModelControls({ api, platform, machine, machineName, sessionId, claudeReady, canStart, model, modelNames, effort, allocation, account, panel, onPanelChange, onAccounts, endpoints, onEndpoint, onPick }: {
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
  /** Left out where there is none to choose. */
  effort?: BoundSetting | undefined
  allocation: BoundSetting
  /** The Claude account Claude's models are listed for. */
  account: string | undefined
  /** Which picker is open: 'models' is this one's. */
  panel: PwCodePanel | null
  onPanelChange: (open: boolean) => void
  /** Opens the Claude account panel, where the host has one. */
  onAccounts?: () => void
  /** The models of piko's own list of endpoints, listed under each
   *  endpoint's host, below ACTIVATE's. */
  endpoints?: EndpointModels | undefined
  /** The session is the Studio's piko for endpoints': the chip names its
   *  model with the endpoint's host, where its text goes; in the account's
   *  piko, with its entry's name. */
  onEndpoint?: boolean
  /** Takes a pick first; true where it did, so the picker does nothing
   *  more (a chat that moves to another model's owner says so first). */
  onPick?: ((value: string) => boolean) | undefined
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
    // Refresh models reads piko's list of endpoints again too, whose
    // groups this picker shows below.
    platform: withEndpoints(platform ?? { models, providerIssues, isLoading: isLoadingModels, error: modelsError, refresh: refreshModels }),
    reader: currentUser?.username ?? '',
    names: modelNames,
    errorMessage: describeError,
    remember,
    onAccounts: onAccounts ?? (() => {}),
  })
  // The endpoints' groups go below ACTIVATE's, before the choice that reads
  // the lists again.
  const listed = platform ?? { models, error: modelsError }
  const named = platformSaid(claudeNamed(picker.entries, machineName, !!onAccounts), listed)
  const groups = endpointGroups(endpoints?.models ?? [], endpoints?.failed)
  const last = named.at(-1)
  const items = !groups.length ? named : last && !('items' in last) ? [...named.slice(0, -1), ...groups, last] : [...named, ...groups]
  const label = (model.value && endpointLabel(endpoints?.models ?? [], model.value, !!onEndpoint)) || picker.label
  // An endpoint's model its endpoint's list, read just now, does not have
  // is marked after its name, as the Studio marks a model it keeps that
  // does not answer; the chat keeps it until the person picks another.
  const gone = notServed(endpoints, model.value)
  // The effort's rows come first, in view with the menu just opened.
  const words = strings.effort as unknown as Record<string, string | undefined>
  const levels = EFFORT_LEVELS.map(value => ({ value, label: words[value] ?? value }))
  const level = effort ? effort.value || DEFAULT_EFFORT : ''
  const withEffort = effort ? [effortGroup(levels, level, effort.disabled), ...items] : items
  return (
    <>
      <Combobox
        items={withEffort}
        value={model.value}
        disabled={model.disabled}
        open={panel === 'models'}
        onOpenChange={open => {
          if (open) { picker.opened(); if (effort) openAtTop() }
          onPanelChange(open)
        }}
        onValueChange={value => {
          const v = value ?? ''
          const e = effortOf(v)
          if (e !== null) { effort?.onChange(e); onPanelChange(false); return }
          if (onPick?.(v)) { onPanelChange(false); return }
          // An endpoint's model is the package's to know nothing of: it is
          // set as it is.
          if (groups.some(g => g.items.some(i => i.value === v))) { model.onChange(v); onPanelChange(false); return }
          picker.pick(v)
        }}
        aria-label={strings.modelPicker.choose}
        placeholder={effort ? MODEL_SEARCH : strings.modelPicker.search}
        trigger={
          <button type="button" data-testid="agents-model-chip" className={gone ? 'code-setting-chip code-chip-gone' : 'code-setting-chip'} {...(gone ? { 'data-gone': 'true' } : {})}>
            <span className="code-chip-label">{model.value ? modelAndEffort(label, level && (words[level] ?? level)) : label}</span>
            {gone && <span className="code-chip-mark">· {NOT_OFFERED}</span>}
            <ChevronDownIcon className="code-chip-caret" aria-hidden />
          </button>
        }
      />
      {picker.allocation && <AllocationSelector model={model.value} allocation={picker.allocation} />}
    </>
  )
}
