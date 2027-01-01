import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Viewer } from '../src/components/Viewer'
import { FOCUS_LIBRARY_KEY } from '../src/components/OmittedLine'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function serve(status: number, error: string, more: Record<string, unknown> = {}) {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url.startsWith('/api/kb/file')) return json({ error, ...more }, status)
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    return json({})
  }))
}

const MOVED = /moved, renamed, or deleted/

describe('a file that cannot be opened', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })

  it('says it may have moved when it is not there', async () => {
    serve(404, 'no such file')
    render(<Viewer path="docs/gone.md" />)
    expect(await screen.findByText(/no such file/)).toBeTruthy()
    expect(screen.getByText(MOVED)).toBeTruthy()
  })

  it('gives only the reason when the file is there but cannot be read', async () => {
    serve(409, 'Permission denied: the account the Studio runs as cannot open this.')
    render(<Viewer path="docs/closed.md" />)
    expect(await screen.findByText(/Permission denied/)).toBeTruthy()
    expect(screen.queryByText(MOVED)).toBeNull()
    expect(screen.queryByRole('button', { name: "Open the library's card" })).toBeNull()
  })

  it("links the library's card where the folder of its files is not known and the reader may name it", async () => {
    sessionStorage.removeItem(FOCUS_LIBRARY_KEY)
    location.hash = '#view=library'
    serve(409, "the library's folder on that host is not known, so its files cannot be opened here. Search still finds them, from its index. To open them, name the host that has them and the folder they are in, on the library's card in Settings, Indexing, Libraries: Originals via, Set.",
      { sourceFolder: { library: 'u-host-index', set: true } })
    render(<Viewer path="u-host-index/a/b.md" />)
    expect(await screen.findByText(/Search still finds them/)).toBeTruthy()
    expect(screen.queryByText(MOVED)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: "Open the library's card" }))
    expect(location.hash).toBe('#view=settings:libraries')
    expect(sessionStorage.getItem(FOCUS_LIBRARY_KEY)).toBe('u-host-index')
  })

  it('gives no link where the reader may not name the folder', async () => {
    serve(409, "the library's folder on that host is not known, so its files cannot be opened here. Search still finds them, from its index. To open them, ask whoever runs this Studio to name the folder.",
      { sourceFolder: { library: 'shared', set: false } })
    render(<Viewer path="shared/a/b.md" />)
    expect(await screen.findByText(/ask whoever runs this Studio/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: "Open the library's card" })).toBeNull()
  })
})
