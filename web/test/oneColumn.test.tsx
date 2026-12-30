import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { UIProvider } from '@parallelworks/ui'
import App from '../src/App'
import { reloadOneColumn, setOneColumn, shareChats } from '../src/oneColumn'
import { PageHeadActions } from '../src/pageHead'
import { SectionStrip } from '../src/components/SectionStrip'
import { resetTransfersProbe } from '../src/transferApi'
import { reloadAppConfig } from '../src/config'

if (!('PointerEvent' in window)) Object.assign(window, { PointerEvent: class extends MouseEvent {} })

// The column is under test, not the pages; each page is a stand-in.
const { page, chat } = vi.hoisted(() => ({ page: (name: string) => ({ [name]: () => `${name} page` }), chat: { newChats: 0, mounts: 0, panels: 0 } }))
vi.mock('../src/views/ChatView', async () => {
  const { useEffect } = await import('react')
  const { chatsSlot, NEW_CHAT_EVENT, useOneColumn } = await import('../src/oneColumn')
  return {
    ChatView: ({ onShow }: { onShow: () => void }) => {
      const on = useOneColumn()
      useEffect(() => {
        chat.mounts++
        const start = () => { chat.newChats++; onShow() }
        window.addEventListener(NEW_CHAT_EVENT, start)
        return () => window.removeEventListener(NEW_CHAT_EVENT, start)
      })
      return <>ChatView page<textarea aria-label="Message" />{on && <chatsSlot.Fill><a href="#c">Wing chat</a></chatsSlot.Fill>}</>
    },
  }
})
vi.mock('../src/views/LibraryView', () => page('LibraryView'))
vi.mock('../src/views/SearchView', () => page('SearchView'))
vi.mock('../src/views/QueryView', () => page('QueryView'))
vi.mock('../src/views/OverviewView', () => page('OverviewView'))
vi.mock('../src/views/HistoryView', () => page('HistoryView'))
vi.mock('../src/views/AgentsView', () => page('AgentsView'))
vi.mock('../src/views/WorkflowsView', () => page('WorkflowsView'))
vi.mock('../src/views/TransfersView', () => ({ TransfersView: () => <PageHeadActions><button>New transfer</button></PageHeadActions> }))
vi.mock('../src/views/SettingsView', () => ({
  SettingsView: ({ active }: { active: boolean }) => <SectionStrip shown={active} label="Settings"><button aria-expanded="true">Studio</button><button>General</button></SectionStrip>,
}))
vi.mock('../src/views/HelpView', () => ({ HelpView: ({ shown }: { shown: boolean }) => <SectionStrip shown={shown} label="User guide"><button>Overview</button></SectionStrip> }))
vi.mock('../src/terminal/TerminalPanel', async () => {
  const { useEffect } = await import('react')
  return { TerminalPanel: ({ page: asPage, lead, tail }: { page?: boolean; lead?: ReactNode; tail?: ReactNode }) => { useEffect(() => { chat.panels++ }, []); return <section aria-label="Terminal panel" data-page={String(!!asPage)}>{asPage && lead}{asPage && tail}</section> } }
})
vi.mock('../src/components/RunPane', () => ({ ...page('RunPane'), ...page('FullViewHost') }))
vi.mock('../src/components/GettingStarted', () => page('GettingStarted'))

let config: Record<string, unknown>
let who: Record<string, unknown>
let narrow: boolean
let synced: string | null
let asked: string[]
const later: ((e: { matches: boolean }) => void)[] = []
const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('ade-one-column', '1')
  reloadOneColumn()
  resetTransfersProbe()
  Object.assign(chat, { newChats: 0, mounts: 0, panels: 0 })
  synced = '2026-01-01T00:00:00Z'
  narrow = false; asked = []; later.length = 0
  config = { appName: 'Wing Studio', aiEnabled: true, platform: false }
  who = { authEnabled: true, verified: true, user: { id: 'u', username: 'arivera', name: 'Alex Rivera' } }
  vi.stubGlobal('matchMedia', (q: string) => ({
    get matches() { return narrow && q.includes('899px') }, media: q,
    addEventListener(_: string, f: (e: { matches: boolean }) => void) { if (q.includes('899px')) later.push(f) }, removeEventListener() {},
  }))
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    asked.push(url)
    if (url === '/api/transfers/locations') return json({ locations: [] })
    if (url === '/api/transfers/summary') return json({ active: 2, awaitingApproval: 0, failedLast24h: 0 })
    if (url === '/api/config') return json(config)
    if (url === '/api/whoami') return json(who)
    if (url === '/api/ai/health') return json({ ok: true, status: 'ok', models: 1, gatewayHost: 'x', message: null, lastCallFailure: null, checkedAt: '2026-01-01T00:00:00Z' })
    if (url === '/api/index/status') return json({ indexed: true, running: false, lastChanges: [], lastSweepAt: synced, sweepIntervalSec: 300 })
    if (url.startsWith('/api/search?name=')) return json({ hits: [{ path: 'reports/lift.csv', name: 'lift.csv', library: { id: 'kb' } }] })
    return json({})
  }))
})
afterEach(() => { cleanup(); shareChats(null); setOneColumn(false); vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

const column = () => screen.getByRole('navigation', { name: 'Studio' })
const rows = () => [...column().querySelectorAll('.column-pages .column-label')].map(e => e.textContent)
async function show(hash = '') {
  history.replaceState(null, '', location.pathname + hash)
  const r = render(<UIProvider><App /></UIProvider>)
  await act(() => reloadAppConfig())
  await waitFor(() => expect(column().querySelector('.column-name')?.textContent).toBe('Wing Studio'))
  return r
}
const menu = async () => { fireEvent.click(screen.getByTestId('column-person')); return screen.findByRole('dialog', { name: 'Studio menu' }) }

describe('the one-column layout', () => {
  it('has the menu, More and the chats on every page, and opens More in place', async () => {
    const { container } = await show('#view=query')
    expect(container.querySelector('.sidenav')).toBeNull()
    expect(within(column()).getByText('Wing chat')).toBeInTheDocument()
    expect(rows().slice(0, 4)).toEqual(['New chat', 'Search', 'Library', 'Terminal'])
    const more = within(column()).getByRole('button', { name: /^More/ })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    // The page open is under More, which says so, and has its pages' marks.
    expect(more.className).toContain('active')
    await waitFor(() => expect(more.textContent).toContain('Transfers: 2'))
    fireEvent.click(more)
    await waitFor(() => expect(rows()).toEqual(expect.arrayContaining(['Transfers', 'Agents', 'Query', 'Stats', 'History'])))
    const inside = rows().slice(rows().indexOf('More') + 1)
    expect(inside).toEqual(['Transfers', 'Agents', 'Query', 'Stats', 'History'])
    expect(within(column()).queryByTestId('column-more-marks')).toBeNull()
    expect(localStorage.getItem('ade-column-more')).toBe('1')
    expect(within(column()).getByRole('button', { name: 'Query' })).toHaveAttribute('aria-current', 'page')
  })

  it('keeps a page in the sidebar, for this browser', async () => {
    localStorage.setItem('ade-column-more', '1'); reloadOneColumn()
    await show()
    fireEvent.click(within(column()).getByRole('button', { name: 'Options for Stats' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Keep in the sidebar' }))
    expect(rows().indexOf('Stats')).toBe(rows().indexOf('More') - 1)
    expect(JSON.parse(localStorage.getItem('ade-column-kept')!)).toEqual(['overview'])
    fireEvent.contextMenu(within(column()).getByRole('button', { name: 'Stats' }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Move back under More' }))
    expect(rows().indexOf('Stats')).toBeGreaterThan(rows().indexOf('More'))
  })

  it('brings the chat page forward for a new chat, with the page before it a step back', async () => {
    await show('#view=query')
    fireEvent.click(within(column()).getByRole('button', { name: 'New chat' }))
    expect(chat.newChats).toBe(1)
    await waitFor(() => expect(document.querySelector('.view-chat')?.className).not.toContain('hidden'))
  })

  it('goes on and off at once, with what was typed still there', async () => {
    setOneColumn(false)
    const { container } = render(<UIProvider><App /></UIProvider>)
    const box = await screen.findByLabelText('Message')
    fireEvent.change(box, { target: { value: 'a draft' } })
    expect(container.querySelector('.sidenav')).not.toBeNull()
    act(() => setOneColumn(true))
    expect(container.querySelector('.sidenav')).toBeNull()
    expect(screen.getByLabelText('Message')).toBe(box)
    act(() => setOneColumn(false))
    expect(container.querySelector('nav.column')).toBeNull()
    expect((screen.getByLabelText('Message') as HTMLTextAreaElement).value).toBe('a draft')
    expect(screen.getByLabelText('Message')).toBe(box)
  })

  it('puts the person and the state at the foot, over Settings, Notices, Help, the theme and the rows', async () => {
    await show()
    await waitFor(() => expect(screen.getByTestId('column-line').textContent).toBe('Up to date'))
    expect(screen.getByTestId('column-person').textContent).toContain('Alex Rivera')
    const m = await menu()
    expect([...m.querySelectorAll('.column-item')].map(e => e.textContent)).toEqual(['Settings', 'Notices', 'Help', expect.stringMatching(/^(Dark|Light) mode$/)])
    expect(m.textContent).toContain('1 model ready')
    expect(m.textContent).toContain('Sync now')
  })

  // Every start of the server has some minutes before its first sync.
  it('does not say all is up to date at the foot while the menu says a sync is pending', async () => {
    synced = null
    await show()
    await waitFor(() => expect(screen.getByTestId('column-line').textContent).toBe('Sync pending'))
    expect((await menu()).textContent).toContain('Sync pending')
  })

  it('says Settings at the foot where nobody signs in, not the name at the top again', async () => {
    who = { authEnabled: false, verified: false, user: null }
    await show()
    expect(screen.getByTestId('column-person').textContent).toContain('Settings')
    expect(screen.getByTestId('column-person').textContent).not.toContain('Wing Studio')
    expect(screen.getByTestId('column-person').querySelector('img')).toBeNull()
  })

  it('gives Settings and Help the column, and Back to Studio goes where the person was', async () => {
    await show('#view=query')
    fireEvent.click(within(await menu()).getByRole('button', { name: 'Settings' }))
    const sections = await within(column()).findByRole('navigation', { name: 'Settings' })
    expect(within(sections).getByRole('button', { name: 'General' })).toBeInTheDocument()
    expect(within(column()).getByText('Wing chat').closest('[hidden]')).not.toBeNull()
    // On to Help, and back past both.
    fireEvent.click(within(await menu()).getByRole('button', { name: 'Help' }))
    await within(column()).findByRole('navigation', { name: 'User guide' })
    fireEvent.click(within(column()).getByRole('button', { name: 'Back to Studio' }))
    await waitFor(() => expect(location.hash).toBe('#view=query'))
    await waitFor(() => expect(within(column()).getByText('Wing chat').closest('[hidden]')).toBeNull())
  })

  it('has Terminal after Library, a page of the one terminal, whose bar is its header', async () => {
    const { container } = await show('#view=library')
    const drawer = () => container.querySelector('.terminal-button')
    expect(drawer()).not.toBeNull()
    fireEvent.click(within(column()).getByRole('button', { name: 'Terminal' }))
    await waitFor(() => expect(location.hash).toBe('#view=terminal'))
    const panel = screen.getByLabelText('Terminal panel')
    expect(panel).toHaveAttribute('data-page', 'true')
    // One row says Terminal; a screen reader has the page's heading.
    expect(container.querySelector('.page-head')).toBeNull()
    expect(screen.getByRole('heading', { level: 1, name: 'Terminal' }).className).toBe('sr-only')
    expect(within(panel).getByRole('button', { name: 'Show the status panel' })).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: /^Show the sidebar/ })).toBeNull()
    fireEvent.click(within(column()).getByRole('button', { name: 'Hide the sidebar' }))
    fireEvent.click(within(panel).getByRole('button', { name: /^Show the sidebar/ }))
    expect(drawer()).toBeNull()
    act(() => setOneColumn(false))
    expect(within(panel).queryByRole('button')).toBeNull()
    expect(screen.queryByRole('heading', { level: 1, name: 'Terminal' })).toBeNull()
    expect(chat.panels).toBe(1)
  })

  it('heads every page with one button for the sidebar while it is folded', async () => {
    const { container } = await show('#view=library')
    expect(container.querySelector('.page-head h1')?.textContent).toBe('Library')
    expect(container.querySelector('.panel-toggle-float')).toBeNull()
    expect(screen.queryByRole('button', { name: /^Show the sidebar/ })).toBeNull()
    fireEvent.click(within(column()).getByRole('button', { name: 'Hide the sidebar' }))
    expect(container.querySelector('nav.column')).toHaveAttribute('inert')
    expect(localStorage.getItem('ade-column-folded')).toBe('1')
    fireEvent.click(screen.getByRole('button', { name: /^Show the sidebar/ }))
    expect(container.querySelector('nav.column')).not.toHaveAttribute('inert')
  })

  it('fills the column with every page on a Studio without the assistant', async () => {
    config = { ...config, aiEnabled: false }
    await show('#view=library')
    await waitFor(() => expect(rows()).toEqual(['Search', 'Library', 'Terminal', 'Transfers', 'Query', 'Stats', 'History']))
    expect(column().querySelector('.column-chats')).toBeNull()
  })
})

describe('under 900px', () => {
  beforeEach(() => { narrow = true })
  const open = () => { const b = screen.getByRole('button', { name: /^Show the sidebar/ }); b.focus(); fireEvent.click(b); return b }
  const drawer = () => document.querySelector('nav.column')!

  it('opens over the page, holds the focus, and gives it back', async () => {
    const { container } = await show('#view=query')
    expect(drawer()).toHaveAttribute('inert')
    const button = open()
    expect(drawer().className).toContain('open')
    expect(document.activeElement).toBe(drawer())
    expect(container.querySelector('main.content')).toHaveAttribute('inert')
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' })
    expect(drawer().className).not.toContain('open')
    expect(container.querySelector('main.content')).not.toHaveAttribute('inert')
    expect(document.activeElement).toBe(button)
    // A tap outside, and a pick.
    open(); fireEvent.click(screen.getByTestId('column-backdrop')); expect(drawer().className).not.toContain('open')
    open(); fireEvent.click(within(column()).getByRole('button', { name: 'Library' })); expect(drawer().className).not.toContain('open')
  })

  it('stays open on the sections of Settings, and a section closes it', async () => {
    await show('#view=query')
    open()
    fireEvent.click(within(await menu()).getByRole('button', { name: 'Settings' }))
    const sections = await within(column()).findByRole('navigation', { name: 'Settings' })
    expect(drawer().className).toContain('open')
    fireEvent.click(within(sections).getByRole('button', { name: 'Studio' }))
    expect(drawer().className).toContain('open')
    fireEvent.click(within(sections).getByRole('button', { name: 'General' }))
    expect(drawer().className).not.toContain('open')
  })

  it('keeps the same list as the window turns wide', async () => {
    await show()
    const link = screen.getByText('Wing chat')
    narrow = false
    act(() => { for (const f of later) f({ matches: false }) })
    expect(drawer()).not.toHaveAttribute('inert')
    expect(screen.getByText('Wing chat')).toBe(link)
  })
})

describe('Search over the page', () => {
  const keys = () => fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
  it('finds chats by title, pages and files by name, and goes on to the Search page', async () => {
    const opened: string[] = []
    shareChats({ chats: [{ id: 'c1', title: 'Lift against drag' }, { id: 'c2', title: 'Coupons' }], open: id => opened.push(id) })
    await show('#view=query')
    keys()
    const box = await screen.findByRole('combobox', { name: 'Search chats, files and pages' })
    // With nothing typed, the latest chats, and no file is asked for.
    expect(screen.getAllByRole('option').map(o => o.textContent)).toEqual(['Lift against drag', 'Coupons'])
    expect(asked.some(u => u.startsWith('/api/search'))).toBe(false)
    fireEvent.change(box, { target: { value: 'lif' } })
    await waitFor(() => expect(screen.getAllByRole('option').map(o => o.textContent)).toEqual(['Lift against drag', 'lift.csvreports', 'Search the contents of your files for “lif”']))
    expect(asked.filter(u => u.startsWith('/api/search'))).toHaveLength(1)
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(opened).toEqual(['c1'])
    expect(screen.queryByRole('combobox', { name: 'Search chats, files and pages' })).toBeNull()

    const searched = vi.fn()
    window.addEventListener('ade:search', e => searched((e as CustomEvent).detail.q), { once: true })
    keys()
    const again = await screen.findByRole('combobox', { name: 'Search chats, files and pages' })
    fireEvent.change(again, { target: { value: 'lif' } })
    await waitFor(() => expect(screen.getAllByRole('option')).toHaveLength(3))
    fireEvent.keyDown(again, { key: 'ArrowUp' })
    fireEvent.keyDown(again, { key: 'Enter' })
    expect(searched).toHaveBeenCalledWith('lif')
    expect(location.hash).toBe('#view=search')
  })
  it('shows up to 30 chats by title, newest first within the two ranks, and how many there are', async () => {
    // The list gives them newest first; every third title starts with the word.
    const chats = Array.from({ length: 90 }, (_, n) => ({ id: `c${n}`, title: n % 3 ? `Run ${n} of the mesh` : `Mesh ${n}` }))
    shareChats({ chats: [...chats, { id: 'x', title: 'Coupons' }], open: () => {} })
    await show('#view=query')
    keys()
    const box = await screen.findByRole('combobox', { name: 'Search chats, files and pages' })
    expect(within(screen.getByRole('group', { name: 'Latest chats' })).getAllByRole('option')).toHaveLength(6)
    fireEvent.change(box, { target: { value: 'mesh' } })
    const titles = within(await screen.findByRole('group', { name: 'Chats, 30 of 90' })).getAllByRole('option').map(o => o.textContent)
    expect(titles).toEqual(chats.filter((_, n) => n % 3 === 0).map(c => c.title))
    fireEvent.change(box, { target: { value: 'mesh 8' } })
    expect(within(await screen.findByRole('group', { name: 'Chats' })).getAllByRole('option').map(o => o.textContent)).toEqual(['Mesh 81', 'Mesh 84', 'Mesh 87'])
    fireEvent.change(box, { target: { value: 'run' } })
    const runs = within(await screen.findByRole('group', { name: 'Chats, 30 of 60' })).getAllByRole('option').map(o => o.textContent)
    expect(runs[0]).toBe('Run 1 of the mesh')
    expect(runs[29]).toBe('Run 44 of the mesh')
  })

  it('opens a page by name, and a file in the Library', async () => {
    await show()
    keys()
    fireEvent.change(await screen.findByRole('combobox', { name: 'Search chats, files and pages' }), { target: { value: 'hist' } })
    fireEvent.click(await screen.findByRole('option', { name: 'History' }))
    await waitFor(() => expect(location.hash).toBe('#view=history'))
    keys()
    fireEvent.change(await screen.findByRole('combobox', { name: 'Search chats, files and pages' }), { target: { value: 'lift' } })
    fireEvent.click(await screen.findByRole('option', { name: /lift.csv/ }))
    await waitFor(() => expect(location.hash).toBe('#open=file:reports/lift.csv'))
  })
})

describe('its styles', () => {
  const css = readFileSync(resolve(__dirname, '../src/column.css'), 'utf8')
  const styles = readFileSync(resolve(__dirname, '../src/styles.css'), 'utf8')

  it('keep New chat and Search in view over the chats, but on a very low window', () => {
    expect(css).toMatch(/^\.column-top \{ position: sticky; top: 0;[^}]*background: var\(--pw-nav-bg\)/m)
    expect(css).toMatch(/@media \(max-height: 480px\) \{\s*\.column-top \{ position: static; \}/)
  })

  // The sidebar cuts Check for updates to Check where it is narrow.
  it('have the whole words of an action in the menu at the foot', () => {
    expect(styles).toMatch(/@container navfooter [^{]*\{ \.footer-long \{ display: none; \} \}/)
    expect(css).toMatch(/^\.column-status \.footer-long \{ display: inline; \}/m)
  })
})

it('gives the focus back to the terminal, whose input no dialog finds, when Search closes with nothing picked', async () => {
  const input = document.createElement('textarea')
  const terminal = document.createElement('div')
  terminal.className = 'xterm'
  terminal.append(input)
  document.body.append(terminal)
  try {
    await show()
    input.focus()
    const search = within(column()).getByRole('button', { name: /^Search/ })
    // A press takes the focus with it unless it is prevented.
    if (fireEvent.mouseDown(search)) search.focus()
    fireEvent.click(search)
    const box = await screen.findByRole('combobox', { name: 'Search chats, files and pages' })
    await waitFor(() => expect(document.activeElement).toBe(box))
    fireEvent.keyDown(box, { key: 'Escape' })
    await waitFor(() => expect(document.activeElement).toBe(input))
  } finally { terminal.remove() }
})

describe('what Search over the page left out', () => {
  const left = [
    { id: 'u-lab', label: 'Lab index', reason: 'me@lab refused the sign-in over ssh', partial: false },
    { id: 'shelf', label: 'Shelf', reason: '2 folders could not be read', partial: true },
  ]
  const said = 'Left out: Lab index (me@lab refused the sign-in over ssh). Searched in part: Shelf (2 folders could not be read).'
  const find = async (word: string) => {
    fireEvent.keyDown(window, { key: 'k', ctrlKey: true })
    fireEvent.change(await screen.findByRole('combobox', { name: 'Search chats, files and pages' }), { target: { value: word } })
  }
  beforeEach(() => {
    const was = fetch
    vi.stubGlobal('fetch', vi.fn(async (input: string) => (String(input).startsWith('/api/search?name=')
      ? (asked.push(String(input)), json({ hits: [], omitted: String(input).includes('name=lift') ? left : undefined })) : was(input))))
  })

  it('is one line under the results, from the same answer, that opens the Search page with the words typed', async () => {
    await show('#view=query')
    await find('lift')
    const line = await screen.findByRole('button', { name: said })
    expect(line.closest('[role=status]')).not.toBeNull()
    expect(asked.filter(u => u.startsWith('/api/search'))).toHaveLength(1)
    const searched = vi.fn()
    window.addEventListener('ade:search', e => searched((e as CustomEvent).detail.q), { once: true })
    fireEvent.click(line)
    expect(searched).toHaveBeenCalledWith('lift')
    expect(location.hash).toBe('#view=search')
    expect(screen.queryByRole('combobox', { name: 'Search chats, files and pages' })).toBeNull()
  })

  it('goes once nothing is left out, and with the box empty', async () => {
    await show('#view=query')
    await find('lift')
    await screen.findByRole('button', { name: said })
    const box = screen.getByRole('combobox', { name: 'Search chats, files and pages' })
    fireEvent.change(box, { target: { value: 'fan' } })
    await waitFor(() => expect(screen.queryByRole('button', { name: said })).toBeNull())
    fireEvent.change(box, { target: { value: 'lift' } })
    await screen.findByRole('button', { name: said })
    fireEvent.change(box, { target: { value: '' } })
    expect(screen.queryByRole('button', { name: said })).toBeNull()
  })

  it('opens the library\'s card where the Studio shows no Search page', async () => {
    config = { ...config, sections: ['library', 'query'] }
    await show('#view=query')
    await find('lift')
    fireEvent.click(await screen.findByRole('button', { name: said }))
    expect(location.hash).toBe('#view=settings:libraries')
  })
})

describe('Escape in the search field of the two-column sidebar', () => {
  it('empties it and gives the focus back where it was, the terminal too', async () => {
    setOneColumn(false)
    const input = document.createElement('textarea')
    document.body.append(input)
    try {
      render(<UIProvider><App /></UIProvider>)
      await act(() => reloadAppConfig())
      const field = await screen.findByLabelText('Search the knowledge base')
      act(() => input.focus())
      act(() => field.focus())
      fireEvent.change(field, { target: { value: 'lift' } })
      fireEvent.keyDown(field, { key: 'Escape' })
      expect(field).toHaveValue('')
      expect(document.activeElement).toBe(input)
      // Reached with nothing in focus before, it only lets go.
      act(() => input.blur())
      act(() => field.focus())
      fireEvent.keyDown(field, { key: 'Escape' })
      expect(document.activeElement).toBe(document.body)
    } finally { input.remove() }
  })
})
