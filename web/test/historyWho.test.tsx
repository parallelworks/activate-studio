import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { HistoryView, changeLine } from '../src/views/HistoryView'

const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('History says who changed what', () => {
  it('writes each change as who did what to which path', () => {
    expect(changeLine({ at: 0, account: 'eve', action: 'delete', path: 'sw/a.zip' })).toBe('eve deleted sw/a.zip')
    expect(changeLine({ at: 0, account: 'ada', action: 'rename', path: 'x.md', to: 'y.md' })).toBe('ada renamed x.md to y.md')
    expect(changeLine({ at: 0, account: 'bob', action: 'new folder', path: 'p' })).toBe('bob made the folder p')
  })

  it('lists the changes made between two snapshots, newest first', async () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/kb/history/diff')) {
        return json({ available: true, counts: { added: 0, removed: 1, modified: 1, renamed: 0 }, removed: [{ path: 'sw/a.zip' }], modified: [{ path: 'sw/items.md' }],
          changes: [{ at: 1_800_000_001_000, account: 'eve', action: 'delete', path: 'sw/a.zip' }, { at: 1_800_000_002_000, account: 'ada', action: 'edit', path: 'sw/items.md' }] })
      }
      if (url.startsWith('/api/kb/history/level')) return json({ available: true, dir: '', dirs: [], files: [], totals: { files: 1, bytes: 1 } })
      if (url.startsWith('/api/kb/history')) {
        return json({ available: true, snapshots: [{ id: '1', takenAt: 1_800_000_000, files: 2, bytes: 2, disk: 1 }, { id: '2', takenAt: 1_800_000_010, files: 1, bytes: 1, disk: 1 }], checks: [] })
      }
      return json({})
    }))
    render(<HistoryView onOpen={() => {}} />)
    const who = await screen.findByTestId('hist-who')
    const rows = [...who.querySelectorAll('.ov-row-path')].map(e => e.textContent)
    expect(rows).toEqual(['ada edited sw/items.md', 'eve deleted sw/a.zip'])
    expect(screen.getByText(/^snapshots · /)).toBeInTheDocument()
  })

  it('counts one snapshot as one', async () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/kb/history/level')) return json({ available: true, dir: '', dirs: [], files: [], totals: { files: 1, bytes: 1 } })
      if (url.startsWith('/api/kb/history/diff')) return json({ available: true, counts: { added: 0, removed: 0, modified: 0, renamed: 0 } })
      if (url.startsWith('/api/kb/history')) return json({ available: true, snapshots: [{ id: '1', takenAt: 1_800_000_000, files: 2, bytes: 2, disk: 1 }], checks: [] })
      return json({})
    }))
    render(<HistoryView onOpen={() => {}} />)
    expect(await screen.findByText(/^snapshot · /)).toBeInTheDocument()
    expect(screen.queryByText(/^snapshots · /)).toBeNull()
  })
})
