import { render, screen } from '@testing-library/react'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import { IntlProvider } from 'use-intl'
import { loadPwCodeMessages, type PwCodeMessages } from '@parallelworks/piko'
import type { ReactNode } from 'react'

// A subagent's own view hands its transcript its steps' status as piko's
// words give them (stepFailed.ts), as the session's view does: a write
// piko could not do is failed, a command that printed Error and went
// through is done, while it runs and as it was read.

const hooks = vi.hoisted(() => ({ subagent: null as unknown }))
vi.mock('@parallelworks/piko', async original => ({
  ...(await original<typeof import('@parallelworks/piko')>()),
  usePwCodeSubagent: () => hooks.subagent,
}))
vi.mock('../src/pwcode/api', () => ({
  pwCode: { useSubagentDetail: () => ({ data: undefined, error: undefined, refresh: () => {} }) },
}))
interface Drawn { parts?: { kind: string; id?: string; status?: string }[] }
// The transcript itself is the package's; here only what the view hands it matters.
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  SessionView: (props: { label: string; messages: Drawn[]; streamingMessage: Drawn | null }) => (
    <section aria-label={props.label}>
      {[...props.messages, ...(props.streamingMessage ? [props.streamingMessage] : [])].flatMap(m => m.parts ?? []).filter(p => p.kind === 'tool_call').map(p => (
        <p key={p.id} data-testid="step">{`${p.id} ${p.status}`}</p>
      ))}
    </section>
  ),
}))

import { SubagentView } from '../src/pwcode/session/SubagentView'

let words: PwCodeMessages
beforeAll(async () => { words = await loadPwCodeMessages('en') })

const step = (id: string, name: string, status: string, result: string) => ({ kind: 'tool_call', id, name, args: '{}', status, result })
// As the package reads piko's words: "Error executing" is no failure to it,
// a one-line command output beginning "Error:" is.
const read = [{ id: 'm1', role: 'assistant', content: '', parts: [
  step('w1', 'WriteFile', 'ok', 'Error executing WriteFile: path is required'),
  step('b1', 'Bash', 'error', 'Error: printed by a command that succeeded\n'),
] }]
const live = { id: 'm2', role: 'assistant', content: '', parts: [
  step('e1', 'EditFile', 'ok', 'Error executing EditFile: path is required'),
  step('b2', 'Bash', 'error', 'Error: printed by a command that succeeded\n'),
] }

describe("a subagent's steps", () => {
  it('are drawn failed or done by piko\'s words, as read and while it runs', () => {
    hooks.subagent = {
      transcript: { messages: read, streaming: live, todos: [] },
      messages: read, streaming: live, queued: [], canRemoveQueued: () => false, queueDelivery: () => 'nextStep', sendNow: { available: false, sending: false, send: async () => {} },
      agent: { id: 'a1', agentType: 'explore', description: 'Write the plan', status: 'running', current: true, startedAt: new Date().toISOString() },
      draftKey: 'k', historyId: 'h', model: 'm', modelLabel: 'Example Model 4',
      turn: { running: true, stop: vi.fn(), stopping: false }, send: vi.fn(), answerApproval: vi.fn(), showAuthor: false,
      failed: null, notice: null, dismissNotice: vi.fn(), recall: { available: false, take: async () => [] },
      activity: null, composer: { placeholder: 'Message explore', hint: '', locked: false, disabled: false },
    }
    render(
      <IntlProvider locale="en" messages={words} timeZone="UTC">
        <SubagentView machine="gpu-box" sessionId="s1" subId="a1" listed={undefined} usage={undefined}
          subscribe={() => () => {}} loadPalette={async () => null} sessionLock={null}
          sessionBanner={null} notice={null} status={() => null as ReactNode} context={null} modelNames={undefined}
          username="ada" onSent={vi.fn()} onBack={vi.fn()} />
      </IntlProvider>,
    )
    expect(screen.getAllByTestId('step').map(s => s.textContent)).toEqual(['w1 error', 'b1 ok', 'e1 error', 'b2 ok'])
  })
})
