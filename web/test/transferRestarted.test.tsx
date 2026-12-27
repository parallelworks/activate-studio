import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

const row = { phase: 'done', total: 1, done: 0, bytes: 0, totalBytes: 0, current: '', failed: [], indexMs: 0, finished: true, restarted: true }
const list = vi.hoisted(() => [] as unknown[])
vi.mock('../src/transfers', () => ({ useTransfers: () => list, dismissTransfer: () => {} }))

import { TransferPanel } from '../src/components/TransferPanel'

// A restart in the middle of a copy left the panel at "0 of 1 copied" with
// "no such job", though the copy had finished: its jobs are kept only in
// memory. The row says so and where to look, with no bar and no error.
describe('a copy, move or delete the Studio restarted under', () => {
  it('says the Studio restarted and where to look, neither done nor failed', () => {
    list.splice(0, list.length,
      { ...row, id: 1, kind: 'copy', dir: 'plans', lookIn: 'plans' },
      { ...row, id: 2, kind: 'delete', dir: '', lookIn: 'notes/old' })
    render(<TransferPanel />)
    expect(screen.getByText('The Studio restarted while this ran. Look in plans to see whether it finished.')).toBeInTheDocument()
    expect(screen.getByText('The Studio restarted while this ran. Look in notes/old to see what is left.')).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).toBeNull()
    expect(screen.queryByText(/copied|failed|no such job/)).toBeNull()
    expect(screen.getAllByRole('button', { name: 'dismiss' })).toHaveLength(2)
  })
})
