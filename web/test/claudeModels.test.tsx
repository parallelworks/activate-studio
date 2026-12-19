import { expect, it } from 'vitest'
import { claudeNamed } from '../src/code/AgentModelControls'

type Entries = Parameters<typeof claudeNamed>[0]

// What the package's picker hands over: the gateway's group, the machine's
// Claude models with its accounts choice, and the refresh choice.
const entries: Entries = [
  { label: 'org:openai', items: [{ value: 'org:openai/gpt-5', label: 'GPT-5' }] },
  { label: 'Claude subscription', description: 'Loading…', items: [{ value: 'claude-code/opus', label: 'Opus' }, { value: 'claude-code-accounts', label: 'Claude Code accounts' }] },
  { value: 'refresh', label: 'Refresh models' },
]

it("names the group of Claude's models for the machine whose Claude Code account they run on", () => {
  const [gateway, claude, refresh] = claudeNamed(entries, 'box', true)
  expect(claude).toEqual({ ...entries[1], label: 'Claude Code on box' })
  expect([gateway, refresh]).toEqual([entries[0], entries[2]])
  expect(claudeNamed(entries, undefined, true)[1]).toMatchObject({ label: 'Claude Code' })
})

it('offers the accounts only where something opens for them', () => {
  expect(claudeNamed(entries, 'box', false)[1]).toMatchObject({ items: [{ value: 'claude-code/opus', label: 'Opus' }] })
})

it('leaves a list without Claude models as it is', () => {
  expect(claudeNamed([entries[0]!, entries[2]!], 'box', true)).toEqual([entries[0], entries[2]])
})
