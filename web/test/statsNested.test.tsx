import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const lib = (id: string, label: string) => ({ id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } })
const said = 'inner is inside Projects: its files are counted once in these totals.'

// Stats across all libraries, one inside another's folder: the total counts
// a file once and says so under the tiles, where each library's line keeps
// its own count; with no nesting it says nothing.
describe('Stats totals of nested libraries', () => {
  const stats = (nested?: string) => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb', 'Projects'), lib('inner', 'inner')] })
      if (url.startsWith('/api/kb/stats')) return json({ available: true, files: 4, dirs: 2, totalBytes: 100, byExt: [], nested, libraries: [
        { id: 'kb', label: 'Projects', available: true, files: 4, dirs: 2, totalBytes: 100 },
        { id: 'inner', label: 'inner', available: true, files: 2, dirs: 1, totalBytes: 40 },
      ] })
      if (url.startsWith('/api/tags')) return json({ tags: [] })
      if (url.startsWith('/api/semantic-maps')) return json({ maps: [] })
      if (url.startsWith('/api/index/status')) return json({ indexed: true, running: false, runs: [] })
      return json({})
    }))
  }
  beforeEach(() => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    setLibrary('all')
  })
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

  it('says the total counts them once', async () => {
    stats(said)
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText(said, undefined, { timeout: 10_000 })).toBeInTheDocument()
  }, 20_000)

  it('says nothing where no library is inside another', async () => {
    stats(undefined)
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(await screen.findByText('inner', undefined, { timeout: 10_000 })).toBeInTheDocument()
    expect(screen.queryByText(/counted once/)).toBeNull()
  }, 20_000)
})
