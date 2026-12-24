import { act, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SearchView } from '../src/views/SearchView'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

describe('a search that runs after one that found nothing', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('says it is searching, not that nothing matched, until its answer comes', async () => {
    let release: (r: Response) => void = () => {}
    let searches = 0
    vi.stubGlobal('fetch', vi.fn((input: string) => {
      if (!String(input).startsWith('/api/search')) return Promise.resolve(json({ tags: [] }))
      searches++
      if (searches === 1) return Promise.resolve(json({ hits: [] }))
      return new Promise<Response>(res => { release = res })
    }))
    render(<SearchView onOpen={() => {}} />)
    await act(async () => { window.dispatchEvent(new CustomEvent('ade:search', { detail: { q: 'nothing here' } })) })
    expect(await screen.findByText('No matches.')).toBeInTheDocument()
    expect(screen.getByText('0 results')).toBeInTheDocument()
    await act(async () => { window.dispatchEvent(new CustomEvent('ade:search', { detail: { q: 'pumps' } })) })
    await waitFor(() => expect(screen.queryByText('No matches.')).toBeNull())
    expect(screen.queryByText('0 results')).toBeNull()
    expect(screen.getAllByText('Searching…').length).toBeGreaterThan(0)
    await act(async () => { release(json({ hits: [{ path: 'notes/pumps.md', name: 'pumps.md', size: 1, mtime: 0, mode: 'name', snippet: '' }] })) })
    expect(await screen.findByText('notes/pumps.md')).toBeInTheDocument()
    expect(screen.getByText('1 result')).toBeInTheDocument()
  })
})
