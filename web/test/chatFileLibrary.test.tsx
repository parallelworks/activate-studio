import { act, render, renderHook, screen, waitFor, fireEvent } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { LibraryImage, LibraryPageFrame, resolveGone, useEmbedLibrary } from '../src/components/LibraryImage'
import { resetScopesForTests, saveScope } from '../src/scope'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

/** A server whose file routes answer status for every address, and whose
 *  /api/kb/which answers where; the addresses asked are kept. */
function server(status: (url: string) => number, where: (url: string) => unknown) {
  const asked: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    asked.push(url)
    if (url.startsWith('/api/kb/which')) return json(where(url))
    const s = status(url)
    return s === 200 ? new Response('ok', { status: 200 }) : json({ error: 'x' }, s)
  }))
  return asked
}

const one = { libraries: [{ id: 'papers', label: 'Papers' }], unreachable: 0 }
const two = { libraries: [{ id: 'kb', label: 'Main' }, { id: 'papers', label: 'Papers' }], unreachable: 0 }
const none = { libraries: [], unreachable: 0 }

afterEach(() => { vi.unstubAllGlobals(); resetScopesForTests() })

describe('a picture in a reply whose address names no library', () => {
  it('is shown from the one library that has its path', async () => {
    const asked = server(u => (u.includes('library=papers') ? 200 : 404), () => one)
    render(<LibraryImage src="/api/kb/pdf-page?path=letters%2Fsurvey-03.pdf&page=1" alt="survey-03.pdf page 1" />)
    fireEvent.error(screen.getByAltText('survey-03.pdf page 1'))
    await waitFor(() => expect(screen.getByAltText('survey-03.pdf page 1').getAttribute('src')).toBe('/api/kb/pdf-page?path=letters%2Fsurvey-03.pdf&page=1&library=papers'))
    expect(screen.queryByText(/no longer in the library/)).toBeNull()
    expect(asked).toContain('/api/kb/which?path=letters%2Fsurvey-03.pdf')
  })

  it('looks only in the libraries the chat searches', async () => {
    saveScope('chat', ['papers', 'notes'])
    const asked = server(() => 404, () => one)
    render(<LibraryImage src="/api/kb/raw?path=plot.png" alt="plot.png" />)
    fireEvent.error(screen.getByAltText('plot.png'))
    await waitFor(() => expect(asked).toContain('/api/kb/which?path=plot.png&library=papers%2Cnotes'))
  })

  it('says so where two libraries have the path, and shows neither', async () => {
    server(() => 404, () => two)
    render(<LibraryImage src="/api/kb/raw?path=shared%2Freport.png" alt="report.png" />)
    fireEvent.error(screen.getByAltText('report.png'))
    expect(await screen.findByText('More than one library has a file at this path; open the one meant from its link.')).toBeTruthy()
    expect(document.querySelector('img')).toBeNull()
  })

  it('is no longer in the library only where no library has it', async () => {
    server(() => 404, () => none)
    render(<LibraryImage src="/api/kb/raw?path=gone.png" alt="gone.png" />)
    fireEvent.error(screen.getByAltText('gone.png'))
    expect(await screen.findByText('This file is no longer in the library.')).toBeTruthy()
  })

  it('says the file was not found and a library could not be asked, not that the file is in that one', async () => {
    server(() => 404, () => ({ libraries: [], unreachable: 1 }))
    render(<LibraryImage src="/api/kb/raw?path=plot.png" alt="plot.png" />)
    fireEvent.error(screen.getByAltText('plot.png'))
    expect(await screen.findByText("This file was not found, and one of this chat's libraries cannot be reached right now.")).toBeTruthy()
    expect(await resolveGone('/api/kb/raw?path=plot.png', 404)).toEqual({ note: "This file was not found, and one of this chat's libraries cannot be reached right now." })
    server(() => 404, () => ({ libraries: [], unreachable: 2 }))
    expect(await resolveGone('/api/kb/raw?path=plot.png', 404)).toEqual({ note: "This file was not found, and 2 of this chat's libraries cannot be reached right now." })
  })
})

describe('a picture whose address names its library', () => {
  it('says its library cannot be reached when the one library asked could not answer', async () => {
    server(() => 404, () => ({ libraries: [], unreachable: 1 }))
    expect(await resolveGone('/api/kb/raw?path=plot.png&library=papers', 404)).toEqual({ note: 'The library this file is in cannot be reached right now.' })
  })

  it('says its host cannot be reached when the route says so', async () => {
    server(() => 502, () => one)
    render(<LibraryImage src="/api/kb/raw?path=plot.png&library=papers" alt="plot.png" />)
    fireEvent.error(screen.getByAltText('plot.png'))
    expect(await screen.findByText('The library this file is in cannot be reached right now.')).toBeTruthy()
  })

  it('says a library the viewer cannot open is that, not that the file is gone', async () => {
    server(() => 404, () => ({ libraries: [], unreachable: 0, unknown: true }))
    render(<LibraryImage src="/api/kb/raw?path=plot.png&library=u-bobs" alt="plot.png" />)
    fireEvent.error(screen.getByAltText('plot.png'))
    expect(await screen.findByText('This file is in a library you cannot open here.')).toBeTruthy()
  })

  it('is gone when its library no longer has it', async () => {
    const asked = server(() => 404, () => none)
    render(<LibraryImage src="/api/kb/raw?path=plot.png&library=papers" alt="plot.png" />)
    fireEvent.error(screen.getByAltText('plot.png'))
    expect(await screen.findByText('This file is no longer in the library.')).toBeTruthy()
    expect(asked).toContain('/api/kb/which?path=plot.png&library=papers')
  })

  it('keeps the page note, which needs no question', async () => {
    expect(await resolveGone('/api/kb/pdf-page?path=a.pdf&page=9&library=papers', 416)).toEqual({ note: 'This page is no longer in the file.' })
  })
})

describe('an embed whose address names no library', () => {
  it('frames the HTML page from the one library that has it', async () => {
    server(u => (u.includes('library=papers') ? 200 : 404), () => one)
    render(<LibraryPageFrame src="/api/kb/html?path=viz%2Fpump.html" />)
    await waitFor(() => expect(document.querySelector('iframe')?.getAttribute('src')).toBe('/api/kb/html?path=viz%2Fpump.html&library=papers'))
  })

  it('opens a 3D model from the main library when it has it, else from the one that does', async () => {
    server(() => 200, () => one)
    const main = renderHook(() => useEmbedLibrary('parts/bracket.stl', null))
    await waitFor(() => expect(main.result.current.library).toBe('kb'))
    server(() => 404, () => one)
    const other = renderHook(() => useEmbedLibrary('parts/bracket.stl', null))
    await waitFor(() => expect(other.result.current.library).toBe('papers'))
    server(() => 404, () => none)
    const gone = renderHook(() => useEmbedLibrary('parts/bracket.stl', null))
    await waitFor(() => expect(gone.result.current.note).toBe('This file is no longer in the library.'))
    // Named: used as it is, nothing asked.
    const asked = server(() => 404, () => none)
    const named = renderHook(() => useEmbedLibrary('parts/bracket.stl', 'papers'))
    expect(named.result.current.library).toBe('papers')
    await act(async () => {})
    expect(asked).toEqual([])
  })
})
