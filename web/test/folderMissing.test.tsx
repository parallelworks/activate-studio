import { render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLibrary, type PublicLibrary } from '../src/api'
import type { AppConfig } from '../src/config'
import { reloadPanelState } from '../src/panelState'
import { selectLibraryEntry } from '../src/components/LibraryDetails'
import { freshLibraries, librariesSummary, libraryLines, resetStatusPanelForTests, StatusPanel } from '../src/components/StatusPanel'
import { libraryAccess, readOnlyHint } from '../src/components/LibraryScope'

// A library of a folder on this computer whose folder was moved, renamed or
// deleted outside the Studio: Details and Status say so, with the folder
// and what to do, as the card does, never "writable".

const SAID = 'Its folder, /home/u/notes/inner, is not there now: it was moved, renamed or deleted, or its drive is not connected. Put it back or connect the drive, or remove the library.'
const caps = { index: true, fullText: true, vectors: false }
const INNER: PublicLibrary = { id: 'inner', label: 'inner', primary: false, writable: true, pinned: false, source: true, caps, writeChoice: { on: true } }
const GONE: PublicLibrary = { ...INNER, writable: false, writeChoice: { on: true, why: 'Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected.' }, missing: '/home/u/notes/inner' }

describe('Status', () => {
  it('takes what may be done in a library and whether its folder is there from the live list', () => {
    const [l] = freshLibraries([INNER], [GONE])
    expect(l.writable).toBe(false)
    expect(l.missing).toBe('/home/u/notes/inner')
  })
  it('says the folder is not found, with the folder, and what to do; no count and never writable', () => {
    const [line] = libraryLines([GONE], null, { libraries: [{ id: 'inner', label: 'inner', site: null, writable: false, available: true, files: 102 }] } as never)
    expect(line).toMatchObject({ kind: '/home/u/notes/inner', state: 'folder not found', tone: 'warning', count: null, note: SAID })
  })
  it('a folder found empty: indexed and counted as its index is, in amber, with the folder and what to do', () => {
    const empty = { ...INNER, empty: '/home/u/notes/inner' }
    expect(freshLibraries([INNER], [empty])[0].empty).toBe('/home/u/notes/inner')
    const [line] = libraryLines([empty], null, { libraries: [{ id: 'inner', label: 'inner', site: null, writable: true, available: true, files: 102 }] } as never)
    expect(line).toMatchObject({ kind: 'read and write', state: 'folder empty', tone: 'warning', count: '102 files',
      note: 'Its folder, /home/u/notes/inner, is empty now. If it is on a drive that is not connected, connect it. The index is kept as it was; Rebuild empties it.' })
  })
  it('the main folder not there: its way out is Change folder', () => {
    const [line] = libraryLines([{ ...INNER, id: 'kb', label: 'Notes', primary: true, writable: false, missing: '/home/u/Notes' }], null, null)
    expect(line).toMatchObject({ state: 'folder not found', note: 'Its folder, /home/u/Notes, is not there now: it was moved, renamed or deleted, or its drive is not connected. Put it back or connect the drive, or choose another with Change folder.' })
  })
  it('a folder found empty is not called unavailable in the heading', () => {
    const lines = libraryLines([INNER, { ...INNER, id: 'b', label: 'b', empty: '/home/u/b' }, { ...INNER, id: 'c', label: 'c', empty: '/home/u/c' }], null, null)
    expect(librariesSummary(lines, null)).toEqual({ text: '2 folders empty', tone: 'warning' })
    expect(librariesSummary([...lines, ...libraryLines([GONE], null, null)], null)).toEqual({ text: '1 unavailable', tone: 'warning' })
  })
  it('a folder there is counted as before', () => {
    const [line] = libraryLines([INNER], null, { libraries: [{ id: 'inner', label: 'inner', site: null, writable: true, available: true, files: 102 }] } as never)
    expect(line).toMatchObject({ kind: 'read and write', state: 'indexed', count: '102 files', note: null })
  })
})

describe('the switcher', () => {
  it('says Read and write, and why a library whose folder is gone is read only', () => {
    expect(libraryAccess(INNER)).toBe('Read and write')
    expect(readOnlyHint(GONE)).toBe(SAID)
  })
})

describe('Details', () => {
  const cfg: AppConfig = {
    appName: 'Studio', iconUrl: null, iconUrlDark: null, faviconUrl: null, faviconUrlDark: null, theme: 'light', accent: 'navy', surface: 'neutral',
    kbLabel: 'Notes', suggestedPrompts: [], bannerText: '', bannerColor: '#000', bannerWhenEmbedded: false,
    user: { id: 'u1', username: 'me' }, loaded: true, platform: false, libraries: [INNER],
  }
  const details = (library: Record<string, unknown>) => ({ library, index: '/home/u/.studio/libraries/inner/index', fullText: true, ms: 3, path: '', name: 'inner', type: 'dir',
    size: 1000, files: 100, dirs: 2, mtime: 1, types: [], labels: { own: [], inherited: [], within: [] } })
  let answer: unknown
  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('ade-status-panel', '1')
    reloadPanelState()
    resetStatusPanelForTests()
    setLibrary('inner')
    selectLibraryEntry(null)
    vi.stubGlobal('fetch', vi.fn(async (url: string) => url.startsWith('/api/kb/details') ? new Response(JSON.stringify(answer), { status: 200 }) : new Response('{}', { status: 404 })))
  })
  afterEach(() => { vi.unstubAllGlobals() })
  const card = () => screen.getByRole('button', { name: /^Details/ }).closest('section') as HTMLElement

  it('says the folder is not found, as the details say now, though the config read before says writable', async () => {
    answer = { ...details({ id: 'inner', label: 'inner', kind: 'Built from a folder on this computer', site: null, writable: false, missing: '/home/u/notes/inner' }), folder: '/home/u/notes/inner' }
    render(<StatusPanel view="library" cfg={cfg} />)
    expect(await within(card()).findByTestId('details-missing')).toHaveTextContent(SAID)
    expect(card().textContent).toContain('Built from a folder on this computer, folder not found')
    expect(card().textContent).not.toContain('read only')
    expect(card().textContent.split('/home/u/notes/inner').length - 1).toBe(1)
  })
  it('a folder there: read and write, and nothing more', async () => {
    // Another library, so the details kept of the one before are not read.
    setLibrary('papers')
    answer = details({ id: 'papers', label: 'papers', kind: 'Built from a folder on this computer', site: null, writable: true })
    render(<StatusPanel view="library" cfg={{ ...cfg, libraries: [{ ...INNER, id: 'papers', label: 'papers' }] }} />)
    await waitFor(() => expect(card().textContent).toContain('Built from a folder on this computer, read and write'))
    expect(within(card()).queryByTestId('details-missing')).toBeNull()
  })
})
