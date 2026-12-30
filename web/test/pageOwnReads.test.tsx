import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SearchBox } from '../src/components/SearchBox'
import { MentionPalette } from '../src/components/MentionPalette'
import { Viewer } from '../src/components/Viewer'
import { Explorer } from '../src/components/Explorer'
import { TransferPane } from '../src/components/TransferPane'
import { TransfersSettingsSection } from '../src/components/TransfersSettingsSection'
import { selectLibraryEntry, useEntryDetails } from '../src/components/LibraryDetails'
import { SearchView } from '../src/views/SearchView'
import type { TransferLocation } from '../src/transferApi'
import { createTransfersMock } from './transfersMock'

// What the page reads by itself (a pause in typing, the window coming
// back, a change made elsewhere, a timer) says so (X-Studio-Auto): the
// server then signs in to no computer that refused the sign-in. Each such
// read would otherwise be a refused login there, and some sites lock an
// account after a few. What a person does (Enter, Reload, Refresh,
// opening a folder) does not say so, and may try that computer once.

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })

let calls: { url: string; auto: boolean }[] = []
let transfers: ReturnType<typeof createTransfersMock> | null = null
beforeEach(() => {
  calls = []
  transfers = null
  Element.prototype.scrollIntoView = () => {}
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    calls.push({ url, auto: new Headers(init?.headers).get('X-Studio-Auto') === '1' })
    if (transfers && url.startsWith('/api/transfers')) {
      const r = transfers.handle(init?.method ?? 'GET', url, init?.body ? JSON.parse(String(init.body)) : undefined)
      return json(r.body, r.status)
    }
    const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [] })
    if (url.startsWith('/api/search')) return json({ hits: [{ path: 'papers/a.md', name: 'a.md' }] })
    if (url.startsWith('/api/kb/tree')) return json({ path: p, entries: p ? [{ type: 'file', name: 'a.md', path: `${p}/a.md` }] : [{ type: 'dir', name: 'papers', path: 'papers' }] })
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/kb/stat')) return json({ type: 'file', size: 4, mtime: 10, ns: 10e9 })
    if (url.startsWith('/api/kb/file')) return json({ path: p, kind: 'text', source: 'raw', content: 'Plan', size: 4, mtime: 10, truncated: false })
    if (url.startsWith('/api/kb/details')) return json({ path: p, type: 'dir' })
    if (url.startsWith('/api/transfers/browse')) return json({ path: '', parent: null, truncated: false, entries: [{ name: 'a.txt', type: 'file', size: 1, mtime: '' }] })
    return json({})
  }))
})
afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllGlobals(); selectLibraryEntry(null) })

const sent = (prefix: string) => calls.filter(c => c.url.startsWith(prefix)).map(c => c.auto)
const since = (n: number, prefix: string) => calls.slice(n).filter(c => c.url.startsWith(prefix)).map(c => c.auto)
const settle = (ms = 300) => act(async () => { await new Promise(r => setTimeout(r, ms)) })

describe('the page\'s own reads say so', () => {
  it('the search box: what a pause in typing looks up is the page\'s own', async () => {
    render(<SearchBox pages={[]} files contents onPage={() => {}} onFile={() => {}} onContents={() => {}} />)
    const box = screen.getByRole('combobox')
    for (const c of 'quote') {
      await userEvent.type(box, c)
      await settle(200)
    }
    expect(sent('/api/search').length).toBeGreaterThanOrEqual(3)
    expect(sent('/api/search').every(Boolean)).toBe(true)
  })

  it('the Search page: the search sent with Enter or the button is the person\'s', async () => {
    render(<SearchView onOpen={() => {}} />)
    const box = await screen.findByRole('searchbox').catch(() => screen.getAllByRole('textbox')[0])
    await userEvent.type(box, 'quotes{Enter}')
    await waitFor(() => expect(sent('/api/search')).toEqual([false]))
    fireEvent.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() => expect(sent('/api/search')).toEqual([false, false]))
  })

  it('the @ palette: the folder it lists and the names it looks up as a name is typed', async () => {
    const canvas = { current: null as HTMLDivElement | null }
    render(<><div ref={el => { canvas.current = el }}><textarea /></div><MentionPalette canvas={canvas} /></>)
    const ta = document.querySelector('textarea')!
    ta.focus()
    await userEvent.type(ta, '@')
    await settle(100)
    for (const c of 'plan') {
      await userEvent.type(ta, c)
      await settle(200)
    }
    expect(sent('/api/kb/tree').length).toBeGreaterThanOrEqual(1)
    expect(sent('/api/search').length).toBeGreaterThanOrEqual(1)
    expect([...sent('/api/kb/tree'), ...sent('/api/search')].every(Boolean)).toBe(true)
  })

  it('an open file: looked at again as the window comes back or a library changes, and Reload is the person\'s', async () => {
    render(<Viewer path="notes/plan.md" onDeleted={() => {}} />)
    await waitFor(() => expect(sent('/api/kb/file')).toEqual([false]))
    await settle(50)
    const n = calls.length
    act(() => { window.dispatchEvent(new Event('focus')) })
    await settle(50)
    act(() => { window.dispatchEvent(new Event('ade-kb-changed')) })
    await settle(50)
    act(() => { window.dispatchEvent(new Event('ade-tags-changed')) })
    await settle(50)
    expect(since(n, '/api/kb/file')).toEqual([true, true])
    expect(since(n, '/api/kb/tags')).toEqual([true])
    const m = calls.length
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    await waitFor(() => expect(since(m, '/api/kb/file')).toEqual([false]))
  })

  it('Settings, Transfers: read again as the window comes back, by itself', async () => {
    transfers = createTransfersMock()
    render(<TransfersSettingsSection />)
    await screen.findByRole('table', { name: 'Saved locations' })
    await settle(50)
    const n = calls.length
    act(() => { window.dispatchEvent(new Event('focus')) })
    await settle(50)
    act(() => { document.dispatchEvent(new Event('visibilitychange')) })
    await settle(50)
    expect(since(n, '/api/transfers/locations').length).toBeGreaterThanOrEqual(1)
    expect(since(n, '/api/transfers/locations').every(Boolean)).toBe(true)
    expect(since(n, '/api/transfers/settings').every(Boolean)).toBe(true)
  })

  it('the Library tree: read again after a change by itself; a folder opened and Refresh are the person\'s', async () => {
    const tree = (props: Partial<Parameters<typeof Explorer>[0]> = {}) => (
      <Explorer onOpen={() => {}} onDirFocus={() => {}} selected={null} rootLabel="Library" multiSelected={new Set()} onToggleMulti={() => {}}
        onSelectRange={() => {}} onMoveInto={() => {}} onCopyInto={() => {}} onDropInto={() => {}} onLabel={() => {}} onContext={() => {}}
        selectMode={false} showLabels={false} showHidden={false} tagsTick={0} refreshTick={0} dragKind={() => null} dropKind={() => 'none'} {...props} />
    )
    const { rerender } = render(tree())
    await screen.findByText('papers')
    // The top as the page opens is the page's own (and so is its follow,
    // live.ts); the folder the person opened is theirs.
    expect(sent('/api/kb/tree').every(Boolean)).toBe(true)
    const o = calls.length
    fireEvent.click(screen.getByText('papers'))
    await screen.findByText('a.md')
    expect(since(o, '/api/kb/tree').filter(a => !a)).toHaveLength(1)
    const n = calls.length
    rerender(tree({ refreshTick: 1 }))
    await settle(50)
    rerender(tree({ refreshTick: 1, tagsTick: 1 }))
    await settle(50)
    expect(since(n, '/api/kb/tree').filter(Boolean).length).toBeGreaterThanOrEqual(4)
    expect(since(n, '/api/kb/tree').every(Boolean)).toBe(true)
    const m = calls.length
    rerender(tree({ refreshTick: 2, tagsTick: 1, personTick: 1 }))
    await settle(50)
    expect(since(m, '/api/kb/tree').filter(a => !a)).toHaveLength(2)
  })

  it('a Transfers pane: listed again after a transfer lands, by itself; its own Refresh is the person\'s', async () => {
    const location = { id: 'here', kind: 'local', label: 'This computer', detail: '', available: true, writable: true, browsable: true } as unknown as TransferLocation
    const pane = (k: number) => <TransferPane name="First location" locations={[location]} state={{ locationId: 'here', path: '', selected: [] }} onChange={() => {}} onLoaded={() => {}} refreshKey={k} />
    const { rerender } = render(pane(0))
    await screen.findByText('a.txt')
    expect(sent('/api/transfers/browse')).toEqual([false])
    rerender(pane(1))
    await waitFor(() => expect(sent('/api/transfers/browse')).toEqual([false, true]))
    fireEvent.click(screen.getByRole('button', { name: /refresh/i }))
    await waitFor(() => expect(sent('/api/transfers/browse')).toEqual([false, true, false]))
  })

  it('the details of what is selected: read again after a change by itself', async () => {
    renderHook(() => useEntryDetails(true))
    act(() => { selectLibraryEntry({ path: 'papers', isDir: true }) })
    await waitFor(() => expect(sent('/api/kb/details')).toEqual([false]))
    act(() => { window.dispatchEvent(new Event('ade-kb-changed')) })
    await waitFor(() => expect(sent('/api/kb/details')).toEqual([false, true]))
  })
})

// Every part of the page that reads by itself (on focus, on being shown
// again, on a timer, or on a change made elsewhere) and that can reach a
// library's computer is listed here with what it reads, and the reads are
// marked as the page's own; a new one fails until it is looked at.
const SRC = resolve(__dirname, '../src')
const TRIGGER = /addEventListener\(\s*['"](?:focus|visibilitychange|ade-kb-changed|ade-tags-changed)['"]|addEventListener\(\s*TRANSFER_SETTINGS_CHANGED|setInterval\(|shownInterval\(|onLibrariesChanged\(|onLibraryChange\(/
const REACHES = /\/api\/(?:kb\/|search|query|tags|live\/read|transfers\/(?:locations|browse|movers|settings))|\bapi\.(?:tree|file|tagsFor|details|search|stats|query|pdfInfo)\(|transferApi\.(?:locations|browse|movers|settings)\(|warmRemoteHosts\(|readAnswer\(/
// File: why its own reads are marked, or why they need nothing.
const LOOKED_AT: Record<string, string> = {
  'api.ts': 'warmRemoteHosts and the shared reads send AUTO_REQUEST; onLibraryChange only tells listeners',
  'live.ts': 'every followed read sends AUTO_REQUEST',
  'sharedRead.ts': 'readAnswer sends AUTO_REQUEST',
  'cloudHome.ts': 'GET /there tries a computer only with ?try=, after a Check or a search',
  'labelVocabulary.ts': 'the labels go through readAnswer',
  'components/Viewer.tsx': 'recheck and the labels on a change are AUTO; Reload, an edit closed or saved are the person\'s',
  'components/Explorer.tsx': 'a folder read again on a tick is AUTO; opened by a click, or Refresh (personTick), is the person\'s',
  'components/TransfersSettingsSection.tsx': 'the reads on focus, on being shown again and on activation are AUTO',
  'components/LibraryDetails.tsx': 'read again after a change (tick) is AUTO',
  'components/StatusFooter.tsx': 'the counts are followed reads (live.ts)',
  'components/CorpusMaps.tsx': 'the map is read from this computer\'s index; no library computer is asked',
  'components/ExtdbPreview.tsx': 'the export state is this computer\'s',
  'components/IndexingSection.tsx': 'the memory limit is this computer\'s',
  'components/LibrariesSection.tsx': 'the library lists are the Studio\'s records; the cards ask a computer only through /there',
  'components/LibrarySwitch.tsx': 'nothing is read',
  'views/LibraryView.tsx': 'the warm-up sends AUTO_REQUEST; the tree marks its ticks',
  'views/OverviewView.tsx': 'its lists are AUTO unless Refresh was pressed; the counts go through readAnswer',
  'App.tsx': 'the transfer summary is this computer\'s',
}

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap(n => {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) return sources(p)
    return /\.(ts|tsx)$/.test(n) ? [p] : []
  })
}

describe('reads the page makes by itself', () => {
  it('every part that can reach a library\'s computer by itself has been looked at', () => {
    const found = sources(SRC).filter(f => { const t = readFileSync(f, 'utf8'); return TRIGGER.test(t) && REACHES.test(t) })
      .map(f => relative(SRC, f).split('\\').join('/'))
    expect(found.filter(f => !(f in LOOKED_AT))).toEqual([])
  })

  it('the typed look-ups send the page\'s own header', () => {
    for (const f of ['components/SearchBox.tsx', 'components/MentionPalette.tsx']) {
      const t = readFileSync(join(SRC, f), 'utf8')
      for (const m of t.matchAll(/fetch\(`\/api\/(?:search|kb\/tree)[^\n]*/g)) expect(m[0], f).toContain('AUTO_REQUEST')
    }
  })
})
