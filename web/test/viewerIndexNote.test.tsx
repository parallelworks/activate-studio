import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { setLibrary } from '../src/api'
import { Viewer } from '../src/components/Viewer'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

/** A workbook in a library on another system whose index holds no text
 *  for it, with what the server says about the index. */
function serve(index?: unknown, content: string | null = null, extra: Record<string, unknown> = {}) {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
    if (url.startsWith('/api/kb/file')) return json({ path: p, kind: 'other', size: 10, mtime: 1_795_429_000, truncated: false, content, source: content == null ? 'none' : 'extracted', format: 'text', ...(index ? { index } : {}), ...extra })
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/kb/sheet')) return json({ sheets: [{ name: 'Summary' }], index: 0, name: 'Summary', rows: 1, cols: 1, totalRows: 1, totalCols: 1, colWidths: [80], cells: [{ r: 0, c: [[0, 'from the grid']] }] })
    return json({})
  }))
}

async function indexedTab() {
  render(<Viewer path="orders/response.xlsx" onDeleted={() => {}} />)
  fireEvent.click(await screen.findByRole('tab', { name: 'Indexed text' }))
}

afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

describe('the Indexed text tab of a file with no text in the index', () => {
  it('says the library is indexing when it is', async () => {
    serve({ state: 'indexing' })
    await indexedTab()
    expect(await screen.findByText(/Not indexed yet\. The library is indexing now/)).toBeInTheDocument()
    expect(screen.queryByText(/No text is stored/)).toBeNull()
  })

  it('says the file changed after the last index pass, and when that was', async () => {
    serve({ state: 'newer', indexedAt: '2026-11-23T10:00:00Z' })
    await indexedTab()
    const note = await screen.findByText(/Added or changed after the library's last index pass on .*2026.*Rebuild the library to add its text\./)
    expect(note).toBeInTheDocument()
  })

  it('says no text is stored for a file that was indexed and has none', async () => {
    serve()
    await indexedTab()
    expect(await screen.findByText('No text is stored in the index for this file.')).toBeInTheDocument()
  })
})

describe('the Indexed text tab of a file in a library on this computer', () => {
  it('says the background sync adds a new file, and how to add it at once', async () => {
    serve({ state: 'newer', syncEvery: 300, catchUp: 'sync' })
    await indexedTab()
    expect(await screen.findByText("Added or changed since the library's last index pass. The background sync, every 5 minutes, adds its text; Sync now at the bottom of the navigation adds it at once.")).toBeInTheDocument()
    expect(screen.queryByText(/No text is stored/)).toBeNull()
  })

  it('names Rebuild for a library built of a folder here', async () => {
    serve({ state: 'newer', syncEvery: 60, catchUp: 'rebuild' })
    await indexedTab()
    expect(await screen.findByText(/The background sync, every minute, adds its text; Rebuild in Settings, Indexing, Libraries adds it at once\./)).toBeInTheDocument()
  })

  it('says the sync is paused when it is', async () => {
    serve({ state: 'newer', syncEvery: 0, catchUp: 'sync' })
    await indexedTab()
    expect(await screen.findByText(/The background sync is paused, so Sync now at the bottom of the navigation adds its text\./)).toBeInTheDocument()
  })
})

it('says a library on this computer with no index yet has none, and how to build it', async () => {
  serve({ state: 'unindexed', catchUp: 'sync' })
  await indexedTab()
  expect(await screen.findByText('This library has no index yet. Build index in Settings, Indexing, Building adds its text.')).toBeInTheDocument()
})

describe('indexed text older than the file', () => {
  it('says so above the text in a library on this computer', async () => {
    serve({ state: 'newer', syncEvery: 300, catchUp: 'sync' }, 'old rows')
    await indexedTab()
    expect(await screen.findByText('old rows')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent(/^This text is from before the file changed on .*2026.*\. It updates at the next background sync \(every 5 minutes\), or at once with Sync now at the bottom of the navigation\.$/)
  })

  it('names Rebuild for a library built of a folder here, and the pause', async () => {
    serve({ state: 'newer', syncEvery: 0, catchUp: 'rebuild' }, 'old rows')
    await indexedTab()
    expect(await screen.findByText(/The background sync is paused, so Rebuild in Settings, Indexing, Libraries updates it\./)).toBeInTheDocument()
  })

  it('gives the last pass in a library on another system', async () => {
    serve({ state: 'newer', indexedAt: '2026-11-23T10:00:00Z' }, 'old rows')
    await indexedTab()
    expect(await screen.findByText(/This text is from before the file changed on .*The library's last index pass was on .*2026.*; rebuild the library to update it\./)).toBeInTheDocument()
  })

  it('says the library is indexing when it is', async () => {
    serve({ state: 'indexing' }, 'old rows')
    await indexedTab()
    expect(await screen.findByText(/The library is indexing now; the new text appears here when that ends\./)).toBeInTheDocument()
  })

  it('adds nothing to text that is the file\'s', async () => {
    serve(undefined, 'current rows')
    await indexedTab()
    expect(await screen.findByText('current rows')).toBeInTheDocument()
    expect(screen.queryByText(/from before the file changed/)).toBeNull()
  })
})

describe('the note above indexed text says where the text is from', () => {
  it('the text read from the file, which the index may not hold', async () => {
    serve(undefined, 'staffing plan for the zebrafinch project', { textFrom: 'read' })
    await indexedTab()
    expect(await screen.findByText('This is the text read from the file to index it, not the original file. If search does not find it, the index log says why.')).toBeInTheDocument()
    expect(screen.queryByText(/stored in the search index/)).toBeNull()
  })

  it('the text the index holds', async () => {
    serve(undefined, 'staffing plan for the zebrafinch project', { textFrom: 'index' })
    await indexedTab()
    expect(await screen.findByText('This is the text representation stored in the search index, not the original file.')).toBeInTheDocument()
  })
})

describe('a scanned document read in part', () => {
  it('says above its text which pages were not read', async () => {
    serve(undefined, 'scanned words', { textFrom: 'read', pagesNotRead: { pages: 180, unread: 150, said: 'Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library.' } })
    await indexedTab()
    expect(await screen.findByText('Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library.')).toBeInTheDocument()
  })

  it('says nothing of pages for a document read whole', async () => {
    serve(undefined, 'all the words', { textFrom: 'read' })
    await indexedTab()
    expect(await screen.findByText('all the words')).toBeInTheDocument()
    expect(screen.queryByText(/were not read/)).toBeNull()
  })
})
