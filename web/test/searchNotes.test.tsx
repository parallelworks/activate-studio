import { readFileSync } from 'node:fs'
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PathText } from '../src/components/breakable'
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
    expect(document.querySelector('.result-path')).toHaveTextContent(/^quotes\/seal-notes\.txt$/)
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

// At 390 a result read "f04457." with "txt" on the next line.
describe('a path among the results', () => {
  it('breaks after a folder and in a name, never before its ending', () => {
    const drawn = (path: string) => { const { container } = render(<PathText path={path} />); return container.innerHTML.replace(/<span class="path-end">(.*)<\/span>/, '[$1]') }
    expect(drawn('measurements/summer/f04457.txt')).toBe('measurements/<wbr>summer/<wbr>f04[457.txt]')
    expect(drawn('runs/a-rather-long-name_v2.tar.gz')).toBe('runs/<wbr>a-<wbr>rather-<wbr>long-<wbr>name_<wbr>[v2.tar.gz]')
    expect(drawn('releases/of/version/v1.2/notes')).toBe('releases/<wbr>of/<wbr>version/<wbr>v1.2/<wbr>notes')
  })
  it('stays one piece of text where it is short, with its marks beside it or under it', () => {
    const { container } = render(<PathText path="flat/f04457.txt" />)
    expect(container.innerHTML).toBe('flat/f04457.txt')
    // Not in the space the marks leave: they go to the next line where both do not fit.
    const css = readFileSync('src/styles.css', 'utf8')
    expect(css).toMatch(/\.result-found \{[^}]*flex-wrap: wrap/)
  })
})
