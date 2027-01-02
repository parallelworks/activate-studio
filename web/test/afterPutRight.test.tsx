import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Explorer } from '../src/components/Explorer'
import { MentionPalette } from '../src/components/MentionPalette'
import { useLibrariesGone } from '../src/cloudHome'
import { readNow, resetLiveForTests } from '../src/live'
import { forgetAppConfigForTests } from '../src/config'
import { tellAnswered, tellLastSearch } from '../src/lastSearch'

// What the page says once a computer that refused the sign-in answers
// again, and what it says while it does not: the Library tree lists again
// what it could not list, with no collapse and open, and the @ list says
// what it left out. Neither tries the computer by itself.

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const REFUSED = 'box refused the sign-in over ssh: press Check on its card in Settings, Indexing, Libraries'

let calls: { url: string; auto: boolean }[] = []
let refusing = true
let thereWell = false
let libraries: object[] = []
beforeEach(() => {
  calls = []
  refusing = true
  thereWell = false
  libraries = []
  Element.prototype.scrollIntoView = () => {}
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    calls.push({ url, auto: new Headers(init?.headers).get('X-Studio-Auto') === '1' })
    const p = new URL(url, 'http://x').searchParams.get('path') ?? ''
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries })
    if (url.startsWith('/api/kb/tree')) {
      if (p === 'far' && refusing) return json({ error: REFUSED }, 502)
      return json({ path: p, entries: p ? [{ type: 'file', name: 'letters.md', path: `${p}/letters.md` }] : [{ type: 'dir', name: 'far', path: 'far' }] })
    }
    if (url.startsWith('/api/user-libraries/there')) return json({ gone: (thereWell ? [] : ['a', 'b']).map(id => ({ id, folderGone: false, indexGone: false, unreached: 'sign-in', line: REFUSED })) })
    if (url === '/api/user-libraries/known') return json(refusing ? { gone: ['a', 'b'].map(id => ({ id, folderGone: false, indexGone: false, unreached: 'sign-in', line: REFUSED })), unasked: [] } : { gone: [], unasked: [], lastSearch: { a: null, b: null } })
    if (url.startsWith('/api/search')) {
      return json({ hits: [{ path: 'minutes.md', name: 'minutes.md', library: { id: 'kb', label: 'Projects' } }], omitted: [
        { id: 'letters', label: 'Letters', reason: REFUSED, partial: false },
        { id: 'flat', label: 'Flat', reason: 'searched by name only', partial: true },
      ] })
    }
    return json({})
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const treeReads = (path: string) => calls.filter(c => c.url.startsWith(`/api/kb/tree?path=${path}&`) || c.url === `/api/kb/tree?path=${path}`)
const tree = () => (
  <Explorer onOpen={() => {}} onDirFocus={() => {}} selected={null} rootLabel="Library" multiSelected={new Set()} onToggleMulti={() => {}}
    onSelectRange={() => {}} onMoveInto={() => {}} onCopyInto={() => {}} onDropInto={() => {}} onLabel={() => {}} onContext={() => {}}
    selectMode={false} showLabels={false} showHidden={false} tagsTick={0} refreshTick={0} dragKind={() => null} dropKind={() => 'none'} />
)

describe('the Library tree, once the library answers again', () => {
  it('lists again, by itself, a folder it could not list, once a Check turns the card Ready', async () => {
    render(tree())
    fireEvent.click(await screen.findByText('far'))
    expect(await screen.findByText(/Not listed: box refused the sign-in/)).toBeInTheDocument()
    const before = treeReads('far').length
    refusing = false
    act(() => { tellAnswered(['kb']) })
    expect(await screen.findByText('letters.md')).toBeInTheDocument()
    expect(screen.queryByText(/Not listed/)).toBeNull()
    const again = treeReads('far').slice(before)
    expect(again.length).toBeGreaterThanOrEqual(1)
    expect(again.every(c => c.auto)).toBe(true)
  })

  it('lists it again once a search went through there', async () => {
    render(tree())
    fireEvent.click(await screen.findByText('far'))
    await screen.findByText(/Not listed/)
    refusing = false
    act(() => { tellLastSearch({ kb: null }) })
    expect(await screen.findByText('letters.md')).toBeInTheDocument()
  })

  // React runs an effect a little after it draws, later still on a busy
  // computer: what answers in between counts too.
  it('lists it again for an answer that comes the moment the line is drawn', async () => {
    render(tree())
    let told = false
    const mo = new MutationObserver(() => {
      if (told || !/Not listed/.test(document.body.textContent ?? '')) return
      told = true
      refusing = false
      tellAnswered(['kb'])
    })
    mo.observe(document.body, { childList: true, subtree: true })
    try {
      fireEvent.click(await screen.findByText('far'))
      await waitFor(() => expect(told).toBe(true))
    } finally { mo.disconnect() }
    expect(await screen.findByText('letters.md')).toBeInTheDocument()
    expect(screen.queryByText(/Not listed/)).toBeNull()
  })

  it('leaves it as it is for an answer from another library, and asks nothing', async () => {
    render(tree())
    fireEvent.click(await screen.findByText('far'))
    await screen.findByText(/Not listed/)
    const before = treeReads('far').length
    act(() => { tellAnswered(['elsewhere']) })
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(treeReads('far').length).toBe(before)
    expect(screen.getByText(/Not listed/)).toBeInTheDocument()
  })
})

describe('the @ list while a library is left out', () => {
  it('says under the list which libraries it did not look in, and tries none', async () => {
    const canvas = { current: null as HTMLDivElement | null }
    render(<><div ref={el => { canvas.current = el }}><textarea /></div><MentionPalette canvas={canvas} /></>)
    const ta = document.querySelector('textarea')!
    ta.focus()
    await userEvent.type(ta, '@minutes')
    const line = await screen.findByText(/^Left out: Letters\./)
    expect(line).toHaveTextContent(/^Left out: Letters\.$/)
    expect(line.getAttribute('title')).toContain('Letters: box refused the sign-in')
    // Under the part that scrolls, so it is in view however long the list.
    const list = screen.getByRole('listbox', { name: 'Library files' }).querySelector('.mention-list')!
    expect(list).toContainElement(screen.getAllByRole('option')[0])
    expect(list).not.toContainElement(line)
    // Searched by name only is no omission for a name.
    expect(line.textContent).not.toContain('Flat')
    expect(calls.filter(c => c.url.startsWith('/api/search')).every(c => c.auto)).toBe(true)
  })
})

describe('the @ list where two libraries have one name', () => {
  it('says which of them it left out', async () => {
    const lib = (id: string, label: string, over: object = {}) => ({ id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, ...over })
    libraries = [lib('kb', 'Projects'), lib('letters', 'Letters', { site: 'ada@storage-lab1' }), lib('copy', 'letters')]
    forgetAppConfigForTests()
    const canvas = { current: null as HTMLDivElement | null }
    render(<><div ref={el => { canvas.current = el }}><textarea /></div><MentionPalette canvas={canvas} /></>)
    await userEvent.type(document.querySelector('textarea')!, '@minutes')
    expect(await screen.findByText(/^Left out: /)).toHaveTextContent(/^Left out: Letters \(on ada@storage-lab1\)\.$/)
    forgetAppConfigForTests()
  })
})

describe('the cards in Settings, once their computer is reached by something else', () => {
  it('no longer say it refused the sign-in, and ask it nothing', async () => {
    resetLiveForTests()
    let last: unknown
    const Cards = () => {
      const { gone } = useLibrariesGone([{ id: 'a' }, { id: 'b' }], true, k => { last = k.lastSearch })
      return <p>gone: {Object.keys(gone).join(' ')}.</p>
    }
    render(<Cards />)
    await screen.findByText('gone: a b.')
    const asks = calls.filter(c => c.url.includes('/there')).length
    refusing = false
    await act(async () => { await readNow('/api/user-libraries/known') })
    expect(await screen.findByText('gone: .')).toBeInTheDocument()
    expect(last).toEqual({ a: null, b: null })
    expect(calls.filter(c => c.url.includes('/there')).length).toBe(asks)
  })

  // Status said it at once, and the card stayed Ready until something asked.
  it('say so once something else found it refused, with no ask of their own', async () => {
    resetLiveForTests()
    refusing = false
    thereWell = true
    const Cards = () => {
      const { gone } = useLibrariesGone([{ id: 'a' }], true)
      return <p>gone: {Object.keys(gone).join(' ')}.</p>
    }
    render(<Cards />)
    await waitFor(() => expect(calls.filter(c => c.url.includes('/there')).length).toBe(1))
    await screen.findByText('gone: .')
    refusing = true
    await act(async () => { await readNow('/api/user-libraries/known') })
    expect(await screen.findByText('gone: a.')).toBeInTheDocument()
    refusing = false
    await act(async () => { await readNow('/api/user-libraries/known') })
    expect(await screen.findByText('gone: .')).toBeInTheDocument()
    expect(calls.filter(c => c.url.includes('/there')).length).toBe(1)
  })
})
