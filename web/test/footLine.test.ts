import { describe, expect, it } from 'vitest'
import type { IndexJob, IndexStatus } from '../src/api'
import { aiBrief } from '../src/components/StatusFooter'
import { footLine, type FootState } from '../src/footLine'
import { indexSummary } from '../src/indexActivity'

const fine: FootState = { ready: true, index: { tone: 'success', brief: 'Indexed', running: false }, ai: { status: 'ok', words: '3 models ready' } }

describe('the line under the name', () => {
  it('says all is up to date, and nothing before the first answers', () => {
    expect(footLine(fine)?.text).toBe('Up to date')
    expect(footLine({ ...fine, ready: false })).toBeNull()
  })
  it('says one thing, the worst first', () => {
    // Each state adds one worse than those before it, which it then says.
    const steps: [Partial<FootState>, string][] = [
      [{ syncPending: true }, 'Sync pending'],
      [{ index: { tone: 'info', brief: 'Indexing 40%', running: true } }, 'Indexing 40%'],
      [{ ai: { status: 'unconfigured', words: 'No models' } }, 'No models'],
      [{ update: '1.2.3' }, 'Update ready'],
      [{ updating: true }, 'Updating'],
      [{ reload: true }, 'Reload to update'],
      [{ reopen: true }, 'Reopen to update'],
      [{ updateFailed: 'update' }, 'Update failed'],
      [{ ai: { status: 'offline', words: 'Models offline' } }, 'Models offline'],
      [{ index: { tone: 'warning', brief: 'Index error', running: false } }, 'Index error'],
      [{ ai: { status: 'key-required', words: 'Sign in again' } }, 'Sign in again'],
      [{ signedOut: true }, 'Not signed in'],
      [{ heldFor: 'notes/plan.md' }, 'Not saved: plan.md'],
    ]
    let state = fine
    for (const [worse, says] of steps) {
      state = { ...state, ...worse }
      expect(footLine(state)?.text).toBe(says)
    }
  })
  // The room at the largest text size, beside a count of notices.
  it('has what is wrong in its first 11 letters', () => {
    const at = (s: Partial<IndexStatus>) => indexSummary({ indexed: true, running: false, lastSweepAt: null, lastSweepMs: null, lastChanges: [], lastError: null, sweepIntervalSec: 300, ...s }, 2431).brief
    const job = (kind: string) => at({ running: true, job: { id: 1, kind, state: 'running', phases: [] } as unknown as IndexJob })
    const first = (s: string) => s.slice(0, 11)
    expect([
      at({ lastError: 'disk full' }), at({ incomplete: true }), at({ indexed: false }), at({ scan: { since: '2026-01-01T00:00:00Z', folders: 1204 } }),
      job('build'), job('delete'), job('move'), job('extdb'),
    ].map(first)).toEqual(['Index error', 'Index incom', 'Not indexed', 'Syncing', 'Indexing', 'Deleting in', 'Moving inde', 'Converting '])
    expect([
      aiBrief('auth'), aiBrief('auth', false, true), aiBrief('unreachable'), aiBrief('offline'), aiBrief('unconfigured'), aiBrief('key-required'), aiBrief('key-required', true),
    ].map(first)).toEqual(['Model key r', 'No model ke', 'Models unre', 'Models offl', 'No models', 'Sign in wit', 'Sign in aga'])
  })
})
