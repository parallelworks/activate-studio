import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryView } from '../src/views/QueryView'
import { resetScopesForTests } from '../src/scope'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const ROWS = { columns: ['path', 'bytes'], rows: [['reports/q1.pdf', '1000']], elapsedMs: 3, truncated: true }
const LIBRARY = {
  id: 'kb', label: 'Knowledge base', primary: true, writable: true, pinned: true, source: true, fullExport: false,
  caps: { index: true, fullText: true, vectors: false },
  access: { where: 'here', readAs: 'studio', write: true, index: 'built' },
}

let exports: any[] = []
beforeEach(() => {
  resetScopesForTests()
  exports = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url === '/api/query/saved') return json([])
    if (url === '/api/query') return json(ROWS)
    if (url === '/api/query/export') { exports.push(JSON.parse(String(init?.body))); return json({ message: 'refused' }, 403) }
    if (url === '/api/config') return json({ appName: 'Studio', settingsLocked: true, libraries: [LIBRARY] })
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('exporting where people sign in', () => {
  it('Export saves the rows shown as CSV for a person who is not one of the Studio\'s administrators', async () => {
    const blobs: Blob[] = []
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: (b: Blob) => { blobs.push(b); return 'blob:x' }, revokeObjectURL: () => {} }))
    const names: string[] = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { names.push(this.download) })
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(names).toHaveLength(1))
    expect(names[0]).toMatch(/^query-\d{4}-\d\d-\d\d-\d{4}\.csv$/)
    expect(exports).toHaveLength(0)
    const text = await new Promise<string>(ok => { const r = new FileReader(); r.onload = () => ok(String(r.result)); r.readAsText(blobs[0]) })
    expect(text).toBe('path,bytes\r\nreports/q1.pdf,1000\r\n')
  })

  it('offers no arrow at all to a person who may not run a full export', async () => {
    render(<QueryView onOpen={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Run query' }))
    await screen.findByText('reports/q1.pdf')
    expect(screen.getByRole('button', { name: 'Export' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'More export choices' })).toBeNull()
    expect(screen.queryByText('Full query, kept on the server')).toBeNull()
    expect(screen.queryByText('Full query, downloaded')).toBeNull()
    expect(exports).toHaveLength(0)
  })
})
