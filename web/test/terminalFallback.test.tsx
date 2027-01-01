import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

// Where a page is not allowed the app shows the first that is. Terminal is
// a page that starts a shell, so it is never that fallback while another
// page is allowed: the pages are stand-ins, the terminal panel is the real
// one, and every connection it asks for is counted.
const { page, opened } = vi.hoisted(() => ({
  page: (name: string) => ({ [name]: () => `${name} page` }),
  opened: { count: 0 },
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
vi.mock('../src/terminal/socket', async importOriginal => {
  const real = await importOriginal<typeof import('../src/terminal/socket')>()
  return {
    ...real,
    checkTerminal: async () => null,
    openTerminal: () => {
      opened.count++
      return { onData: () => () => {}, write() {}, resize() {}, close() {}, onState: () => () => {}, onExit: () => () => {} }
    },
  }
})

import App from '../src/App'
import { forgetAppConfigForTests } from '../src/config'
import { reloadOneColumn, setOneColumn } from '../src/oneColumn'
import { share } from '../src/statusShare'

let aiEnabled = false
beforeEach(() => {
  aiEnabled = false
  opened.count = 0
  forgetAppConfigForTests()
  // No sign-in, so this computer's shell is allowed and the page opens one.
  share({ authEnabled: false })
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    const body = url === '/api/config'
      ? { appName: 'Studio', aiEnabled, platform: false, user: { id: 'u', username: 'u' } }
      : url.startsWith('/api/setup/status') ? { firstRun: false, standalone: true, canRestart: false }
        : { libraries: [], available: true, usable: false, systems: [] }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})
afterEach(() => { cleanup(); localStorage.clear(); reloadOneColumn(); share({ authEnabled: null }); vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

const terminal = () => document.querySelector('section.terminal-panel') as HTMLElement | null
// The same with the One sidebar preview, whose menu has an order of its own.
const LAYOUTS = [['off', false], ['on', true]] as const
const settle = () => act(async () => { await new Promise(r => setTimeout(r, 300)) })

it.each(LAYOUTS)('opens on Library, not Terminal, with the assistant off, and starts no shell (One sidebar %s)', async (_, on) => {
  setOneColumn(on)
  render(<App />)
  await waitFor(() => expect(location.hash).toBe('#view=library'))
  await settle()
  expect(screen.getByText('LibraryView page')).toBeInTheDocument()
  expect(terminal()?.classList.contains('as-page') ?? false).toBe(false)
  expect(opened.count).toBe(0)
})

it.each(LAYOUTS)('opens Terminal by its address with the assistant off, and Show as a drawer lands on Library (One sidebar %s)', async (_, on) => {
  setOneColumn(on)
  history.replaceState(null, '', location.pathname + '#view=terminal')
  render(<App />)
  await waitFor(() => expect(terminal()?.classList.contains('as-page')).toBe(true))
  await waitFor(() => expect(opened.count).toBe(1))
  expect(location.hash).toBe('#view=terminal')
  fireEvent.click(screen.getByRole('button', { name: 'Show as a drawer' }))
  await waitFor(() => expect(location.hash).toBe('#view=library'))
  expect(screen.getByText('LibraryView page')).toBeInTheDocument()
  expect(terminal()?.classList.contains('as-page')).toBe(false)
  expect(terminal()?.hidden).toBe(false)
  expect(opened.count).toBe(1)
})

it('changes nothing with the assistant on: it opens on Assistant, and Show as a drawer goes back there', async () => {
  aiEnabled = true
  const first = render(<App />)
  await settle()
  expect(location.hash).toBe('')
  expect(screen.getByText('ChatView page')).toBeInTheDocument()
  expect(opened.count).toBe(0)
  first.unmount()

  forgetAppConfigForTests()
  history.replaceState(null, '', location.pathname + '#view=terminal')
  render(<App />)
  await waitFor(() => expect(terminal()?.classList.contains('as-page')).toBe(true))
  fireEvent.click(screen.getByRole('button', { name: 'Show as a drawer' }))
  await waitFor(() => expect(location.hash).toBe(''))
  expect(screen.getByText('ChatView page')).toBeInTheDocument()
  expect(terminal()?.hidden).toBe(false)
})
