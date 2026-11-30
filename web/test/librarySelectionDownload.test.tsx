import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LibraryView } from '../src/views/LibraryView'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { resetTransfersProbe } from '../src/transferApi'

// A checkbox forwards its press as a PointerEvent, which jsdom does not have.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

// In the Library, picking several files and folders offers Download, which
// asks the Studio for one zip of them and saves it by the id it gives.
const lib = { id: 'kb', label: 'Projects', primary: true, writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } }
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const entry = (path: string, type: 'dir' | 'file') => ({ name: path.split('/').pop(), path, type, size: 10, mtime: 0 })

let posted: unknown[]
let clicked: { href: string; download: string }[]
beforeEach(() => {
  resetTransfersProbe()
  posted = []
  clicked = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    clicked.push({ href: this.getAttribute('href') ?? '', download: this.download })
  })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib] })
    if (url.startsWith('/api/kb/tree')) return json({ path: '', entries: [entry('reports', 'dir'), entry('notes.md', 'file')] })
    if (url === '/api/kb/download-items') {
      posted.push(JSON.parse(String(init?.body)))
      return json({ id: 'sel1', name: 'Projects.zip', files: 4, bytes: 4096 })
    }
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb') })

const configLoaded = async () => { await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) }) }

describe('Download of a selection in the Library', () => {
  it('downloads the files and folders picked as one zip', async () => {
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    await screen.findByText('reports')
    fireEvent.click(screen.getByRole('button', { name: /^Select multiple items/ }))
    const boxes = await screen.findAllByRole('checkbox', { name: 'Select' })
    for (const b of boxes) fireEvent.click(b)
    await screen.findByText('2 selected')
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Download' })); await new Promise(r => setTimeout(r, 20)) })
    expect(posted).toEqual([{ paths: expect.arrayContaining(['reports', 'notes.md']) }])
    expect(clicked).toEqual([{ href: '/api/kb/download-items/sel1', download: 'Projects.zip' }])
  })

  it('offers Download for the selection on a right-click of one of its rows', async () => {
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    await screen.findByText('reports')
    fireEvent.click(screen.getByRole('button', { name: /^Select multiple items/ }))
    for (const b of await screen.findAllByRole('checkbox', { name: 'Select' })) fireEvent.click(b)
    fireEvent.contextMenu(screen.getByText('notes.md'))
    const item = await screen.findByRole('menuitem', { name: /^Download 2 items as zip/ })
    await act(async () => { fireEvent.click(item); await new Promise(r => setTimeout(r, 20)) })
    expect(posted).toHaveLength(1)
  })
})
