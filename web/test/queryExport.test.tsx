import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryView } from '../src/views/QueryView'
import { resetScopesForTests } from '../src/scope'
import { reloadAppConfig } from '../src/config'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const ROWS = { columns: ['path', 'bytes'], rows: [['reports/q1.pdf', '1000'], ['reports/q2.pdf', '900']], elapsedMs: 3, truncated: true }
const LIBRARY = {
  id: 'kb', label: 'Knowledge base', primary: true, writable: true, pinned: true, source: true, fullExport: true, fullDownload: true,
  caps: { index: true, fullText: true, vectors: false },
  access: { where: 'here', readAs: 'studio', write: true, index: 'built' },
}
const EXPORTED = {
  library: 'kb', format: 'tsv', path: '/data/exports/query-20261207-1200.tsv', files: ['/data/exports/query-20261207-1200.tsv'],
  rows: 2500, bytes: 4096, elapsedMs: 12,
  folderWarning: '/data/exports is writable by other accounts, so one could rename the staging folder away during an export',
  warning: 'gufi_query exit 0',
  download: ['/api/query/exports/query-20261207-1200.tsv'],
}

let library: Record<string, unknown> = LIBRARY
let exports: any[] = []
let runs: any[] = []
let blobs: Blob[] = []
let names: string[] = []
let hrefs: string[] = []
beforeEach(() => {
  resetScopesForTests()
  library = LIBRARY
  exports = []
  runs = []
  blobs = []
  names = []
  hrefs = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  // The results table measures itself.
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: (b: Blob) => { blobs.push(b); return 'blob:x' }, revokeObjectURL: () => {} }))
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { names.push(this.download); hrefs.push(this.getAttribute('href') ?? '') })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url === '/api/query/saved') return json([])
    if (url === '/api/query') { runs.push(JSON.parse(String(init?.body))); return json(ROWS) }
    if (url === '/api/query/export') { exports.push(JSON.parse(String(init?.body))); return json(EXPORTED) }
    if (url === '/api/config') return json({ appName: 'Studio', libraries: [library] })
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

const run = async () => {
  render(<QueryView onOpen={() => {}} />)
  fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
  await screen.findByText('reports/q1.pdf')
}

const choose = async (label: string) => {
  fireEvent.click(screen.getByRole('button', { name: 'More export choices' }))
  fireEvent.click(await screen.findByText(label))
}

describe('exporting from the Query page', () => {
  it('Export saves the rows shown as TSV to this computer and asks the server for nothing', async () => {
    await run()
    expect(screen.queryByRole('button', { name: 'Export CSV' })).toBeNull()
    expect(screen.queryByRole('combobox', { name: 'Export format' })).toBeNull()
    const button = screen.getByRole('button', { name: 'Export' })
    expect(button.getAttribute('title')).toContain('rows shown')
    fireEvent.click(button)
    await waitFor(() => expect(names).toHaveLength(1))
    expect(names[0]).toMatch(/^query-\d{4}-\d\d-\d\d-\d{4}\.tsv$/)
    expect(exports).toHaveLength(0)
    const text = await new Promise<string>(ok => { const r = new FileReader(); r.onload = () => ok(String(r.result)); r.readAsText(blobs[0]) })
    expect(text).toBe('path\tbytes\nreports/q1.pdf\t1000\nreports/q2.pdf\t900\n')
  })

  it('the arrow offers the two full-query choices, each saying what it costs', async () => {
    await run()
    fireEvent.click(screen.getByRole('button', { name: 'More export choices' }))
    expect(await screen.findByText('Full query, kept on the server')).toBeInTheDocument()
    expect(screen.getByText('Full query, downloaded')).toBeInTheDocument()
    expect(screen.getByText(/written where the query runs/)).toBeInTheDocument()
    expect(screen.getByText(/sent to this computer/)).toBeInTheDocument()
  })

  it('on a Studio people sign in to, the arrow offers only the export kept on the server', async () => {
    library = { ...LIBRARY, fullDownload: false }
    await run()
    // The page keeps the config an earlier test read; have it read this one.
    const configReads = () => vi.mocked(fetch).mock.calls.filter(([u]) => String(u) === '/api/config').length
    const before = configReads()
    act(() => reloadAppConfig())
    await waitFor(() => expect(configReads()).toBeGreaterThan(before))
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: 'More export choices' }))
    expect(await screen.findByText('Full query, kept on the server')).toBeInTheDocument()
    expect(screen.queryByText('Full query, downloaded')).toBeNull()
    // Leave the usual config for the tests after this one.
    library = LIBRARY
    const after = configReads()
    act(() => reloadAppConfig())
    await waitFor(() => expect(configReads()).toBeGreaterThan(after))
    await act(async () => {})
  })

  it('Full query, kept on the server writes every row as TSV and shows the path, downloads and warnings', async () => {
    await run()
    await choose('Full query, kept on the server')
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].format).toBe('tsv')
    expect(exports[0].destination).toBe('server')
    expect(exports[0].builder).toMatchObject({ source: 'files' })
    expect(exports[0].library).toBeUndefined()
    expect(await screen.findByText(/Wrote 2,500 rows to/)).toBeInTheDocument()
    expect(screen.getByText('/data/exports/query-20261207-1200.tsv')).toBeInTheDocument()
    const link = screen.getByRole('link', { name: 'query-20261207-1200.tsv' })
    expect(link).toHaveAttribute('href', '/api/query/exports/query-20261207-1200.tsv')
    expect(screen.getByText(/writable by other accounts/)).toBeInTheDocument()
    expect(screen.getByText('gufi_query exit 0')).toBeInTheDocument()
  })

  it('Full query, downloaded saves from the Studio\'s link, never holding the rows in the page', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/query/saved') return json([])
      if (url === '/api/query') { runs.push(JSON.parse(String(init?.body))); return json(ROWS) }
      if (url === '/api/query/export') {
        exports.push(JSON.parse(String(init?.body)))
        return json({ rows: 2500, name: 'query-20261207-1300.tsv', url: '/api/query/export-downloads/abc123' })
      }
      if (url === '/api/config') return json({ appName: 'Studio', libraries: [LIBRARY] })
      return json({})
    }))
    await run()
    await choose('Full query, downloaded')
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].destination).toBe('download')
    expect(await screen.findByText(/Downloading 2,500 rows as/)).toBeInTheDocument()
    expect(names).toContain('query-20261207-1300.tsv')
    expect(hrefs).toContain('/api/query/export-downloads/abc123')
    expect(blobs).toHaveLength(0)
  })

  it('exports SQL of your own as TSV as well', async () => {
    await run()
    fireEvent.click(screen.getByRole('tab', { name: 'SQL' }))
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    await choose('Full query, kept on the server')
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(exports[0].format).toBe('tsv')
    expect(exports[0].sql).toContain('SELECT')
  })

  it('writes the query that produced the rows, not one edited after it ran', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.change(screen.getAllByRole('textbox', { name: 'Value' })[0], { target: { value: 'the run' } })
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    // The form changes; the rows on screen are still the first query's.
    fireEvent.change(screen.getAllByRole('textbox', { name: 'Value' })[0], { target: { value: 'edited after' } })
    await choose('Full query, kept on the server')
    await waitFor(() => expect(exports).toHaveLength(1))
    expect(JSON.stringify(exports[0].builder)).toContain('the run')
    expect(JSON.stringify(exports[0].builder)).not.toContain('edited after')
  })
})
