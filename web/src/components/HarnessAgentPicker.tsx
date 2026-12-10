import { Select } from '@parallelworks/ui'
import { useChat } from '@parallelworks/ui/ai'
import { type HarnessInfo, REPLY_RUNNING, setHarnessAgent, useHarnessAgent } from '../chatEngine'

/**
 * The way an outside harness works in a chat, as a chip in the composer:
 * what pw code's permission mode (PermissionPicker) is to a chat pw code
 * answers. The next message goes out with it.
 */
export function HarnessAgentPicker({ harness, conversationId }: { harness: HarnessInfo; conversationId: string | null }) {
  const { isStreaming } = useChat()
  const chosen = useHarnessAgent(harness.id, conversationId)
  const agent = harness.agents.find(a => a.id === chosen) ?? harness.agents[0]
  if (!agent || harness.agents.length < 2) return null
  return (
    <span className="harness-agent-slot" data-testid="harness-agent">
      <Select
        id="harness-agent"
        aria-label={`How ${harness.name} works in this chat`}
        items={harness.agents.map(a => ({ value: a.id, label: a.name, description: a.hint }))}
        value={agent.id}
        onValueChange={v => { if (v) setHarnessAgent(harness.id, v, conversationId) }}
        disabled={isStreaming}
        disabledReason={REPLY_RUNNING}
        triggerTooltip={agent.hint}
        trigger={<button type="button" className="code-setting-chip">{agent.name}</button>}
      />
    </span>
  )
}
