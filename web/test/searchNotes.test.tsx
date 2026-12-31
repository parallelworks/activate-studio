import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SearchView } from '../src/views/SearchView'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

const meaning = 'In Lab quotes no file was found with the word searched; its files found by meaning are the nearest to it.'
const number = 'Files holding "40" were left out, as -40 leaves a word out. To search for it, write "-40" in quotes.'

describe('what a search says besides its hits', () => {
  afterEach(() => { vi.unstubAllGlobals() })

  it('shows the lines search_kb gives above the results, until the next search', async () => {
    let answer: unknown = {
      hits: [{ path: 'quotes/seal-notes.txt', name: 'seal-notes.txt', size: 1, mtime: 0, mode: 'vector', kinds: ['vector'], snippet: '', library: { id: 'labq', label: 'Lab quotes' } }],
      notes: [meaning],
    }
    vi.stubGlobal('fetch', vi.fn(async (input: string) => json(String(input).startsWith('/api/search') ? answer : { tags: [] })))
    render(<SearchView onOpen={() => {}} />)
    const search = (q: string) => act(async () => { window.dispatchEvent(new CustomEvent('ade:search', { detail: { q } })) })
    await search('lubrication')
    expect(await screen.findByText(meaning)).toHaveAttribute('role', 'status')
    expect(screen.getByText('quotes/seal-notes.txt')).toBeInTheDocument()
    answer = { hits: [], notes: [number] }
    await search('seal -40')
    expect(await screen.findByText('No matches.')).toBeInTheDocument()
    expect(screen.getByText(number)).toHaveAttribute('role', 'status')
    expect(screen.queryByText(meaning)).toBeNull()
    answer = { hits: [] }
    await search('seal')
    expect(await screen.findByText('No matches.')).toBeInTheDocument()
    expect(screen.queryByText(number)).toBeNull()
  })
})
