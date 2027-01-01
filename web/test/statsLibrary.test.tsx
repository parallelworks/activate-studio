import { act, render, renderHook, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { resetMapLibrariesForTests, saveMapLibrary, useMapLibrary } from '../src/mapLibrary'

// Stats for a library other than the main one shows that library: its maps
// follow the page's choice, and the main library's index runs are not
// listed as its own.
const LIBS = [{ id: 'kb' }, { id: 'u-mine' }, { id: 'ref' }]

describe('the maps follow the library Stats shows', () => {
  beforeEach(() => resetMapLibrariesForTests())

  it('opens on the page\'s library when it is not the main one', () => {
    saveMapLibrary('topology', 'ref')
    const { result } = renderHook(() => useMapLibrary('topology', LIBS, 'kb', 'u-mine'))
    expect(result.current[0]).toBe('u-mine')
  })

  it('keeps the choice made here while the page shows the main library, and follows a switch', () => {
    saveMapLibrary('topology', 'ref')
    const { result, rerender } = renderHook(({ follow }) => useMapLibrary('topology', LIBS, 'kb', follow), { initialProps: { follow: 'kb' as string } })
    expect(result.current[0]).toBe('ref')
    rerender({ follow: 'u-mine' })
    expect(result.current[0]).toBe('u-mine')
    rerender({ follow: 'kb' })
    expect(result.current[0]).toBe('kb')
    // All libraries has no map of its own: the map stays where it is.
    rerender({ follow: 'all' })
    expect(result.current[0]).toBe('kb')
  })

  it('falls back when the page\'s library has no map', () => {
    const { result } = renderHook(() => useMapLibrary('topology', [{ id: 'kb' }], 'kb', 'u-mine'))
    expect(result.current[0]).toBe('kb')
  })
})

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const lib = (id: string, label: string) => ({ id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } })

describe('Index runs on Stats', () => {
  beforeEach(() => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects'), lib('u-mine', 'zz-mine')] })
      if (url.startsWith('/api/tags')) return json({ tags: [] })
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/index/status')) return json({ indexed: true, running: false, runs: [{ id: 1, kind: 'sync', label: 'Syncing changes', state: 'done', ms: 54, finishedAt: new Date().toISOString(), phases: [] }] })
      return json({})
    }))
  })
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

  it('are the main library\'s, so another library says where its own index is', async () => {
    setLibrary('u-mine')
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    // The view is imported and drawn here: under a full parallel run that
    // takes longer than the defaults allow.
    expect(await screen.findByText(/The index runs listed here are the main library's\. zz-mine has its own index/, undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update index' })).toBeNull()
  }, 20_000)
})

// While the shared library follows its folders' permissions, or that is not
// known, its counts and queries can be refused. Stats says why once, and no
// tile or list is left loading.
describe('Stats where the shared library refuses its counts', () => {
  const why = 'Only administrators can open the shared library until its access setting is checked.'
  beforeEach(() => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects')] })
      if (url.startsWith('/api/tags')) return json({ error: why, folderPermissions: true }, 403)
      if (url.startsWith('/api/kb/stats')) return json({ error: why, folderPermissions: true }, 403)
      if (url.startsWith('/api/query')) return json({ error: why, folderPermissions: true }, 403)
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/index/status')) return json({ indexed: true, running: false, scan: null, lastSweepAt: null, sweepIntervalSec: 0 })
      return json({})
    }))
  })
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

  it('shows the server\'s sentence, and leaves nothing loading', async () => {
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText(why, undefined, { timeout: 10_000 })).toBeInTheDocument()
    const lists = ['Largest files', 'Changed in the last 7 days'].map(h => screen.getByRole('heading', { name: h }).closest('section')!)
    for (const s of lists) expect(s.textContent).toContain('Not available.')
    expect(screen.getAllByText('n/a').length).toBe(3)
    expect(screen.queryAllByText('Loading…')).toEqual([])
    expect(screen.queryAllByRole('status', { name: 'Loading…' })).toEqual([])
  }, 20_000)
})

// A refusal that is not the folder permissions' (no folderPermissions in
// it) is as before the setting: no sentence, no n/a.
describe('Stats where something else refuses its counts', () => {
  const why = 'Something else refused this.'
  beforeEach(() => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects')] })
      if (url.startsWith('/api/tags')) return json({ error: why }, 403)
      if (url.startsWith('/api/kb/stats')) return json({ error: why }, 403)
      if (url.startsWith('/api/query')) return json({ error: why }, 503)
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/index/status')) return json({ indexed: true, running: false, scan: null, lastSweepAt: null, sweepIntervalSec: 0 })
      return json({})
    }))
  })
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

  it('says nothing of it and shows no n/a', async () => {
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 300)) })
    expect(screen.queryByText(why)).toBeNull()
    expect(screen.queryAllByText('n/a')).toEqual([])
    expect(screen.queryAllByText('Not available.')).toEqual([])
  }, 20_000)
})

// The count tiles follow the counts' own request: a refusal of the lists
// leaves them loading until the counts answer, and only a refusal of the
// counts themselves shows n/a, with Storage by file type not available.
describe('Stats tiles follow the counts alone', () => {
  const why = 'Not available while the shared library follows its folders’ permissions (Preview): Query does not read it as you yet.'
  let countsAnswer: ((r: Response) => void) | null = null
  const stub = (counts: () => Promise<Response>, query: () => Response) => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects')] })
      if (url.startsWith('/api/tags')) return json({ tags: [] })
      if (url.startsWith('/api/kb/stats')) return counts()
      if (url.startsWith('/api/query')) return query()
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/index/status')) return json({ indexed: true, running: false, scan: null, lastSweepAt: null, sweepIntervalSec: 0 })
      return json({})
    }))
  }
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb'); countsAnswer = null })

  it('loads while the lists are refused at once and the counts come late, then shows them', async () => {
    stub(() => new Promise<Response>(res => { countsAnswer = res }), () => json({ error: why, folderPermissions: true }, 403))
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText(why, undefined, { timeout: 10_000 })).toBeInTheDocument()
    const lists = ['Largest files', 'Changed in the last 7 days'].map(h => screen.getByRole('heading', { name: h }).closest('section')!)
    for (const s of lists) expect(s.textContent).toContain('Not available.')
    expect(screen.queryAllByText('n/a')).toEqual([])
    const storage = screen.getByRole('heading', { name: 'Storage by file type' }).closest('section')!
    expect(storage.textContent).not.toContain('Not available.')
    expect(countsAnswer).not.toBeNull()
    await act(async () => { countsAnswer!(json({ files: 1234, dirs: 56, totalBytes: 2048, byExt: [{ ext: 'md', bytes: 2048, count: 1234 }] })); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText('1,234', undefined, { timeout: 5_000 })).toBeInTheDocument()
    expect(screen.queryAllByText('n/a')).toEqual([])
    expect(storage.textContent).toContain('.md')
  }, 20_000)

  it('shows n/a, and Storage by file type not available, where the counts themselves are refused', async () => {
    stub(async () => json({ error: why, folderPermissions: true }, 403), () => json({ columns: ['path', 'size', 'modified'], rows: [] }))
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText(why, undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(screen.getAllByText('n/a').length).toBe(3)
    const storage = screen.getByRole('heading', { name: 'Storage by file type' }).closest('section')!
    expect(storage.textContent).toContain('Not available.')
    expect(screen.queryAllByRole('status', { name: 'Loading…' })).toEqual([])
  }, 20_000)
})

// Across libraries the same path can be in more than one: three lines read
// alike, with the library only in their titles.
describe('the file lists on Stats', () => {
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })
  it('name each file\'s library across libraries, and none for one library', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects'), lib('field', 'Field')] })
      if (url.startsWith('/api/tags')) return json({ tags: [] })
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/query')) {
        return json(JSON.parse(String(init?.body)).library === 'all'
          ? { columns: ['library', 'path', 'bytes', 'modified'], rows: [['Projects', 'long/a.md', '2048', '2026-12-01'], ['Field', 'long/a.md', '2048', '2026-12-01']], rowLibraries: ['kb', 'field'] }
          : { columns: ['path', 'bytes', 'modified'], rows: [['long/a.md', '2048', '2026-12-01']] })
      }
      return json({})
    }))
    setLibrary('all')
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    const rows = (title: string) => [...(screen.getByText(title).closest('section') as HTMLElement).querySelectorAll('.ov-row')].map(r => [...r.children].map(c => c.textContent).join(' | '))
    await waitFor(() => expect(rows('Largest files')).toEqual(['long/a.md | Projects | 2.0 KB', 'long/a.md | Field | 2.0 KB']), { timeout: 10_000 })
    expect(rows('Changed in the last 7 days')).toEqual(['long/a.md | Projects | 2026-12-01', 'long/a.md | Field | 2026-12-01'])
    act(() => setLibrary('kb'))
    await waitFor(() => expect(rows('Largest files')).toEqual(['long/a.md | 2.0 KB']))
  }, 20_000)
})
