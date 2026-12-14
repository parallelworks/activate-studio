import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LibraryView } from '../src/views/LibraryView'
import { setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { resetTransfersProbe } from '../src/transferApi'
import { failure, NO_ANSWER, NoAnswer } from '../src/requestErrors'
import { createTransfersMock, MOCK_LOCATIONS } from './transfersMock'

// A delete answers once the file is gone, its index catching up in a row
// below the tree. A proxy in front of the Studio that gives up waiting
// answers a 502, 503 or 504 of its own, with no word of the Studio's: the
// dialog says the change may have been made and the folder is read again,
// and a second Delete of the file it took is done.
const lib = (id: string, label: string, extra: Record<string, unknown> = {}) => ({
  id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, ...extra,
})
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const file = (path: string) => ({ name: path.split('/').pop(), path, type: 'file', size: 10, mtime: 0 })

let deletes: Response[] = []
let trees = 0
let jobs: unknown[] = []

function serve() {
  const mock = createTransfersMock({ locations: MOCK_LOCATIONS })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith('/api/transfers')) {
      const r = mock.handle(init?.method ?? 'GET', url, init?.body ? JSON.parse(String(init.body)) : undefined)
      return json(r.body, r.status)
    }
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', signIn: true, user: { id: 'e1', username: 'eve' }, libraries: [lib('kb', 'Projects')] })
    if (url.startsWith('/api/kb/tree')) { trees++; return json({ path: '', entries: [file('a.zip'), file('notes.md')] }) }
    if (url.startsWith('/api/kb/file') && init?.method === 'DELETE') return deletes.shift() ?? json({ error: 'not found' }, 404)
    if (url.startsWith('/api/jobs/')) return json(jobs.shift() ?? { id: 9, state: 'done', phase: 'done', done: 1, total: 1, current: '', result: { deleted: 'a.zip', indexMs: 1200 } })
    return json({})
  }))
}

beforeEach(() => {
  resetTransfersProbe()
  deletes = []; trees = 0; jobs = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb') })

const configLoaded = async () => { await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) }) }
const askDelete = async () => {
  fireEvent.contextMenu(await screen.findByText('a.zip'))
  fireEvent.click(await screen.findByRole('menuitem', { name: /^Delete/ }))
  await screen.findByText('Delete this file?')
}
const confirm = () => fireEvent.click(screen.getByRole('button', { name: 'Delete' }))

describe('a request a proxy answered for', () => {
  it('is NoAnswer for a 502, 503 or 504 with no word of the Studio', () => {
    for (const s of [502, 503, 504]) expect(failure(s, {}, 'delete')).toBeInstanceOf(NoAnswer)
    expect(failure(503, { error: 'Index rebuild in progress' }, 'delete').message).toBe('Index rebuild in progress')
    expect(failure(500, {}, 'delete').message).toBe('delete: 500')
    expect(NO_ANSWER).toBe('The Studio did not answer in time. The change may have been made.')
  })
})

describe('Delete in the Library', () => {
  it('closes once the file is gone, and its index catches up in a row below the tree', async () => {
    deletes = [json({ deleted: 'a.zip', indexMs: 0, reindexing: true, job: { id: 9, kind: 'delete', phase: 'indexing', state: 'running', done: 1, total: 1, current: '' } })]
    jobs = [{ id: 9, state: 'running', phase: 'indexing', done: 1, total: 1, current: '' }]
    serve()
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    await askDelete()
    confirm()
    await waitFor(() => expect(screen.queryByText('Delete this file?')).toBeNull())
    expect(await screen.findByText('Updating the index…', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(await screen.findByText(/1 of 1 deleted, indexed in 1\.2s/, {}, { timeout: 3000 })).toBeInTheDocument()
  })

  it('says a proxy gave up, reads the folder again, and takes a second Delete of what went as done', async () => {
    deletes = [new Response('<html>Service Unavailable</html>', { status: 503 })]
    serve()
    render(<LibraryView display={null} onDisplay={() => {}} />)
    await configLoaded()
    await askDelete()
    const before = trees
    confirm()
    expect(await screen.findByText(NO_ANSWER)).toBeInTheDocument()
    expect(screen.queryByText(/delete: 503/)).toBeNull()
    await waitFor(() => expect(trees).toBeGreaterThan(before))
    // The file went: the second Delete finds it gone, and that is done.
    confirm()
    await waitFor(() => expect(screen.queryByText('Delete this file?')).toBeNull())
    expect(screen.queryByText(/not found/)).toBeNull()
  })
})
