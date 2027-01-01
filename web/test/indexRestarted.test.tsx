import { afterEach, describe, expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({
  uploadFiles: vi.fn(async (batch: { rel: string }[]) => ({ saved: batch.map(b => b.rel), deferred: true })),
  uploadTarget: vi.fn((dir: string) => ({ query: `?dir=${dir}`, back: (p: string) => p })),
  startIndexJob: vi.fn(async () => ({ id: 1 })),
  indexJob: vi.fn(),
}))
vi.mock('../src/api', () => ({ api, currentLibrary: () => 'kb', libraryOf: () => 'kb' }))
const cfg = vi.hoisted(() => ({ writable: true }))
vi.mock('../src/config', () => ({ useAppConfig: () => cfg, mainWritable: (c: { writable: boolean }) => c.writable }))

import { act, render, screen } from '@testing-library/react'
import { dismissTransfer, indexText, startUpload, useTransfers } from '../src/transfers'
import { TransferPanel } from '../src/components/TransferPanel'
import { TextNote } from '../src/components/TextNote'

/** The index route's answer for a job from before the restart. */
const restarted = (synced: boolean) => Object.assign(new Error('no such job'), { status: 404, restarted: true, synced })
const item = (rel: string) => ({ file: new File(['x'], rel), rel })

let rows: readonly { id: number }[] = []
function Rows() { rows = useTransfers(); return null }

afterEach(() => {
  act(() => rows.forEach(r => dismissTransfer(r.id)))
  vi.clearAllMocks()
})

// The upload's indexing pass, or a saved text's, cut off by a restart:
// the job is gone with the Studio that ran it, and the background sync
// takes up what it left where the sync runs, else Sync now. The row says
// which, neither done nor failed, and stays.
describe('indexing the Studio restarted under', () => {
  it('ends an upload\'s pass with the sync that takes it up, not "no such job"', async () => {
    render(<Rows />)
    api.indexJob.mockRejectedValue(restarted(true))
    const r = await startUpload([item('notes.md')], 'uploads')
    expect(r.indexRestarted).toEqual({ synced: true })
    expect(r.indexError).toBeUndefined()
    render(<TransferPanel />)
    expect(screen.getByText('The Studio restarted while this was indexed. The next background sync indexes it.')).toBeInTheDocument()
    expect(screen.queryByText(/failed|no such job/)).toBeNull()
  }, 8000)

  it('names Sync now where the sync is off, as the viewer may or may not use it', async () => {
    render(<Rows />)
    api.indexJob.mockRejectedValue(restarted(false))
    await startUpload([item('notes.md')], 'uploads')
    const { unmount } = render(<TransferPanel />)
    expect(screen.getByText('The Studio restarted while this was indexed. Sync now at the bottom of the navigation indexes it.')).toBeInTheDocument()
    unmount()
    cfg.writable = false
    try {
      render(<TransferPanel />)
      expect(screen.getByText('The Studio restarted while this was indexed. Search finds it after the next Sync now, by someone who may change the library.')).toBeInTheDocument()
    } finally { cfg.writable = true }
  }, 8000)

  it('says it on a saved text\'s row and beside the open file, and keeps the row', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    try {
      render(<Rows />)
      api.indexJob.mockRejectedValue(restarted(true))
      const done = indexText('notes/plan.md', {})
      await vi.advanceTimersByTimeAsync(600)
      await done
      const line = 'Saved. The Studio restarted while this was indexed. The next background sync indexes it.'
      render(<TextNote path="notes/plan.md" />)
      expect(screen.getByRole('status')).toHaveTextContent(line)
      expect(screen.getByRole('status')).not.toHaveClass('failed')
      await vi.advanceTimersByTimeAsync(60_000)
      expect(rows).toHaveLength(1)
    } finally { vi.useRealTimers() }
  })

  it('leaves any other failure as it was', async () => {
    render(<Rows />)
    api.indexJob.mockRejectedValue(Object.assign(new Error('no such job'), { status: 404 }))
    const r = await startUpload([item('notes.md')], 'uploads')
    expect(r.indexRestarted).toBeUndefined()
    expect(r.indexError).toBe('no such job')
  }, 8000)
})
