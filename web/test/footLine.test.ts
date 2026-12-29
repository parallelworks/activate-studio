import { describe, expect, it } from 'vitest'
import { footLine, type FootState } from '../src/footLine'

const fine: FootState = { ready: true, index: { tone: 'success', text: '2,431 files indexed', running: false }, ai: { status: 'ok', words: '3 models ready' } }

describe('the line under the name', () => {
  it('says all is up to date, and nothing before the first answers', () => {
    expect(footLine(fine)?.text).toBe('Everything is up to date')
    expect(footLine({ ...fine, ready: false })).toBeNull()
  })
  it('says one thing, the worst first', () => {
    // Each state adds one worse than those before it, which it then says.
    const steps: [Partial<FootState>, string][] = [
      [{ index: { tone: 'info', text: 'Indexing 40%', running: true } }, 'Indexing 40%'],
      [{ ai: { status: 'unconfigured', words: 'Models not configured' } }, 'Models not configured'],
      [{ update: '1.2.3' }, 'An update is ready'],
      [{ updating: true }, 'Updating'],
      [{ reload: true }, 'Reload to finish the update'],
      [{ reopen: true }, 'Reopen to finish the update'],
      [{ updateFailed: 'update' }, 'The update failed'],
      [{ ai: { status: 'offline', words: 'Models offline' } }, 'Models offline'],
      [{ index: { tone: 'warning', text: 'Index needs attention', running: false } }, 'Index needs attention'],
      [{ ai: { status: 'key-required', words: 'Sign in again' } }, 'Sign in again'],
      [{ signedOut: true }, 'Not signed in'],
      [{ heldFor: 'notes/plan.md' }, 'Signed out, plan.md not saved'],
    ]
    let state = fine
    for (const [worse, says] of steps) {
      state = { ...state, ...worse }
      expect(footLine(state)?.text).toBe(says)
    }
  })
})
