import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TransferPane, locationLines, type PaneState } from '../src/components/TransferPane'
import { ReadySummary } from '../src/components/TransfersReady'
import { CopyLibraryForm, copyLocationItems } from '../src/components/CopyLibraryForm'
import {
  NOT_ASKED, TransferError, destinationWhy, heardAt, heardOf, placesReady, sourceWhy, type TransferLocation,
} from '../src/transferApi'

// A location on another computer the list has no answer from yet (the
// server's Location.Unasked), beside one that answered.
const unasked: TransferLocation = { id: 'saved:drop', kind: 'saved', label: 'File drop', detail: 'box.example.com, /data', writable: true, indexed: false, browsable: true, available: false, unasked: true }
const refused: TransferLocation = { id: 'saved:drop', kind: 'saved', label: 'File drop', detail: 'box.example, /data', writable: true, indexed: false, browsable: true, available: false, why: 'ada@box.example: Permission denied (publickey).' }
const answered: TransferLocation = { id: 'saved:disk', kind: 'saved', label: 'Lab disk', detail: 'disk.example.com, /data', writable: true, indexed: false, browsable: true, available: true }

// The chooser opens on a PointerEvent, which jsdom lacks.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

beforeEach(() => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => { vi.unstubAllGlobals() })

/** The server's browse: entries, or what its computer was told. */
function serveBrowse(refused: boolean) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    calls.push(String(input))
    if (refused) return new Response(JSON.stringify({ error: 'ada@box.example.com: Permission denied (publickey).', away: true }), { status: 502, headers: { 'Content-Type': 'application/json' } })
    return new Response(JSON.stringify({ location: unasked.id, path: '', parent: null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false }), { headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

/** A pane over a list the page holds, which hears what a listing found. */
function Page({ onList }: { onList?: (ls: TransferLocation[]) => void }) {
  const [locs, setLocs] = useState([answered, unasked])
  return <TransferPane name="First location" locations={locs} state={{ locationId: unasked.id, path: '', selected: [] }} onChange={() => {}}
    onLoaded={() => {}} refreshKey={0} onAsked={(id, heard) => setLocs(ls => { const next = heardAt(ls, id, heard); onList?.(next); return next })} />
}

describe('a location not checked yet', () => {
  it('reads as neither reachable nor gone, and can be chosen', () => {
    expect(locationLines(unasked).description).toBe(`box.example.com, /data. ${NOT_ASKED}`)
    expect(locationLines(unasked).description).not.toMatch(/Unavailable|not reachable/)
    expect(sourceWhy('copy', unasked)).toBe('File drop is not checked yet.')
    expect(destinationWhy(unasked)).toBe('File drop is not checked yet.')
    const item = copyLocationItems([unasked]).flatMap(g => g.items).find(i => i.value === unasked.id)!
    expect(item.disabled).toBe(false)
    expect(item.description).toBe(`box.example.com, /data. ${NOT_ASKED}`)
  })

  it('is listed once chosen, and the list then has it as its computer answered', async () => {
    const calls = serveBrowse(false)
    let list: TransferLocation[] = []
    render(<Page onList={ls => { list = ls }} />)
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    await waitFor(() => expect(list.find(l => l.id === unasked.id)).toMatchObject({ available: true, unasked: false }))
    // One browse: the list taking the answer lists nothing again.
    expect(calls.filter(c => c.startsWith('/api/transfers/browse'))).toHaveLength(1)
  })

  it('says what its computer said when the listing is refused', async () => {
    serveBrowse(true)
    let list: TransferLocation[] = []
    render(<Page onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot reach File drop')).toBeInTheDocument()
    expect(screen.getByText('ada@box.example.com: Permission denied (publickey).')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(list.find(l => l.id === unasked.id)).toMatchObject({ available: false, unasked: false, why: 'ada@box.example.com: Permission denied (publickey).' })
  })

  it('is told apart in what is ready: not counted, and not among those not usable', () => {
    const ready = placesReady([answered, unasked], null)
    expect(ready.saved).toBe(1)
    expect(ready.notNow).toEqual([])
    expect(ready.unasked).toEqual(['File drop'])
    render(<ReadySummary ready={ready} />)
    expect(screen.getByText('Not checked yet: File drop.')).toBeInTheDocument()
  })

  it('takes a listing\'s answer as the server tells it: away is its computer, any other answer is the folder\'s', () => {
    expect(heardOf(new TransferError('refused', 502, true))).toEqual({ available: false, why: 'refused' })
    expect(heardOf(new TransferError('f/a.txt is not a folder', 400))).toEqual({ available: true })
    expect(heardOf(new TransferError('locked could not be read', 502))).toEqual({ available: true })
    expect(heardOf(new TransferError('no such folder', 404))).toEqual({ available: true })
    // The Studio itself did not answer, or failed: nothing heard.
    expect(heardOf(new TransferError('Studio did not answer: offline', 0))).toBeNull()
    expect(heardOf(new TransferError('internal error', 500))).toBeNull()
    // A cluster, reached otherwise, does not take it.
    const cluster: TransferLocation = { ...answered, id: 'cluster:c', kind: 'cluster' }
    expect(heardAt([cluster], cluster.id, { available: false, why: 'x' })).toEqual([cluster])
  })
})

/** The server's browse, answered in turn from answers: refused or listed.
 *  Each call is kept with whether the page made it by itself. */
function serveInTurn(answers: ('refused' | 'listed')[]) {
  const calls: { url: string; auto: boolean }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const auto = !!(init?.headers && (init.headers as Record<string, string>)['X-Studio-Auto'])
    calls.push({ url: String(input), auto })
    const next = answers.shift() ?? 'listed'
    if (next === 'refused') return new Response(JSON.stringify({ error: 'ada@box.example: Permission denied (publickey).', away: true }), { status: 502, headers: { 'Content-Type': 'application/json' } })
    return new Response(JSON.stringify({ location: refused.id, path: '', parent: null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false }), { headers: { 'Content-Type': 'application/json' } })
  }))
  return calls.filter.bind(calls, c => c.url.startsWith('/api/transfers/browse')) as () => { url: string; auto: boolean }[]
}

/** A pane over a list holding a location that refused, as the page holds
 *  them; `state` is how the pane came to it. */
function RefusedPage({ state, refreshKey = 0, onList }: { state: PaneState; refreshKey?: number; onList?: (ls: TransferLocation[]) => void }) {
  const [locs, setLocs] = useState([answered, refused])
  return <TransferPane name="First location" locations={locs} state={state} onChange={() => {}} onLoaded={() => {}} refreshKey={refreshKey}
    onAsked={(id, heard) => setLocs(ls => { const next = heardAt(ls, id, heard); onList?.(next); return next })} />
}

describe('a location on another computer that refused', () => {
  it('can be chosen, and its row still says why it is unavailable', () => {
    expect(locationLines(refused).description).toBe('box.example, /data. Unavailable: ada@box.example: Permission denied (publickey).')
    const item = copyLocationItems([refused]).flatMap(g => g.items).find(i => i.value === refused.id)!
    expect(item.disabled).toBe(false)
    expect(item.description).toBe('Unavailable: ada@box.example: Permission denied (publickey).')
    // A library keeps its rule.
    const lib: TransferLocation = { ...refused, id: 'library:far', kind: 'library' }
    expect(heardAt([lib], lib.id, { available: true })).toEqual([lib])
  })

  it('chosen, asks its computer once as a press; refused again, Try again asks once more; the answer is the list\'s', async () => {
    const browses = serveInTurn(['refused', 'listed'])
    let list: TransferLocation[] = []
    render(<RefusedPage state={{ locationId: refused.id, path: '', selected: [] }} onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot reach File drop')).toBeInTheDocument()
    expect(browses()).toEqual([{ url: '/api/transfers/browse?location=saved%3Adrop&path=', auto: false }])
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    expect(browses()).toHaveLength(2)
    expect(browses()[1].auto).toBe(false)
    await waitFor(() => expect(list.find(l => l.id === refused.id)).toMatchObject({ available: true, why: undefined }))
    // Taking the answer lists nothing again.
    await new Promise(r => setTimeout(r, 50))
    expect(browses()).toHaveLength(2)
  })

  it('restored as the page picked it, or listed again after a transfer, asks nothing by itself', async () => {
    const browses = serveInTurn([])
    const { rerender } = render(<RefusedPage state={{ locationId: refused.id, path: '', selected: [], picked: true }} />)
    expect(await screen.findByText('File drop is not reachable')).toBeInTheDocument()
    expect(screen.getByText('ada@box.example: Permission denied (publickey).')).toBeInTheDocument()
    rerender(<RefusedPage state={{ locationId: refused.id, path: '', selected: [], picked: true }} refreshKey={1} />)
    await new Promise(r => setTimeout(r, 50))
    expect(browses()).toEqual([])
    // Try again is the person's press.
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    expect(browses()).toEqual([{ url: '/api/transfers/browse?location=saved%3Adrop&path=', auto: false }])
  })
})

/** The server's browse by path: the top lists; a file is 400 and a folder
 *  the account may not read 502, both the folder's (the computer
 *  answered); a refusal is 502 with away, the computer's. */
type Answer = 'file' | 'locked' | 'refused' | 'listed'
function serveByPath(answers: Record<string, Answer>) {
  const calls: { path: string; auto: boolean }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const u = new URL(String(input), 'http://studio.test')
    const path = u.searchParams.get('path') ?? ''
    calls.push({ path, auto: !!(init?.headers && (init.headers as Record<string, string>)['X-Studio-Auto']) })
    const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    switch (answers[path] ?? 'listed') {
      case 'file': return json({ error: `${path} is not a folder` }, 400)
      case 'locked': return json({ error: `${path} could not be read` }, 502)
      case 'refused': return json({ error: 'ada@box.example: Permission denied (publickey).', away: true }, 502)
    }
    return json({ location: u.searchParams.get('location'), path, parent: path ? '' : null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false })
  }))
  return calls
}

/** A pane that goes where the person sends it, over a list the page holds. */
function FolderPage({ start, locations, onList }: { start: PaneState; locations: TransferLocation[]; onList?: (ls: TransferLocation[]) => void }) {
  const [locs, setLocs] = useState(locations)
  const [state, setState] = useState(start)
  return <TransferPane name="First location" locations={locs} state={state} onChange={setState} onLoaded={() => {}} refreshKey={0}
    onAsked={(id, heard) => setLocs(ls => { const next = heardAt(ls, id, heard); onList?.(next); return next })} />
}

describe('an answer about one folder', () => {
  it.each([
    ['a path that is a file', 'f/a.txt', 'file' as Answer, 'f/a.txt is not a folder'],
    ['a folder it may not read', 'locked', 'locked' as Answer, 'locked could not be read'],
  ])('on an available location, %s leaves it available, and Go to the top lists the top', async (_name, path, answer, said) => {
    const calls = serveByPath({ [path]: answer })
    let list: TransferLocation[] | null = null
    render(<FolderPage start={{ locationId: answered.id, path, selected: [] }} locations={[answered, refused]} onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot list this folder')).toBeInTheDocument()
    expect(screen.getByText(said)).toBeInTheDocument()
    expect(list === null || list.find(l => l.id === answered.id)?.available).toBe(true)
    expect(screen.getByRole('textbox', { name: 'First location: path' })).not.toBeDisabled()
    expect(screen.getByRole('button', { name: 'Up one folder' })).not.toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Go to the top' }))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    expect(calls).toEqual([{ path, auto: false }, { path: '', auto: false }])
  })

  it('at a location that refused, a path below the top that is not a folder makes it available, with Go to the top', async () => {
    serveByPath({ 'f/a.txt': 'file' })
    let list: TransferLocation[] = []
    render(<FolderPage start={{ locationId: refused.id, path: 'f/a.txt', selected: [] }} locations={[answered, refused]} onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot list this folder')).toBeInTheDocument()
    await waitFor(() => expect(list.find(l => l.id === refused.id)).toMatchObject({ available: true }))
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Go to the top' })).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'First location: path' })).not.toBeDisabled()
  })

  it('away at a path below the top offers Try again and Go to the top both', async () => {
    const answers: Record<string, Answer> = { runs: 'refused' }
    const calls = serveByPath(answers)
    render(<FolderPage start={{ locationId: refused.id, path: 'runs', selected: [], picked: true }} locations={[answered, refused]} />)
    // Restored: nothing asked, both offered.
    expect(await screen.findByText('File drop is not reachable')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Go to the top' })).toBeInTheDocument()
    await new Promise(r => setTimeout(r, 50))
    expect(calls).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Cannot reach File drop')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Go to the top' })).toBeInTheDocument()
    expect(calls).toEqual([{ path: 'runs', auto: false }])
    fireEvent.click(screen.getByRole('button', { name: 'Go to the top' }))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    expect(calls).toEqual([{ path: 'runs', auto: false }, { path: '', auto: false }])
  })

  it('a library host\'s home folder that refused reads as a saved location does', async () => {
    const why = 'ada@box.example: Permission denied (publickey).'
    const host: TransferLocation = { id: 'host:box', kind: 'host', label: 'box.example home', detail: 'box.example, home folder', writable: false, indexed: false, browsable: false, available: false, why }
    expect(locationLines(host).description).toBe(`box.example, home folder. Unavailable: ${why}`)
    expect(copyLocationItems([host]).flatMap(g => g.items).find(i => i.value === host.id)!.disabled).toBe(false)
    const answers: Record<string, Answer> = { '': 'refused' }
    const calls = serveByPath(answers)
    let list: TransferLocation[] = []
    render(<FolderPage start={{ locationId: host.id, path: '', selected: [] }} locations={[answered, host]} onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot reach box.example home')).toBeInTheDocument()
    expect(screen.getByText(why)).toBeInTheDocument()
    answers[''] = 'listed'
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    await waitFor(() => expect(list.find(l => l.id === host.id)).toMatchObject({ available: true, browsable: true }))
    expect(calls).toEqual([{ path: '', auto: false }, { path: '', auto: false }])
  })
})

describe('the copy library form', () => {
  // The chooser shows the rows that fit, and jsdom measures everything as
  // zero (as in pickerSearchPosix.test.tsx).
  const sizes = ['offsetHeight', 'clientHeight', 'offsetWidth', 'clientWidth'] as const
  const rect = Element.prototype.getBoundingClientRect
  beforeEach(() => {
    for (const k of sizes) Object.defineProperty(HTMLElement.prototype, k, { configurable: true, get: () => 400 })
    Element.prototype.getBoundingClientRect = () => ({ x: 0, y: 0, top: 0, left: 0, width: 400, height: 400, right: 400, bottom: 400, toJSON() {} }) as DOMRect
  })
  afterEach(() => {
    Element.prototype.getBoundingClientRect = rect
    for (const k of sizes) delete (HTMLElement.prototype as unknown as Record<string, unknown>)[k]
  })
  it('lets a location that refused be chosen, asks it once, and has Try again', async () => {
    const answers: ('refused' | 'listed')[] = ['refused', 'listed']
    const browses: boolean[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
      if (url.startsWith('/api/transfers/locations')) return json({ locations: [refused] })
      if (url.startsWith('/api/transfers/browse')) {
        browses.push(!!(init?.headers && (init.headers as Record<string, string>)['X-Studio-Auto']))
        return answers.shift() === 'refused'
          ? json({ error: 'ada@box.example: Permission denied (publickey).', away: true }, 502)
          : json({ location: refused.id, path: '', parent: null, entries: [{ name: 'runs', type: 'dir', size: 0, mtime: '2026-12-01T09:00:00Z' }], truncated: false })
      }
      return json({})
    }))
    render(<CopyLibraryForm />)
    const u = userEvent.setup()
    await u.click(await screen.findByRole('combobox', { name: 'Location' }))
    await u.click(await screen.findByRole('option', { name: /File drop/ }))
    expect(await screen.findByText('ada@box.example: Permission denied (publickey).')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('button', { name: 'runs/' })).toBeInTheDocument()
    expect(browses).toEqual([false, false])
  })

  it('does not list a location chosen before under the next one, when its answer comes in late', async () => {
    const scratch: TransferLocation = { ...answered, id: 'saved:scratch', label: 'Scratch' }
    let release: () => void = () => {}
    vi.stubGlobal('fetch', vi.fn((input: string) => {
      const url = String(input)
      const json = (b: unknown) => new Response(JSON.stringify(b), { headers: { 'Content-Type': 'application/json' } })
      if (url.startsWith('/api/transfers/locations')) return Promise.resolve(json({ locations: [answered, scratch] }))
      if (url.includes('saved%3Ascratch')) return new Promise<Response>(() => {})
      if (url.startsWith('/api/transfers/browse')) {
        return new Promise<Response>(res => { release = () => res(json({ location: answered.id, path: '', parent: null, entries: [{ name: 'runs', type: 'dir', size: 0, mtime: '2026-12-01T09:00:00Z' }], truncated: false })) })
      }
      return Promise.resolve(json({}))
    }))
    render(<CopyLibraryForm />)
    const u = userEvent.setup()
    await u.click(await screen.findByRole('combobox', { name: 'Location' }))
    await u.click(await screen.findByRole('option', { name: /Lab disk/ }))
    await u.click(screen.getByRole('combobox', { name: 'Location' }))
    await u.click(await screen.findByRole('option', { name: /Scratch/ }))
    release()
    await new Promise(r => setTimeout(r, 50))
    expect(screen.queryByRole('button', { name: 'runs/' })).toBeNull()
    expect(screen.getByText('Asking its computer…')).toBeInTheDocument()
  })
})

const KEY_TODO = 'The account there did not take a key from this computer. Add this computer\'s public key (such as ~/.ssh/id_ed25519.pub) to ~/.ssh/authorized_keys there, or name a key it takes with -i in the location\'s ssh options, and run ssh -p 22 ada@box.example in a terminal to see why. Then press Try again.'

describe('what to do about a saved location whose computer refused', () => {
  it('the pane says it, from what the server says, and ends with Try again', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: refused.why, away: true, todo: KEY_TODO }), { status: 502, headers: { 'Content-Type': 'application/json' } })))
    let list: TransferLocation[] = []
    render(<RefusedPage state={{ locationId: refused.id, path: '', selected: [] }} onList={ls => { list = ls }} />)
    expect(await screen.findByText('Cannot reach File drop')).toBeInTheDocument()
    expect(screen.getByText(refused.why!)).toBeInTheDocument()
    expect(screen.getByText(KEY_TODO)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
    await waitFor(() => expect(list.find(l => l.id === refused.id)?.todo).toBe(KEY_TODO))
  })

  it('a pane restored on it says it too, from the list, and asks nothing', async () => {
    const browses = serveInTurn([])
    const withTodo = { ...refused, todo: KEY_TODO }
    render(<TransferPane name="First location" locations={[answered, withTodo]} state={{ locationId: refused.id, path: '', selected: [], picked: true }}
      onChange={() => {}} onLoaded={() => {}} refreshKey={0} />)
    expect(await screen.findByText('File drop is not reachable')).toBeInTheDocument()
    expect(screen.getByText(KEY_TODO)).toBeInTheDocument()
    await new Promise(r => setTimeout(r, 50))
    expect(browses()).toEqual([])
  })
})

describe('the listing of the location chosen before', () => {
  const scratch: TransferLocation = { ...answered, id: 'saved:scratch', label: 'Scratch' }
  /** Lab disk lists notes.txt; Scratch's computer hangs. */
  function serveDiskThenHang() {
    vi.stubGlobal('fetch', vi.fn((input: string) => {
      if (String(input).includes('saved%3Ascratch')) return new Promise<Response>(() => {})
      return Promise.resolve(new Response(JSON.stringify({ location: answered.id, path: '', parent: null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false }), { headers: { 'Content-Type': 'application/json' } }))
    }))
  }

  it('is not shown under the next location\'s name while its computer is asked', async () => {
    serveDiskThenHang()
    const loaded: { location: string | undefined; entries: number }[] = []
    const pane = (locationId: string) => (
      <TransferPane name="First location" locations={[answered, scratch]} state={{ locationId, path: '', selected: [] }} onChange={() => {}}
        onLoaded={x => loaded.push({ location: x.location?.id, entries: x.entries.length })} refreshKey={0} />
    )
    const { rerender } = render(pane(answered.id))
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    rerender(pane(scratch.id))
    expect(await screen.findByText('Asking its computer…')).toBeInTheDocument()
    expect(screen.queryByText('notes.txt')).toBeNull()
    expect(screen.queryByRole('checkbox')).toBeNull()
    // The page holds no files of Lab disk for Scratch.
    expect(loaded.at(-1)).toEqual({ location: scratch.id, entries: 0 })
  })

  it('is dropped when a location that cannot be listed is chosen before it comes', async () => {
    let answer: (r: Response) => void = () => {}
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(r => { answer = r })))
    const gone: TransferLocation = { id: 'conduit:mover', kind: 'conduit', label: 'Mover', detail: 'paths typed by hand', writable: true, indexed: false, browsable: false, available: false, why: 'the service is off' }
    const loaded: { location: string | undefined; entries: number }[] = []
    const pane = (locationId: string) => (
      <TransferPane name="First location" locations={[answered, gone]} state={{ locationId, path: '', selected: [] }} onChange={() => {}}
        onLoaded={x => loaded.push({ location: x.location?.id, entries: x.entries.length })} refreshKey={0} />
    )
    const { rerender } = render(pane(answered.id))
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1))
    rerender(pane(gone.id))
    // Lab disk's answer comes late: nothing of it reaches the page or the pane.
    await act(async () => {
      answer(new Response(JSON.stringify({ location: answered.id, path: '', parent: null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false }), { headers: { 'Content-Type': 'application/json' } }))
      await new Promise(r => setTimeout(r, 20))
    })
    expect(loaded.at(-1)).toEqual({ location: gone.id, entries: 0 })
    expect(screen.queryByText('notes.txt')).toBeNull()
    expect(screen.queryByText(/Asking its computer|Listing/)).toBeNull()
  })
})
