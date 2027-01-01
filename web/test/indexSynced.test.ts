import { afterEach, expect, it, vi } from 'vitest'
import { indexSynced, onIndexSynced } from '../src/indexSynced'

afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

it('says two syncs within a moment once, and nothing once the page is gone', () => {
  vi.useFakeTimers()
  let said = 0
  const off = onIndexSynced(() => { said++ })
  indexSynced()
  indexSynced()
  vi.advanceTimersByTime(300)
  expect(said).toBe(1)
  indexSynced()
  vi.stubGlobal('window', undefined)
  expect(() => vi.advanceTimersByTime(300)).not.toThrow()
  vi.unstubAllGlobals()
  expect(said).toBe(1)
  off()
})
