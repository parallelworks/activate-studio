import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryView } from '../src/views/QueryView'
import { resetScopesForTests } from '../src/scope'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const ROWS = { columns: ['path', 'bytes'], rows: [['reports/q1.pdf', '1000'], ['reports/q2.pdf', '900']], elapsedMs: 3, truncated: true }
const LIBRARY = {
  id: 'kb', label: 'Knowledge base', primary: true, writable: true, pinned: true, source: true,
  caps: { index: true, fullText: true, vectors: false },
  access: { where: 'here', readAs: 'studio', write: true, index: 'built' },
}
const EXPORTED = {
  library: 'kb', format: 'csv', path: '/data/exports/query-20261207-1200.csv', files: ['/data/exports/query-20261207-1200.csv'],
  rows: 2500, bytes: 4096, elapsedMs: 12,
  folderWarning: '/data/exports is writable by other accounts, so one could rename the staging folder away during an export',
  warning: 'gufi_query exit 0',
  download: ['/api/query/exports/query-20261207-1200.csv'],
}

let exports: any[] = []
let runs: any[] = []
beforeEach(() => {
  resetScopesForTests()
  exports = []
  runs = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  // The results table measures itself.
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url === '/api/query/saved') return json([])
    if (url === '/api/query') { runs.push(JSON.parse(String(init?.body))); return json(ROWS) }
    if (url === '/api/query/export') { exports.push(JSON.parse(String(init?.body))); return json(EXPORTED) }
    if (url === '/api/config') return json({ appName: 'Studio', libraries: [LIBRARY] })
    return json({})
  }))
})
afterEach(() => vi.unstubAllGlobals())

describe('exporting every row from the Query page', () => {
  it('has one Export control, which writes the query shown as CSV and shows the path, downloads and warnings', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    expect(screen.queryByRole('button', { name: 'Export CSV' })).toBeNull()
    expect(screen.queryByRole('combobox', { name: 'Export format' })).toBeNull()
    const button = screen.getByRole('button', { name: 'Export' })
    expect(button).toBeEnabled()
    fireEvent.click(button)
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].format).toBe('csv')
    expect(exports[0].builder).toMatchObject({ source: 'files' })
    expect(exports[0].library).toBeUndefined()
    expect(await screen.findByText(/Wrote 2,500 rows to/)).toBeInTheDocument()
    expect(screen.getByText('/data/exports/query-20261207-1200.csv')).toBeInTheDocument()
    const link = screen.getByRole('link', { name: 'query-20261207-1200.csv' })
    expect(link).toHaveAttribute('href', '/api/query/exports/query-20261207-1200.csv')
    expect(screen.getByText(/writable by other accounts/)).toBeInTheDocument()
    expect(screen.getByText('gufi_query exit 0')).toBeInTheDocument()
  })

  it('is offered for a result that was not truncated too', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/query/saved') return json([])
      if (url === '/api/query') { runs.push(JSON.parse(String(init?.body))); return json({ ...ROWS, truncated: false }) }
      if (url === '/api/query/export') { exports.push(JSON.parse(String(init?.body))); return json(EXPORTED) }
      if (url === '/api/config') return json({ appName: 'Studio', libraries: [LIBRARY] })
      return json({})
    }))
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].format).toBe('csv')
  })

  it('exports SQL of your own as CSV as well', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('tab', { name: 'SQL' }))
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].format).toBe('csv')
    expect(exports[0].sql).toContain('SELECT')
  })

  it('writes the query that produced the rows, not one edited after it ran', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.change(screen.getAllByRole('textbox', { name: 'Value' })[0], { target: { value: 'the run' } })
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    // The form changes; the rows on screen are still the first query's.
    fireEvent.change(screen.getAllByRole('textbox', { name: 'Value' })[0], { target: { value: 'edited after' } })
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(JSON.stringify(exports[0].builder)).toContain('the run')
    expect(JSON.stringify(exports[0].builder)).not.toContain('edited after')
  })
})
