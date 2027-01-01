import { fireEvent, render, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The navigation is under test, not the pages; each page is a stand-in.
const { page, reload } = vi.hoisted(() => ({ page: (name: string) => ({ [name]: () => `${name} page` }), reload: { calls: 0 } }))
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
vi.mock('../src/shellWorker', async original => ({ ...(await original<object>()), reloadOntoNewest: async () => { reload.calls++ } }))

import App from '../src/App'
import { runsInstalled } from '../src/install'

/** The display modes the page matches: an installed app's, or a tab's. */
let modes: string[] = []
beforeEach(() => {
  modes = []
  reload.calls = 0
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: modes.some(m => q.includes(`(display-mode: ${m})`)), media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    const body = url === '/api/config'
      ? { appName: 'Studio', sections: ['library', 'search', 'settings', 'help'], aiEnabled: true, platform: false, user: { id: 'u', username: 'u' } }
      : url.startsWith('/api/setup/status') ? { firstRun: false, standalone: true, canRestart: false } : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); delete (navigator as { standalone?: boolean }).standalone; history.replaceState(null, '', location.pathname) })

describe('Reload, where the app has no address bar', () => {
  it('knows an installed app by its display mode, or by a home screen app on an iPad or iPhone', () => {
    expect(runsInstalled()).toBe(false)
    modes = ['standalone']
    expect(runsInstalled()).toBe(true)
    modes = ['window-controls-overlay']
    expect(runsInstalled()).toBe(true)
    modes = []
    Object.defineProperty(navigator, 'standalone', { value: true, configurable: true })
    expect(runsInstalled()).toBe(true)
  })

  it('is at the foot of the sidebar in an installed app, and reloads the page where it is', async () => {
    modes = ['standalone']
    history.replaceState(null, '', `${location.pathname}#view=search`)
    const { container } = render(<App />)
    const nav = container.querySelector('.sidenav-secondary') as HTMLElement
    const item = await waitFor(() => within(nav).getByRole('button', { name: /^Reload$/ }))
    fireEvent.click(item)
    expect(reload.calls).toBe(1)
    expect(location.hash).toBe('#view=search')
  })

  it('is not in a browser tab\'s sidebar, whose browser reloads it, and is in the phone\'s More sheet either way', async () => {
    const { container } = render(<App />)
    const nav = container.querySelector('.sidenav') as HTMLElement
    await waitFor(() => expect(within(nav).getByTitle('Search')).toBeInTheDocument())
    expect(within(container.querySelector('.sidenav-secondary') as HTMLElement).queryByRole('button', { name: /^Reload$/ })).toBeNull()
    fireEvent.click(within(nav).getByTitle('More'))
    const sheet = container.querySelector('.nav-more-sheet') as HTMLElement
    fireEvent.click(within(sheet).getByRole('button', { name: /^Reload$/ }))
    expect(reload.calls).toBe(1)
    expect(container.querySelector('.nav-more-sheet')).toBeNull()
  })
})
