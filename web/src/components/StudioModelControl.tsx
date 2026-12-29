import { useEffect, useMemo, useState } from 'react'
import { type ComboboxGroup, LazyCombobox } from '@parallelworks/ui'
import { useChat, useChatConfig } from '@parallelworks/ui/ai'
import { ChevronDownIcon, WarningIcon } from '@parallelworks/ui/icons'
import { effortGroup, effortOf, MODEL_SEARCH, modelAndEffort, openAtTop } from '../code/effortGroup'
import { EFFORTS, getEffort, setEffort } from '../labelScope'
import { modelLabel } from '../statusShare'

/** A model's provider in the list, as its id or its record names it. */
const providerOf = (m: { id: string; provider?: string; owned_by?: string }): string =>
  (m.id.includes('/') ? m.id.slice(0, m.id.indexOf('/')) : m.provider || m.owned_by || '')

/**
 * The model and the effort of a chat the Studio's assistant, or an outside
 * harness, answers: one control beside Send whose menu has both. It stands
 * in for the package's model picker (hidden in styles.css), which has no
 * place for the effort; while no model is listed the package's own words
 * (loading, a list that failed with Retry, none) show in its place. Default
 * effort sends nothing, so the model, and Settings' options for it, decide.
 */
export function StudioModelControl({ conversationId }: { conversationId: string | null }) {
  const { models, providerIssues, unreachableSessions, selectedProvider, setSelectedProvider } = useChat()
  const { strings } = useChatConfig()
  const [effort, setShown] = useState(() => getEffort(conversationId))
  useEffect(() => {
    const on = () => setShown(getEffort(conversationId))
    on()
    window.addEventListener('ade:chat-effort', on)
    return () => window.removeEventListener('ade:chat-effort', on)
  }, [conversationId])
  const issueOf = (m: { provider_name?: string; provider_owner?: string } | undefined) =>
    (m?.provider_name ? providerIssues.find(i => i.provider_name === m.provider_name && (i.provider_owner ?? '') === (m.provider_owner ?? '')) : undefined)
  const groups = useMemo(() => {
    const by = new Map<string, ComboboxGroup & { items: { value: string; label: string; disabled: boolean }[] }>()
    for (const m of models) {
      const key = providerOf(m)
      const g = by.get(key) ?? { label: m.provider || key || strings.modelPicker.choose, items: [] }
      g.items.push({ value: m.id, label: modelLabel(m), disabled: !!issueOf(m) })
      by.set(key, g)
    }
    // A session of the person's whose models are missing says why, as a heading.
    const missing = unreachableSessions.map(u => ({ label: u.name, description: strings.modelPicker.notResponding, items: [] }))
    return [...missing, ...by.values()]
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [models, providerIssues, unreachableSessions, strings])
  if (!models.length) return null
  const picked = models.find(m => m.id === selectedProvider)
  const now = EFFORTS.find(e => e.value === effort) ?? EFFORTS[0]
  const label = picked ? modelAndEffort(modelLabel(picked), now.value ? now.label : '') : strings.modelPicker.select
  return (
    <span className="studio-model-control">
      <LazyCombobox
        aria-label={strings.modelPicker.choose}
        placeholder={MODEL_SEARCH}
        items={[effortGroup(EFFORTS, now.value), ...groups]}
        value={selectedProvider}
        onOpenChange={open => { if (open) openAtTop() }}
        onValueChange={v => {
          const e = effortOf(v)
          if (e !== null) setEffort(e, conversationId)
          else if (v) setSelectedProvider(v)
        }}
        trigger={
          <button type="button" data-testid="agents-model-chip" className="code-setting-chip">
            <span className="code-chip-label">{label}</span>
            {issueOf(picked) && <WarningIcon className="code-chip-caret" aria-label="Not answering now" />}
            <ChevronDownIcon className="code-chip-caret" aria-hidden />
          </button>
        }
      />
    </span>
  )
}
