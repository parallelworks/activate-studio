import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PagesRead } from '../src/components/PagesRead'
import { pagesSaid, pagesTime } from '../src/pagesRead'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const idle = { asked: false, reading: false, ahead: 0, secondsPerPage: 1.2 }

/** The server's answers to /api/pages/read, by method, and what was asked. */
function serve(answers: Record<string, unknown[]>) {
  const asked: { method: string; url: string; body?: string }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    if (!url.startsWith('/api/pages/read') && !url.startsWith('/api/live')) return json({})
    if (url.startsWith('/api/live')) return json({}, 404)
    asked.push({ method, url, body: init?.body as string | undefined })
    const list = answers[method] ?? []
    const a = list.length > 1 ? list.shift() : list[0]
    return a instanceof Response ? a : json(a)
  }))
  return asked
}

afterEach(() => { vi.unstubAllGlobals() })

describe('the press to read the remaining pages of a scanned document', () => {
  it('says how many pages and how long, asks for them with the failed ones, and then says how far and offers Stop', async () => {
    const asked = serve({
      GET: [{ state: idle, may: true, mayWhy: null, readable: 150 }],
      POST: [{ state: { ...idle, asked: true, reading: true, read: 8, left: 142 }, may: true, mayWhy: null, readable: 142 }],
      DELETE: [{ state: idle, may: true, mayWhy: null, readable: 142 }],
    })
    render(<PagesRead path="reports/survey.pdf" onEnded={() => {}} />)
    expect(await screen.findByText(/150 pages, about 3 minutes at this computer's pace\. They are found by their words, and by meaning only at the index depth Meaning on whole files\./)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Read the remaining pages' }))
    expect(await screen.findByText('Reading the remaining pages: 8 read, 142 left, about 3 minutes.')).toBeInTheDocument()
    const post = asked.find(a => a.method === 'POST')!
    expect(post.url).toBe('/api/pages/read?path=reports%2Fsurvey.pdf')
    expect(JSON.parse(post.body!)).toEqual({ failed: true })
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(asked.some(a => a.method === 'DELETE')).toBe(true))
    expect(await screen.findByRole('button', { name: 'Read the remaining pages' })).toBeInTheDocument()
  })

  it('says who may ask where the person may not, with no button', async () => {
    serve({ GET: [{ state: idle, may: false, mayWhy: 'Only an administrator can have this library indexed.', readable: 150 }] })
    render(<PagesRead path="reports/survey.pdf" onEnded={() => {}} />)
    expect(await screen.findByText('Only an administrator can have this library indexed.')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('says why where the pages cannot be read now, with no button', async () => {
    serve({ GET: [{ state: idle, may: true, mayWhy: null, off: 'This library does not read scanned pages. Set its index depth to Text + OCR or deeper on its card in Settings, Indexing, Libraries.', readable: 150 }] })
    render(<PagesRead path="reports/survey.pdf" onEnded={() => {}} />)
    expect(await screen.findByText(/This library does not read scanned pages\. Set its index depth to Text \+ OCR or deeper/)).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('shows nothing for a file of a library whose pages are not read here', async () => {
    serve({ GET: [json({ error: 'not here' }, 409)] })
    const { container } = render(<PagesRead path="reports/survey.pdf" onEnded={() => {}} />)
    await act(async () => { await new Promise(r => setTimeout(r, 20)) })
    expect(container.textContent).toBe('')
  })

  it('has the file read again when the reading ends', async () => {
    const onEnded = vi.fn()
    serve({ GET: [{ state: { ...idle, asked: true, reading: true, read: 8, left: 2 }, may: true, mayWhy: null, readable: 2 }] })
    render(<PagesRead path="reports/survey.pdf" onEnded={onEnded} />)
    await screen.findByText(/8 read, 2 left/)
    serve({ DELETE: [{ state: { ...idle, ended: { why: 'read to the end', at: '2027-01-02T00:00:00Z' } }, may: true, mayWhy: null, readable: 0 }] })
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(await screen.findByText('Read to the end.')).toBeInTheDocument()
    expect(onEnded).toHaveBeenCalledTimes(1)
  })
})

describe('what the reader says', () => {
  it('names its waits and the files before', () => {
    expect(pagesSaid({ ...idle, asked: true, waiting: 'battery' })).toBe('Waiting while this computer runs on battery.')
    expect(pagesSaid({ ...idle, asked: true, waiting: 'building' })).toBe('Waiting while the library builds.')
    expect(pagesSaid({ ...idle, asked: true, ahead: 2 })).toBe('Waiting for 2 files to be read first.')
  })

  it('says pages failed again only where they did', () => {
    expect(pagesSaid({ ...idle, ended: { why: 'read, but for pages that could not be read', failed: 2, at: '' } })).toBe('Read, but for pages that could not be read.')
    expect(pagesSaid({ ...idle, ended: { why: 'read, but for pages that could not be read', failed: 2, again: 2, at: '' } })).toBe('Read, but for pages that could not be read. 2 pages failed again; a new press tries them once more.')
    expect(pagesSaid({ ...idle, ended: { why: 'read, but for pages that could not be read', failed: 3, again: 1, at: '' } })).toBe('Read, but for pages that could not be read. One page failed again; a new press tries it once more.')
  })

  it('gives no time before any pace', () => {
    expect(pagesTime(150, 0)).toBe('')
    expect(pagesTime(10, 1.2)).toBe('about a minute')
    expect(pagesTime(3000, 1.2)).toBe('about 60 minutes')
    expect(pagesTime(9000, 1.2)).toBe('about 3 hours')
  })
})
