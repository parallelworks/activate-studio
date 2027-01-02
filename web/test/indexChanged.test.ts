import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLibrary, type IndexStatus } from '../src/api'
import { refreshIndexStatus, resetIndexStatusForTests } from '../src/indexActivity'

// A re-index after a transfer can start and end between two idle reads, so
// the status never shows it running. Its change count still grows, and the
// views that read the index are told, whatever page is open.

const status = (changes: number | undefined, over: Partial<IndexStatus> = {}): IndexStatus => ({
  running: false, lastSweepAt: null, lastSweepMs: null, lastChanges: [], lastError: null, sweepIntervalSec: 300,
  job: null, queued: [], last: null, lastBuild: null, runs: [], indexed: true, incomplete: false, threads: 8, changes, ...over,
})

afterEach(() => { vi.unstubAllGlobals(); resetIndexStatusForTests() })

describe('the index changing between two reads', () => {
  it('tells the views when the change count moves, not on the first read or when it holds', async () => {
    resetIndexStatusForTests()
    const told = vi.fn()
    window.addEventListener('ade-kb-changed', told)
    const reads = [status(3), status(3), status(5), status(0), status(undefined)]
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(reads.shift()), { status: 200 })))
    await refreshIndexStatus()
    expect(told).not.toHaveBeenCalled()
    await refreshIndexStatus()
    expect(told).not.toHaveBeenCalled()
    await refreshIndexStatus()
    expect(told).toHaveBeenCalledTimes(1)
    // A restarted server counts from 0 again: a change too.
    await refreshIndexStatus()
    expect(told).toHaveBeenCalledTimes(2)
    // An older server without the count: nothing from it.
    await refreshIndexStatus()
    expect(told).toHaveBeenCalledTimes(2)
    window.removeEventListener('ade-kb-changed', told)
  })
})

describe('files or labels changed in a library between two reads', () => {
  const files = vi.fn(), labels = vi.fn()
  const calls = () => [files.mock.calls.length, labels.mock.calls.length]
  const read = async (...reads: IndexStatus[]) => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(reads.shift()), { status: 200 })))
    for (let n = reads.length; n > 0; n--) await refreshIndexStatus()
  }
  beforeEach(() => {
    resetIndexStatusForTests(); files.mockClear(); labels.mockClear()
    window.addEventListener('ade-kb-changed', files)
    window.addEventListener('ade-tags-changed', labels)
  })
  afterEach(() => {
    window.removeEventListener('ade-kb-changed', files)
    window.removeEventListener('ade-tags-changed', labels)
    setLibrary('kb')
  })

  it('tells the views once for the library the page shows, and not for another', async () => {
    setLibrary('field')
    await read(status(3, { writes: {} }), status(3, { writes: { kb: 1, 'field-two': 4 } }), status(3, { writes: { kb: 2, 'field-two': 5 } }))
    expect(calls()).toEqual([0, 0])
    await read(status(3, { writes: { kb: 2, 'field-two': 5, field: 1 } }))
    expect(calls()).toEqual([1, 1])
    await read(status(3, { writes: { kb: 2, 'field-two': 5, field: 1 } }))
    expect(calls()).toEqual([1, 1])
    // With the index's own count: told once.
    await read(status(4, { writes: { kb: 2, 'field-two': 5, field: 2 } }))
    expect(calls()).toEqual([2, 2])
    // A restarted server starts again with none; an older one gives none.
    await read(status(4, { writes: {} }), status(4))
    expect(calls()).toEqual([3, 3])
  })

  it('tells a page that shows All libraries of each', async () => {
    setLibrary('all')
    await read(status(3, { writes: {} }), status(3, { writes: { kb: 1, field: 1 } }))
    expect(calls()).toEqual([1, 1])
  })
})
