import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { TransferDetail } from '../src/components/TransferActivity'
import { transferApi, type Transfer } from '../src/transferApi'

const base: Transfer = {
  id: 'job-1', label: 'Copy data.bin', action: 'copy', mover: 'studio-copy',
  source: { location: 'computer:Downloads', label: 'Downloads', paths: ['data.bin'] },
  destination: { location: 'saved:disk', label: 'Lab disk', path: 'in' },
  state: 'failed', startedBy: 'user', requestedAt: '2026-05-01T10:00:00.000Z', endedAt: '2026-05-01T10:01:00.000Z',
  files: { done: 0, total: 1 }, bytes: { done: 10, total: 20 }, replaced: 0, deleted: 0, skipped: 0,
  error: 'the connection to Lab disk was lost',
}

function show(t: Transfer) {
  vi.spyOn(transferApi, 'get').mockResolvedValue(t)
  render(<TransferDetail first={t} onClose={() => {}} onRemoved={() => {}} onChanged={() => {}} />)
}

afterEach(() => { vi.restoreAllMocks() })

describe('a staging folder a transfer left', () => {
  it('is named by its exact path, to copy, with what the Studio does about it', async () => {
    show({ ...base, left: { path: '/data/in/.studio-transfer-job-1', location: 'Lab disk', said: 'Lab disk did not answer' } })
    const line = await screen.findByTestId('xfer-left')
    expect(line.textContent).toContain('/data/in/.studio-transfer-job-1')
    expect(line.textContent).toContain('removes them the next time it reaches Lab disk over a connection that is already open')
    expect(line.textContent).toContain('The last try was told: Lab disk did not answer')
    expect(screen.getByRole('button', { name: /Copy the folder's path/ })).toBeTruthy()
  })

  it('says nothing is removed where the location changed', async () => {
    show({ ...base, left: { path: '/data/in/.studio-transfer-job-1', location: 'Lab disk', moved: true } })
    const line = await screen.findByTestId('xfer-left')
    expect(line.textContent).toContain('removed or changed, so the Studio removes nothing there')
  })

  it('says a folder may be there where it could not be made nor checked', async () => {
    show({ ...base, left: { path: '/data/in/.studio-transfer-job-1', location: 'Lab disk', maybe: true } })
    const line = await screen.findByTestId('xfer-left')
    expect(line.textContent).toContain('This transfer could not make its staging folder, and the Studio could not check whether it is there: /data/in/.studio-transfer-job-1 on Lab disk')
    expect(line.textContent).not.toContain('This transfer left files')
    expect(screen.getByRole('button', { name: /Copy the folder's path/ })).toBeTruthy()
  })

  it('is not there for a transfer that left nothing', async () => {
    show(base)
    await screen.findByText('Why it failed')
    expect(screen.queryByTestId('xfer-left')).toBeNull()
  })
})
