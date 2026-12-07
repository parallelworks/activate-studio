import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryView } from '../src/views/QueryView'
import { resetScopesForTests } from '../src/scope'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const ROWS = { columns: ['path', 'bytes'], rows: [['reports/q1.pdf', '1000']], elapsedMs: 3, truncated: true }
const LIBRARY = {
  id: 'kb', label: 'Knowledge base', primary: true, writable: true, pinned: true, source: true,
  caps: { index: true, fullText: true, vectors: false },
  access: { where: 'here', readAs: 'studio', write: true, index: 'built' },
}

beforeEach(() => {
  resetScopesForTests()
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/query/saved') return json([])
    if (url === '/api/query') return json(ROWS)
    if (url === '/api/config') return json({ appName: 'Studio', settingsLocked: true, libraries: [LIBRARY] })
    return json({})
  }))
})
afterEach(() => vi.unstubAllGlobals())

describe('exporting every row where people sign in', () => {
  it('is disabled for a person who is not one of the Studio\'s administrators', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    const button = screen.getByRole('button', { name: 'Export all rows…' })
    await waitFor(() => expect(button.getAttribute('title')).toContain('administrators'))
    expect(button).toHaveAttribute('aria-disabled', 'true')
  })
})
