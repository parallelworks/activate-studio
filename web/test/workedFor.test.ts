import { formatDuration } from '@parallelworks/ui'
import { expect, it } from 'vitest'
import { workedFor } from '../src/workedFor'

it('says how long a reply worked, and nothing of the time where that is no seconds', () => {
  expect([120, 499].map(ms => workedFor(formatDuration(ms)))).toEqual(['Thought process', 'Thought process'])
  // The unit's words are the engine's: "12s", or "12 second" on an older one.
  for (const [ms, says] of [[1200, /^Worked for 1 ?s/], [12_000, /^Worked for 12 ?s/], [60_000, /^Worked for 1 ?m/], [600_000, /^Worked for 10 ?m/]] as const) {
    expect(workedFor(formatDuration(ms))).toMatch(says)
  }
})
