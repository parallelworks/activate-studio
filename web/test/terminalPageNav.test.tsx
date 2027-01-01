import { act, fireEvent, render, waitFor, within } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { useEffect } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

// The navigation is under test, not the pages; each page is a stand-in, and
// the terminal panel records where it is put and how often it is made.
const { page, panel } = vi.hoisted(() => ({
  page: (name: string) => ({ [name]: () => `${name} page` }),
  panel: { mounts: 0, page: [] as boolean[], place: null as null | ((page: boolean) => void) },
}))
vi.mock('../src/views/ChatView', () => page('ChatView'))
vi.mock('../src/views/LibraryView', () => page('LibraryView'))
vi.mock('../src/views/SearchView', () => page('SearchView'))
vi.mock('../src/views/QueryView', () => page('QueryView'))
vi.mock('../src/views/OverviewView', () => page('OverviewView'))
vi.mock('../src/views/HistoryView', () => page('HistoryView'))
vi.mock('../src/views/AgentsView', () => page('AgentsView'))
vi.mock('../src/views/WorkflowsView', () => page('WorkflowsView'))
vi.mock('../src/views/SettingsView', () => page('SettingsView'))
vi.mock('../src/views/HelpView', () => page('HelpView'))
vi.mock('../src/components/StatusFooter', () => page('StatusFooter'))
vi.mock('../src/components/RunPane', () => ({ ...page('RunPane'), ...page('FullViewHost') }))
vi.mock('../src/terminal/TerminalPanel', () => ({
  TerminalPanel: ({ page: p, onPlace }: { page?: boolean; onPlace?: (page: boolean) => void }) => {
    useEffect(() => { panel.mounts++ }, [])
    panel.page.push(!!p)
    panel.place = onPlace ?? null
    return <section aria-label="Terminal stand-in" data-page={String(!!p)} />
  },
}))

import App from '../src/App'
import { forgetAppConfigForTests } from '../src/config'

let sections: string[] | undefined
beforeEach(() => {
  sections = undefined
  panel.mounts = 0; panel.page = []; panel.place = null
  forgetAppConfigForTests()
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    const body = url === '/api/config'
      ? { appName: 'Studio', sections, aiEnabled: true, platform: false, user: { id: 'u', username: 'u' } }
      : url.startsWith('/api/setup/status') ? { firstRun: false, standalone: true, canRestart: false } : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

const nav = (c: HTMLElement) => c.querySelector('.sidenav') as HTMLElement
const shownAsPage = (c: HTMLElement) => c.querySelector('[aria-label="Terminal stand-in"]')?.getAttribute('data-page') === 'true'

// Terminal is a page of its own, after Assistant, with its own address. It
// is the one panel given the page's place: never a second one, never made
// anew, and Show as a drawer goes back to the page it was opened from.
it('opens the one terminal as a page from its entry after Assistant, and back', async () => {
  const { container } = render(<App />)
  await waitFor(() => expect(within(nav(container)).getByTitle('Terminal')).toBeInTheDocument())
  const titles = [...nav(container).querySelectorAll('.sidenav-items:not(.sidenav-secondary) > .sidenav-item, .sidenav-items:not(.sidenav-secondary) > .sidenav-group')]
    .map(e => e.getAttribute('title') ?? e.querySelector('.sidenav-group-head span')?.textContent)
  expect(titles.slice(0, 2)).toEqual(['Assistant', 'Terminal'])
  // Its icon has the others' 16px box, so its label lines up with theirs.
  for (const title of ['Assistant', 'Terminal', 'Library']) {
    const svg = within(nav(container)).getByTitle(title).querySelector('svg')
    expect([svg?.getAttribute('width'), svg?.getAttribute('height')]).toEqual(['16', '16'])
  }

  fireEvent.click(within(nav(container)).getByTitle('Library'))
  fireEvent.click(within(nav(container)).getByTitle('Terminal'))
  await waitFor(() => expect(location.hash).toBe('#view=terminal'))
  expect(shownAsPage(container)).toBe(true)
  expect(container.querySelector('main.content')?.classList.contains('terminal-page')).toBe(true)
  expect(within(nav(container)).getByTitle('Terminal').classList.contains('active')).toBe(true)

  act(() => { panel.place?.(false) })
  await waitFor(() => expect(location.hash).toBe('#view=library'))
  expect(shownAsPage(container)).toBe(false)
  act(() => { panel.place?.(true) })
  await waitFor(() => expect(location.hash).toBe('#view=terminal'))
  expect(panel.mounts).toBe(1)

  // Back and forward walk the change of place too.
  act(() => { history.back() })
  await waitFor(() => expect(shownAsPage(container)).toBe(false))
  expect(panel.mounts).toBe(1)
})

it('opens on the Terminal page from its address at load', async () => {
  history.replaceState(null, '', `${location.pathname}#view=terminal`)
  const { container } = render(<App />)
  await waitFor(() => expect(shownAsPage(container)).toBe(true))
  // With nothing to go back to, Show as a drawer goes to Assistant.
  act(() => { panel.place?.(false) })
  await waitFor(() => expect(shownAsPage(container)).toBe(false))
  expect(location.hash).toBe('')
})

// The same switch as the drawer: off, there is no page and no entry, and its
// address goes to the first page shown.
it('has no Terminal page where the terminal is switched off', async () => {
  sections = ['chat', 'library', 'settings', 'help']
  history.replaceState(null, '', `${location.pathname}#view=terminal`)
  const { container } = render(<App />)
  await waitFor(() => expect(location.hash).toBe(''))
  expect(within(nav(container)).queryByTitle('Terminal')).toBeNull()
  expect(container.querySelector('[aria-label="Terminal stand-in"]')).toBeNull()
})

// On a phone the page is in More, once; the bottom bar is as it was.
it('puts the page in More on a phone, once, and leaves the bottom bar as it was', async () => {
  const { container } = render(<App />)
  await waitFor(() => expect(within(nav(container)).getByTitle('Terminal')).toBeInTheDocument())
  expect(within(nav(container)).getByTitle('Terminal').classList.contains('mob-hide')).toBe(true)
  fireEvent.click(within(nav(container)).getByTitle('More'))
  const sheet = container.querySelector('.nav-more-sheet') as HTMLElement
  expect(within(sheet).getAllByText('Terminal')).toHaveLength(1)
  fireEvent.click(within(sheet).getByText('Terminal'))
  await waitFor(() => expect(location.hash).toBe('#view=terminal'))
  expect(shownAsPage(container)).toBe(true)
})

// On a phone on its side More was taller than the window, and its first
// entries, Terminal among them, stood above the top, out of reach.
it('keeps More under the top of the window, and scrolls it', () => {
  const css = readFileSync(resolve(__dirname, '../src/styles.css'), 'utf8')
  const rule = (name: string) => css.match(new RegExp(`^  \\${name} \\{([^}]*)\\}`, 'm'))?.[1] ?? ''
  const sheet = rule('.nav-more-sheet')
  expect(sheet).toMatch(/max-height: calc\(100dvh - var\(--sheet-room\)\)/)
  expect(sheet).toMatch(/--sheet-foot: [^;]*safe-area-inset-bottom/)
  expect(sheet).toMatch(/--sheet-room: [^;]*--sheet-foot[^;]*safe-area-inset-top/)
  expect(sheet).toMatch(/bottom: var\(--sheet-foot\)/)
  expect(rule('.nav-more-list')).toMatch(/min-height: 0; overflow-y: auto; overscroll-behavior: contain/)
})

it('opens More with the open page in view', async () => {
  history.replaceState(null, '', `${location.pathname}#view=help`)
  const { container } = render(<App />)
  await waitFor(() => expect(within(nav(container)).getByTitle('Terminal')).toBeInTheDocument())
  // jsdom lays nothing out: rows 44 high in a list that shows 200.
  const list = (e: Element) => e.classList.contains('nav-more-list')
  const spies = [
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) { return list(this) ? 200 : 44 }),
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function (this: Element) { return list(this) ? this.children.length * 44 : 44 }),
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      if (list(this)) return new DOMRect(0, 0, 300, 200)
      const at = [...(this.parentElement?.children ?? [])].indexOf(this)
      return new DOMRect(0, at * 44 - (this.parentElement?.scrollTop ?? 0), 300, 44)
    }),
  ]
  try {
    fireEvent.click(within(nav(container)).getByTitle('More'))
    const row = within(container.querySelector('.nav-more-sheet') as HTMLElement).getByText('Help').closest('button')!
    expect(row.classList.contains('active')).toBe(true)
    expect(container.querySelector('.nav-more-list')?.scrollTop).toBeGreaterThan(0)
    expect(row.getBoundingClientRect().bottom).toBeLessThanOrEqual(200)
    expect(row.getBoundingClientRect().top).toBeGreaterThanOrEqual(0)
  } finally { spies.forEach(s => s.mockRestore()) }
})

// Switched off while the page is on screen (another window's Settings, read
// here at the next read of the settings): the page goes, as any page
// switched off does, and the panel with it, which ends its shells.
it('leaves the Terminal page when the terminal is switched off meanwhile', async () => {
  history.replaceState(null, '', `${location.pathname}#view=terminal`)
  const { container } = render(<App />)
  await waitFor(() => expect(shownAsPage(container)).toBe(true))
  sections = ['chat', 'library', 'settings', 'help']
  act(() => { window.dispatchEvent(new Event('ade:config-changed')) })
  await waitFor(() => expect(container.querySelector('[aria-label="Terminal stand-in"]')).toBeNull())
  expect(location.hash).toBe('')
  expect(within(nav(container)).queryByTitle('Terminal')).toBeNull()
})

// Show as a drawer goes back to the page come from only while it is shown;
// switched off meanwhile, it goes to the first page shown, never Terminal.
it('goes to the first page shown when the page come from was switched off meanwhile', async () => {
  const { container } = render(<App />)
  await waitFor(() => expect(within(nav(container)).getByTitle('Library')).toBeInTheDocument())
  fireEvent.click(within(nav(container)).getByTitle('Library'))
  fireEvent.click(within(nav(container)).getByTitle('Terminal'))
  await waitFor(() => expect(shownAsPage(container)).toBe(true))
  sections = ['terminal', 'search', 'settings', 'help']
  act(() => { window.dispatchEvent(new Event('ade:config-changed')) })
  await waitFor(() => expect(within(nav(container)).queryByTitle('Library')).toBeNull())
  expect(shownAsPage(container)).toBe(true)
  act(() => { panel.place?.(false) })
  await waitFor(() => expect(location.hash).toBe('#view=search'))
  expect(shownAsPage(container)).toBe(false)
})
