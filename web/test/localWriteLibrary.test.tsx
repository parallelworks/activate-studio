import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LibraryView } from '../src/views/LibraryView'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { resetTransfersProbe } from '../src/transferApi'
import { createTransfersMock, MOCK_LOCATIONS } from './transfersMock'

// A library of a folder on this computer is changed in the Library page as
// its writable says, and a delete there names the library, since the files
// go from the disk itself.
const lib = (id: string, label: string, extra: Record<string, unknown> = {}) => ({
  id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, ...extra,
})
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const dir = (path: string) => ({ name: path.split('/').pop(), path, type: 'dir', size: 0, mtime: 0 })
const file = (path: string) => ({ name: path.split('/').pop(), path, type: 'file', size: 10, mtime: 0 })

function serve(papers: Record<string, unknown>) {
  const mock = createTransfersMock({ locations: MOCK_LOCATIONS })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith('/api/transfers')) {
      const r = mock.handle(init?.method ?? 'GET', url, init?.body ? JSON.parse(String(init.body)) : undefined)
      return json(r.body, r.status)
    }
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects'), lib('papers', 'Papers', papers)] })
    if (url.startsWith('/api/kb/tree')) {
      const at = new URL(url, 'http://x').searchParams.get('path') ?? ''
      return json({ path: at, entries: at === '' ? [dir('reports'), file('notes.md')] : [] })
    }
    return json({})
  }))
}

beforeEach(() => {
  resetTransfersProbe()
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb') })

const configLoaded = async () => { await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) }) }
const item = (name: string) => screen.getByRole('menuitem', { name: new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`) })
const CHANGES = ['New folder', 'Upload files…', 'Rename…', 'Cut', 'Delete folder…']
const WRITE = { writable: true, writeChoice: { on: true }, access: { where: 'here', readAs: 'studio', write: true, index: 'built' } }
const READ = { writable: false, writeChoice: { on: false }, access: { where: 'here', readAs: 'studio', write: false, index: 'built' } }

describe('a folder on this computer, Read and write', () => {
  it('offers every change, and a delete names the library first', async () => {
    serve(WRITE)
    await configLoaded()
    setLibrary('papers')
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    fireEvent.contextMenu(await screen.findByText('reports'))
    await screen.findByRole('menuitem', { name: /^Rename/ })
    for (const name of CHANGES) expect(item(name), name).not.toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(item('Delete folder…'))
    expect(await screen.findByTestId('delete-local')).toHaveTextContent('It is deleted from Papers, a folder on this computer, and cannot be restored.')
  })
})

describe('a folder on this computer, Read only', () => {
  it('offers no change', async () => {
    serve(READ)
    await configLoaded()
    setLibrary('papers')
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    fireEvent.contextMenu(await screen.findByText('reports'))
    await screen.findByRole('menuitem', { name: /^Download as zip/ })
    for (const name of CHANGES) expect(item(name), name).toHaveAttribute('aria-disabled', 'true')
  })
})

describe('the main library on a Studio nobody signs in to', () => {
  it('says nothing of a folder on this computer in its delete', async () => {
    serve(WRITE)
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    fireEvent.contextMenu(await screen.findByText('notes.md'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /^Delete/ }))
    await screen.findByText('Delete this file?')
    expect(screen.queryByTestId('delete-local')).toBeNull()
  })
})
