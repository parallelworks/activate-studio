import { describe, expect, it } from 'vitest'
import { notStoppedHolds } from '../src/pwcode/stopNotice'

const reply = 'The reply was not stopped and may still be running. Press Stop again. piko said: no such route.'
const sub = 'The subagent was not stopped and may still be running. Press its Stop again. piko said: busy.'
const all = 'The subagents were not stopped and may still be running. Press Stop all again. piko said: busy.'

describe('a notice that a Stop was not taken', () => {
  it('holds while the reply runs and goes once it has ended', () => {
    expect(notStoppedHolds(reply, 'running', [])).toBe(true)
    expect(notStoppedHolds(reply, 'approval', [])).toBe(true)
    expect(notStoppedHolds(reply, 'idle', [])).toBe(false)
  })
  it('holds for a subagent while one runs', () => {
    for (const text of [sub, all]) {
      expect(notStoppedHolds(text, 'idle', [{ status: 'running' }])).toBe(true)
      expect(notStoppedHolds(text, 'running', [{ status: 'done' }])).toBe(false)
    }
  })
  it('leaves every other notice alone', () => {
    expect(notStoppedHolds('no such route', 'idle', [])).toBe(true)
    expect(notStoppedHolds(undefined, 'idle', [])).toBe(true)
  })
})
