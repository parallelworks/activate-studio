import { describe, expect, it } from 'vitest'
import { platformSaid } from '../src/code/AgentModelControls'

const WHY = "ACTIVATE's models are not available now: piko for your ACTIVATE account did not start on this computer; the Studio's log has what pw said. Your endpoint's models still answer."
const entries = [
  { label: 'Platform models', description: 'Failed to load models', items: [] },
  { label: 'Another group', description: undefined, items: [{ value: 'other-model', label: 'Other' }] },
  { label: 'Empty too', description: 'x', items: [] },
  { value: 'refresh', label: 'Refresh models' },
]

describe("the platform's group in piko's model picker", () => {
  it("says the list's own words where it is empty for a failure, once", () => {
    const out = platformSaid(entries, { models: [], error: { message: WHY } })
    expect(out[0]).toEqual({ ...entries[0], description: WHY })
    expect(out.slice(1)).toEqual(entries.slice(1))
    expect(JSON.stringify(out).split(WHY).length - 1).toBe(1)
  })

  it('is left as the package words it with models, or with no failure', () => {
    expect(platformSaid(entries, { models: [], error: null })).toBe(entries)
    expect(platformSaid(entries, { models: [{ id: 'me:openai/gpt-5' }], error: { message: WHY } })).toBe(entries)
  })
})
