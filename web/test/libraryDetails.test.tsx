import { act, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { formatBytes } from '@parallelworks/ui'
import { setLibrary } from '../src/api'
import { forgetAppConfigForTests, type AppConfig } from '../src/config'
import { reloadPanelState } from '../src/panelState'
import { selectLibraryEntry } from '../src/components/LibraryDetails'
import { StatusPanel, resetStatusPanelForTests } from '../src/components/StatusPanel'

// The Library page's Details card in the status panel: what is selected in
// the tree, described from its index (GET /api/kb/details).

const lib = { id: 'kb', label: 'Notes', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: false } }
const cfg: AppConfig = {
  appName: 'Studio', iconUrl: null, iconUrlDark: null, faviconUrl: null, faviconUrlDark: null, theme: 'light', accent: 'navy', surface: 'neutral',
  kbLabel: 'Notes', suggestedPrompts: [], bannerText: '', bannerColor: '#000', bannerWhenEmbedded: false,
  user: { id: 'u1', username: 'me' }, loaded: true, platform: false, libraries: [lib],
}
const base = { library: { id: 'kb', label: 'Notes', kind: 'Main folder', site: null, writable: true }, index: '/home/alex/.studio/gufi/Notes', fullText: true, ms: 12 }
const DETAILS: Record<string, unknown> = {
  '': { ...base, path: '', name: 'Notes', type: 'dir', size: 5_300_000, files: 120, dirs: 9, mtime: Math.floor(Date.now() / 1000) - 3600,
    types: [{ ext: 'pdf', count: 20, bytes: 4_000_000 }, { ext: 'md', count: 90, bytes: 1_200_000 }], labels: { own: [], inherited: [], within: [{ label: 'project', count: 12 }] } },
  papers: { ...base, path: 'papers', name: 'papers', type: 'dir', size: 4_100_000, files: 22, dirs: 2, mtime: Math.floor(Date.now() / 1000) - 60,
    types: [{ ext: 'pdf', count: 20, bytes: 4_000_000 }], labels: { own: ['research'], inherited: [], within: [{ label: 'draft', count: 3 }] } },
  'papers/a.pdf': { ...base, path: 'papers/a.pdf', name: 'a.pdf', type: 'file', size: 200_000, files: 1, dirs: 0, mtime: Math.floor(Date.now() / 1000) - 60,
    types: [{ ext: 'pdf', count: 1, bytes: 200_000 }], labels: { own: ['draft'], inherited: ['research'], within: [] } },
}
let asked: string[] = []

beforeEach(() => {
  asked = []
  localStorage.clear()
  localStorage.setItem('ade-status-panel', '1')
  reloadPanelState()
  resetStatusPanelForTests()
  setLibrary('kb')
  selectLibraryEntry(null)
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url)
    if (url.startsWith('/api/kb/details')) {
      const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
      if (p === 'fresh') return new Response(JSON.stringify({ error: 'fresh is not in the index yet' }), { status: 404 })
      return new Response(JSON.stringify(DETAILS[p]), { status: 200 })
    }
    return new Response('{}', { status: 404 })
  }))
})
afterEach(() => { vi.unstubAllGlobals() })

const card = () => screen.getByRole('button', { name: /^Details/ }).closest('section') as HTMLElement
const detailsAsked = () => asked.filter(u => u.startsWith('/api/kb/details'))

describe('the Details card', () => {
  it('reads what is selected again when the library changes, as after a transfer', async () => {
    const { unmount } = render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByText('120')).toBeInTheDocument()
    DETAILS[''] = { ...(DETAILS[''] as object), files: 119 }
    act(() => { window.dispatchEvent(new Event('ade-kb-changed')) })
    expect(await within(card()).findByText('119')).toBeInTheDocument()
    expect(detailsAsked()).toEqual(['/api/kb/details?path=', '/api/kb/details?path='])
    DETAILS[''] = { ...(DETAILS[''] as object), files: 120 }
    unmount()
    window.dispatchEvent(new Event('ade-kb-changed'))
  })

  it('describes the library with nothing selected, then the folder chosen', async () => {
    render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByText(`Notes · ${formatBytes(5_300_000)}`)).toBeInTheDocument()
    const c = card()
    expect(within(c).getByText('120')).toBeInTheDocument()
    expect(within(c).getByText('Largest types')).toBeInTheDocument()
    expect(within(c).getByText('.pdf')).toBeInTheDocument()
    expect(within(c).getByText('project 12')).toBeInTheDocument()
    expect(within(c).getByTitle('/home/alex/.studio/gufi/Notes')).toHaveTextContent(/^\/home\/alex\/\.studio\/gufi\/Notes$/)

    act(() => selectLibraryEntry({ path: 'papers', isDir: true }))
    expect(await within(card()).findByText(`papers · ${formatBytes(4_100_000)}`)).toBeInTheDocument()
    expect(within(card()).getByText('research')).toBeInTheDocument()
    expect(within(card()).getByText('draft 3')).toBeInTheDocument()
    expect(detailsAsked()).toEqual(['/api/kb/details?path=', '/api/kb/details?path=papers'])
  })

  it('gives the main folder by its own folder, as Settings does, not its index', async () => {
    const was = DETAILS['']
    DETAILS[''] = { ...(was as object), folder: '/home/alex/Notes' }
    try {
      render(<StatusPanel view="library" cfg={cfg} />)
      // Read afresh: the card keeps what it read for a while.
      act(() => { window.dispatchEvent(new Event('ade-kb-changed')) })
      const path = await within(card()).findByTitle('/home/alex/Notes')
      expect(path).toHaveTextContent(/^\/home\/alex\/Notes$/)
      expect(within(card()).queryByTitle('/home/alex/.studio/gufi/Notes')).toBeNull()
      expect(within(card()).getByRole('button', { name: /folder path/i })).toBeInTheDocument()
    } finally { DETAILS[''] = was }
  })

  it('describes a file: its size, when it changed, and its own and inherited labels', async () => {
    selectLibraryEntry({ path: 'papers/a.pdf', isDir: false })
    render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByText(`a.pdf · ${formatBytes(200_000)}`)).toBeInTheDocument()
    expect(within(card()).getByText('Modified')).toBeInTheDocument()
    expect(within(card()).queryByText('Files')).toBeNull()
    expect(within(card()).getByTitle('From a folder above')).toHaveTextContent('research')
  })

  it('says what the server said when a folder is not indexed yet', async () => {
    selectLibraryEntry({ path: 'fresh', isDir: true })
    render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByText('fresh is not in the index yet')).toBeInTheDocument()
  })

  it('with all libraries, waits for a choice; on other pages it is not there and asks nothing', async () => {
    setLibrary('all')
    const { unmount } = render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByText(/Select a folder or file in the tree/)).toBeInTheDocument()
    expect(detailsAsked()).toEqual([])
    act(() => selectLibraryEntry({ path: 'kb/papers', isDir: true }))
    await waitFor(() => expect(detailsAsked()).toEqual(['/api/kb/details?path=papers']))
    unmount()
    setLibrary('kb')
    asked = []
    render(<StatusPanel view="search" cfg={cfg} />)
    await new Promise(r => setTimeout(r, 200))
    expect(screen.queryByRole('button', { name: /^Details/ })).toBeNull()
    expect(detailsAsked()).toEqual([])
  })
})

describe('a remote library\'s whole index', () => {
  it('shows the connection test\'s counts and is counted only when asked', async () => {
    const remote = { ...lib, id: 'u-box', label: 'Box', primary: false, writable: false, pinned: false }
    const site = { library: { id: 'u-box', label: 'Box', kind: 'GUFI index on me@box over ssh', site: 'me@box', writable: false }, index: 'me@box:/idx/proj', fullText: false, ms: 3 }
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      asked.push(url)
      const counted = url.includes('count=1')
      return new Response(JSON.stringify(counted
        ? { ...site, path: '', name: 'Box', type: 'dir', size: 9_000_000, files: 1_500_000, dirs: 449_063, mtime: Math.floor(Date.now() / 1000) - 60, types: [{ ext: 'dat', count: 10, bytes: 9_000_000 }], labels: { own: [], inherited: [], within: [] }, counted: true }
        : { ...site, path: '', name: 'Box', type: 'dir', size: 0, files: 1_500_000, dirs: 449_063, mtime: 0, types: [], labels: { own: [], inherited: [], within: [] }, counted: false }), { status: 200 })
    }))
    setLibrary('u-box')
    render(<StatusPanel view="library" cfg={{ ...cfg, libraries: [lib, remote] }} />)
    expect(await within(card()).findByText('Box · 1,500,000 files')).toBeInTheDocument()
    expect(card()).toHaveTextContent(/As of its connection test\. Size and types need a pass over the whole index on me@box/)
    expect(detailsAsked()).toEqual(['/api/kb/details?path=&library=u-box'])
    act(() => { within(card()).getByRole('button', { name: 'Count size and types' }).click() })
    expect(await within(card()).findByText(`Box · ${formatBytes(9_000_000)}`)).toBeInTheDocument()
    expect(within(card()).getByText('Largest types')).toBeInTheDocument()
    expect(detailsAsked()).toEqual(['/api/kb/details?path=&library=u-box', '/api/kb/details?path=&count=1&library=u-box'])
  })

  it('names the host as it was added everywhere, not by the address ssh reaches', async () => {
    const remote = { ...lib, id: 'u-lab', label: 'Lab', primary: false, writable: false, pinned: false, site: 'me@127.0.0.1',
      access: { where: 'system', system: 'me@labhost', via: 'ssh', copied: false, liveOriginals: false } } as unknown as NonNullable<AppConfig['libraries']>[number]
    const own = { ...cfg, libraries: [lib, remote] }
    const site = { library: { id: 'u-lab', label: 'Lab', kind: 'Built on me@labhost over ssh', site: 'me@127.0.0.1', writable: false }, index: 'me@labhost:/idx/lab', fullText: true, ms: 3 }
    vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(url === '/api/config' ? own : { ...site, path: '', name: 'Lab', type: 'dir', size: 0, files: 15, dirs: 2, mtime: 0, types: [], labels: { own: [], inherited: [], within: [] }, counted: false }), { status: 200 })))
    setLibrary('u-lab')
    forgetAppConfigForTests()
    render(<StatusPanel view="library" cfg={own} />)
    await waitFor(() => expect(card()).toHaveTextContent('need a pass over the whole index on me@labhost, which'))
    expect(card()).not.toHaveTextContent('127.0.0.1')
    // Both lines draw the machine as a machine, with its icon.
    expect(within(card()).getAllByTestId('machine-label').map(e => e.textContent)).toEqual(['me@labhost', 'me@labhost'])
    forgetAppConfigForTests()
  })

  it('with no count from anywhere, as the shared library read as you, says it is not counted, never 0 files', async () => {
    const remote = { ...lib, id: 'u-home', label: 'Box', primary: false, writable: false, pinned: false }
    const site = { library: { id: 'u-home', label: 'Box', kind: 'Read as you on home', site: 'home', writable: false }, index: null, fullText: true, ms: 3 }
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      asked.push(url)
      return new Response(JSON.stringify({ ...site, path: '', name: 'Box', type: 'dir', size: 0, files: 0, dirs: 0, mtime: 0, types: [], labels: { own: [], inherited: [], within: [] }, counted: false, unknown: true }), { status: 200 })
    }))
    setLibrary('u-home')
    render(<StatusPanel view="library" cfg={{ ...cfg, libraries: [lib, remote] }} />)
    expect(await within(card()).findByText(/^Not counted yet\. Its files, folders, size and types need a pass/)).toBeInTheDocument()
    expect(card()).not.toHaveTextContent(/0 files|Folders0|Files0/)
    expect(within(card()).getByRole('button', { name: 'Count size and types' })).toBeInTheDocument()
  })
})
