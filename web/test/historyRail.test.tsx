import { readFileSync } from 'node:fs'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { HistoryView } from '../src/views/HistoryView'

const css = readFileSync('src/styles.css', 'utf8')

describe('the index passes at any text size', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  it('keep a time in one piece, apart from what is said after it', async () => {
    const snap = (id: string, takenAt: number) => ({ id, takenAt, files: 2, bytes: 10, disk: 5 })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => new Response(JSON.stringify(String(input) === '/api/kb/history'
      ? { snapshots: [snap('a', 1000), snap('b', 90000)], storedBytes: 10, checks: [{ at: 180000 }] }
      : { available: true, dirs: [], files: [] }))))
    render(<HistoryView onOpen={() => {}} />)
    const now = await screen.findByText('now')
    expect(now.previousElementSibling).toHaveClass('hist-tick-label')
    expect(screen.getByText('checked, no change').previousElementSibling).toHaveClass('hist-tick-label')
    expect(css).toMatch(/\.hist-tick-label[^{]*\{[^}]*white-space: nowrap/)
  })

  it('have their mark beside the first line, and a column that grows with the text', () => {
    expect(/\.hist-tick::before \{([^}]*)\}/.exec(css)?.[1]).not.toMatch(/top: 50%/)
    expect(/\.hist-view \{[^}]*grid-template-columns: ([^;]*);/.exec(css)?.[1]).toContain('var(--t-ui)')
  })
})
