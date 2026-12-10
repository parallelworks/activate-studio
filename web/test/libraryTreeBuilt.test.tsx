import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LibraryView } from '../src/views/LibraryView'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { LIBRARIES_CHANGED_EVENT } from '../src/libraryWatch'
import { resetTransfersProbe } from '../src/transferApi'

// All libraries has a folder per library whose index is built: one still on
// its first build is left out, though the app config already lists it. The
// set of libraries is the same once it is built, so the tree is read again
// when a library is added or finishes building (libraryWatch), wherever it
// was added from. On a network share the first build takes a while, and
// the library stayed out of the tree until the app restarted.
const lib = (id: string, label: string) => ({
  id, label, primary: id === 'kb', writable: id === 'kb', pinned: false, source: true, caps: { index: true, fullText: true, vectors: false },
})
const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
const dir = (name: string, path: string) => ({ name, path, type: 'dir', size: 0, mtime: 0, kind: 'dir' })

let built = false
let treeReads = 0
beforeEach(() => {
  built = false
  treeReads = 0
  resetTransfersProbe()
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'My library', libraries: [lib('kb', 'My library'), lib('survey', 'Survey')] })
    if (url.startsWith('/api/kb/tree')) {
      treeReads++
      return json({ path: '', entries: [dir('My library', 'kb'), ...(built ? [dir('Survey', 'survey')] : [])] })
    }
    if (url.startsWith('/api/transfers')) return json({ locations: [] })
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb') })

describe('a library that finishes its first build', () => {
  it('joins the All libraries tree without a reload', async () => {
    setLibrary('all')
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) })
    expect(await screen.findByText('My library')).toBeInTheDocument()
    expect(screen.queryByText('Survey')).toBeNull()
    const before = treeReads
    built = true
    await act(async () => { window.dispatchEvent(new Event(LIBRARIES_CHANGED_EVENT)); await new Promise(r => setTimeout(r, 20)) })
    expect(await screen.findByText('Survey')).toBeInTheDocument()
    expect(treeReads).toBeGreaterThan(before)
  })
})
