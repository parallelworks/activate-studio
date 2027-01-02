import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { Viewer } from '../src/components/Viewer'

vi.mock('pdfjs-dist/legacy/build/pdf.worker.min.mjs?url', () => ({ default: '/assets/pdf.worker.mjs' }))
vi.mock('pdfjs-dist/legacy/build/pdf.mjs', () => ({
  GlobalWorkerOptions: {},
  getDocument: () => ({ promise: Promise.reject(new Error('not drawn here')), destroy: async () => {} }),
}))

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

afterEach(() => { vi.unstubAllGlobals() })

// Another PDF opened shows nothing of the last one's reading (its Stop, how
// far) before its own answer, and the last one's reading ending does not
// have the new one read again.
it('a second file opened shows only its own reading of the remaining pages', async () => {
  let release: (r: Response) => void = () => {}
  let loadB: () => void = () => {}
  const bLoaded = new Promise<void>(resolve => { loadB = resolve })
  const files: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
    if (url.startsWith('/api/kb/file')) {
      files.push(p)
      if (p === 'scans/b.pdf') await bLoaded
      return json({ path: p, kind: 'extracted', size: 10, mtime: 1, truncated: false, content: `the words of ${p}`, source: 'extracted', format: 'text', textFrom: 'read', pagesNotRead: { pages: 40, unread: 10, said: 'Pages 31 to 40 of 40 were not read.' } })
    }
    if (url.startsWith('/api/pages/read')) {
      if (p === 'scans/a.pdf') return json({ state: { asked: true, reading: true, ahead: 0, read: 8, left: 2, secondsPerPage: 1 }, may: true, mayWhy: null, readable: 2 })
      return new Promise<Response>(resolve => { release = resolve })
    }
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/kb/pdf-info')) return json({ error: 'no pages here' }, 415)
    return json({})
  }))
  const { rerender } = render(<Viewer path="scans/a.pdf" onDeleted={() => {}} />)
  fireEvent.click(await screen.findByRole('tab', { name: 'Indexed text' }))
  expect(await screen.findByText(/8 read, 2 left/)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Stop' })).toBeInTheDocument()

  rerender(<Viewer path="scans/b.pdf" onDeleted={() => {}} />)
  // While the new file loads.
  await new Promise(r => setTimeout(r, 30))
  expect(screen.queryByText(/8 read, 2 left/)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
  loadB()
  fireEvent.click(await screen.findByRole('tab', { name: 'Indexed text' }))
  await screen.findByText('the words of scans/b.pdf')
  expect(screen.queryByText(/8 read, 2 left/)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
  const read = files.length
  release(json({ state: { asked: false, reading: false, ahead: 0, secondsPerPage: 1 }, may: true, mayWhy: null, readable: 10 }))
  expect(await screen.findByRole('button', { name: 'Read the remaining pages' })).toBeInTheDocument()
  // Not read again: this file's reading did not end.
  await new Promise(r => setTimeout(r, 30))
  expect(files.length).toBe(read)
})
