import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The panel's target check is held open by the test, so it can be answered
// after the panel has been closed.
const mocks = vi.hoisted(() => {
  let answer: (why: string | null) => void = () => {}
  const checkTerminal = vi.fn(() => new Promise<string | null>(resolve => { answer = resolve }))
  const openTerminal = vi.fn()
  // Each shell's end, so a test can end one.
  const exits: ((code: number | null) => void)[] = []
  // Each shell's link: what its view listens with, its sizes, and its end.
  const links: { data: ((d: string) => void)[]; sizes: [number, number][]; closed: boolean }[] = []
  return { checkTerminal, openTerminal, exits, links, answer: (why: string | null) => answer(why) }
})

vi.mock('../src/terminal/socket', async importOriginal => {
  const real = await importOriginal<typeof import('../src/terminal/socket')>()
  const link = () => {
    const rec = { data: [] as ((d: string) => void)[], sizes: [] as [number, number][], closed: false }
    mocks.links.push(rec)
    return {
    onData: (h: (d: string) => void) => { rec.data.push(h); return () => { rec.data = rec.data.filter(x => x !== h) } },
    write() {},
    resize(cols: number, rows: number) { rec.sizes.push([cols, rows]) },
    close() { rec.closed = true },
    onState: () => () => {},
    onExit: (h: (code: number | null) => void) => { mocks.exits.push(h); return () => {} },
    }
  }
  return {
    ...real,
    checkTerminal: mocks.checkTerminal,
    openTerminal: (...args: Parameters<typeof real.openTerminal>) => {
      mocks.openTerminal(...args)
      return link() as unknown as ReturnType<typeof real.openTerminal>
    },
  }
})

import { PIKO_ENDED, TerminalPanel } from '../src/terminal/TerminalPanel'
import { endShells, openPikoInTerminal, shellsRunning } from '../src/terminal/socket'
import { share } from '../src/statusShare'

describe('TerminalPanel', () => {
  beforeEach(() => {
    mocks.checkTerminal.mockClear()
    mocks.openTerminal.mockClear()
    mocks.exits.length = 0
    mocks.links.length = 0
    share({ authEnabled: false })
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.pathname === '/api/user-libraries') return json({ libraries: [], available: true })
      if (url.pathname === '/api/user-libraries/pw/systems') return json({ usable: false, systems: [], error: null })
      return json({})
    }))
  })
  afterEach(() => {
    cleanup()
    share({ authEnabled: null })
    vi.unstubAllGlobals()
  })

  // The server's answer to the panel's target check, as the test wants it.
  function stubTargets(pwUsable: boolean, piko = false) {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.pathname === '/api/user-libraries') return json({ libraries: [], available: true })
      if (url.pathname === '/api/terminal/libraries') return json({ libraries: [], piko })
      if (url.pathname === '/api/user-libraries/pw/systems') {
        return json(pwUsable
          ? { usable: true, systems: [{ name: 'cluster-a', status: 'active' }], error: null }
          : { usable: false, systems: [], error: null })
      }
      return json({})
    }))
  }

  // With no cluster, no ssh library and no local shell, the chevron would
  // only be a disabled button that asks why; it is not shown at all.
  it('shows no ssh menu when nothing is offered', async () => {
    share({ authEnabled: true })
    stubTargets(false)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(screen.getByText(/Nothing to open yet/)).toBeTruthy())
    expect(screen.queryByLabelText('Start SSH session')).toBeNull()
  })

  it('shows the ssh menu once a cluster answers', async () => {
    share({ authEnabled: true })
    stubTargets(true)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(screen.getByLabelText('Start SSH session')).toBeTruthy())
  })

  // Signed in, `+` is the viewer's own workspace, opened with their own key,
  // and the panel opens it first; never a shell on the Studio's computer.
  it('opens the workspace from + when signed in with pw access', async () => {
    share({ authEnabled: true })
    stubTargets(true)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'pw', site: 'workspace' }))
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(1))
    const plus = screen.getByLabelText('New shell on your workspace') as HTMLButtonElement
    expect(plus.disabled).toBe(false)
    fireEvent.click(plus)
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledTimes(2))
    expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'pw', site: 'workspace' })
  })

  // Signed out, + stays this computer and the workspace is a menu pick;
  // nothing asks for it to start until it is picked.
  it('offers the workspace in the menu when + is this computer', async () => {
    share({ authEnabled: false })
    stubTargets(true)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'local' }))
    await act(async () => { mocks.answer(null) })
    expect(screen.getByLabelText('New shell on this computer')).toBeTruthy()
    fireEvent.click(await screen.findByLabelText('Start SSH session'))
    fireEvent.click(await screen.findByText('Your workspace'))
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'pw', site: 'workspace' }))
    const posted = (fetch as unknown as { mock: { calls: unknown[][] } }).mock.calls.some(([u]) => String(u).includes('/api/terminal/workspace/start'))
    expect(posted).toBe(false)
  })

  it('asks for the workspace to start as the page loads when signed in', async () => {
    share({ authEnabled: true })
    stubTargets(true)
    render(<TerminalPanel />)
    await waitFor(() => {
      const calls = (fetch as unknown as { mock: { calls: unknown[][] } }).mock.calls
      expect(calls.some(([u, init]) => String(u).includes('/api/terminal/workspace/start') && (init as RequestInit | undefined)?.method === 'POST')).toBe(true)
    })
  })

  it('keeps + off when signed in without pw access', async () => {
    share({ authEnabled: true })
    stubTargets(false)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(screen.getByText(/Sign in to ACTIVATE under Settings, Accounts for a shell on your workspace/)).toBeTruthy())
    const add = screen.getByTestId('add-terminal') as HTMLButtonElement
    expect(add.disabled).toBe(true)
    // + stands for the workspace here, never this computer.
    expect(add.getAttribute('aria-label')).toBe('New shell on your workspace')
    expect(mocks.checkTerminal).not.toHaveBeenCalled()
  })

  // Each library is offered in the menu and opens in its own folder: the
  // server is asked for the library, not a site, so it finds the folder.
  it('offers each library and opens a shell in it', async () => {
    share({ authEnabled: false })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.pathname === '/api/user-libraries') return json({ libraries: [], available: true })
      if (url.pathname === '/api/user-libraries/pw/systems') return json({ usable: false, systems: [], error: null })
      if (url.pathname === '/api/terminal/libraries') return json({ libraries: [{ id: 'kb', label: 'My library', where: 'This computer', folder: '/Users/ada/kb' }] })
      return json({})
    }))
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    const opened = mocks.openTerminal.mock.calls.length
    fireEvent.click(await screen.findByLabelText('Start SSH session'))
    fireEvent.click(await screen.findByText('My library'))
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'library', library: 'kb' }))
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal.mock.calls.length).toBe(opened + 1))
    expect(mocks.openTerminal.mock.calls.at(-1)?.[0]).toEqual({ kind: 'library', library: 'kb' })
  })

  // A cluster that came up, or a pw CLI installed, since the panel last
  // looked shows when it is reopened: the app does not need a restart.
  it('re-reads the clusters when the panel reopens', async () => {
    share({ authEnabled: true })
    stubTargets(false)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(screen.getByText(/Nothing to open yet/)).toBeTruthy())
    expect(screen.queryByLabelText('Start SSH session')).toBeNull()

    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    expect(screen.queryByLabelText('Terminal')).toBeNull()
    stubTargets(true)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(screen.getByLabelText('Start SSH session')).toBeTruthy())
  })

  // Closing the panel while the server is still being asked about a target
  // must not open the shell behind the closed panel: it would run with
  // nothing on screen to end it.
  it('opens no shell when closed while the target check is in flight', async () => {
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    expect(screen.getByLabelText('Terminal')).toBeTruthy()
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())

    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    expect(screen.queryByLabelText('Terminal')).toBeNull()

    await act(async () => { mocks.answer(null) })
    expect(mocks.openTerminal).not.toHaveBeenCalled()
    expect(screen.queryByLabelText('Terminal')).toBeNull()
  })

  // A split asked for in a tab that is closed while the target check runs
  // must still leave a shell on screen: the pane would otherwise be dropped
  // while its link stayed open.
  it('opens the split shell in a new tab when its tab is closed meanwhile', async () => {
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    // The panel opens a shell of its own when it can; answer that check.
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(document.querySelectorAll('.terminal-tab').length).toBe(1))

    const checksBefore = mocks.checkTerminal.mock.calls.length
    act(() => { screen.getByLabelText('Split terminal').click() })
    await waitFor(() => expect(mocks.checkTerminal.mock.calls.length).toBe(checksBefore + 1))
    act(() => { (document.querySelector('.terminal-tab-close') as HTMLButtonElement).click() })
    expect(document.querySelectorAll('.terminal-tab').length).toBe(0)

    await act(async () => { mocks.answer(null) })
    // The shell is on screen, in a tab of its own: not dropped with the tab.
    await waitFor(() => expect(document.querySelectorAll('.terminal-tab').length).toBe(1))
  })
  // A chat's Open in the Studio's terminal: the closed panel comes up with
  // piko on the chat, by its id alone, in a tab named after the chat, and
  // opens no shell of its own first.
  it("opens piko on a chat in a tab named after it, and goes back to that tab when asked again", async () => {
    render(<TerminalPanel />)
    expect(screen.queryByLabelText('Terminal')).toBeNull()
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    expect(screen.getByLabelText('Terminal')).toBeTruthy()
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'piko', session: 'e1' }))
    // A second press while the first is checked opens nothing more.
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(1))
    expect(mocks.checkTerminal).toHaveBeenCalledTimes(1)
    expect(mocks.openTerminal.mock.calls[0][0]).toEqual({ kind: 'piko', session: 'e1' })
    await waitFor(() => expect(document.querySelectorAll('.terminal-tab').length).toBe(1))
    expect(document.querySelector('.terminal-tab')?.textContent).toContain('Fix the build')

    // Asked again with its tab open: that tab, not a second piko.
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await act(async () => {})
    expect(mocks.checkTerminal).toHaveBeenCalledTimes(1)
    expect(document.querySelectorAll('.terminal-tab').length).toBe(1)

    // Another chat is a tab of its own.
    act(() => { openPikoInTerminal({ session: 'e2', label: 'Docs' }) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'piko', session: 'e2' }))
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(2))
    expect(mocks.openTerminal.mock.calls[1][0]).toEqual({ kind: 'piko', session: 'e2' })
    // Two tabs move to the list beside the panes, each by its chat's name.
    await waitFor(() => expect(screen.getAllByText('Docs').length).toBeGreaterThan(0))
    expect(screen.getAllByText('Fix the build').length).toBeGreaterThan(0)
  })

  // piko ending by itself is said as a shell's end is, with a way to open it
  // again in the same tab; asking for the chat again does the same.
  it('says when piko has ended, and opens it again in its tab', async () => {
    render(<TerminalPanel />)
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.exits.length).toBeGreaterThan(0))
    act(() => { for (const h of mocks.exits) h(0) })
    expect(await screen.findByText(PIKO_ENDED)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Open piko again' }))
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(2))
    expect(mocks.openTerminal.mock.calls[1][0]).toEqual({ kind: 'piko', session: 'e1' })
    expect(document.querySelectorAll('.terminal-tab').length).toBe(1)

    act(() => { for (const h of mocks.exits) h(0) })
    await screen.findByText(PIKO_ENDED)
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(3))
    expect(mocks.checkTerminal).toHaveBeenCalledTimes(1)
    expect(document.querySelectorAll('.terminal-tab').length).toBe(1)
  })

  // Where the server refuses, its sentence shows and no tab opens.
  it("shows the server's sentence where piko does not open", async () => {
    render(<TerminalPanel />)
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer('piko is not installed on this computer.') })
    expect(await screen.findByText(/piko is not installed on this computer\./)).toBeTruthy()
    expect(mocks.openTerminal).not.toHaveBeenCalled()
  })

  // The + arrow's list has piko, which opens piko's list of chats.
  it("offers piko in the menu, which opens piko's list of chats", async () => {
    share({ authEnabled: false })
    stubTargets(false, true)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'local' }))
    await act(async () => { mocks.answer(null) })
    fireEvent.click(await screen.findByLabelText('Start SSH session'))
    fireEvent.click(await screen.findByRole('menuitem', { name: /piko's list of chats/ }))
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'piko' }))
  })

  it('offers no piko signed in', async () => {
    share({ authEnabled: true })
    stubTargets(true)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    fireEvent.click(await screen.findByLabelText('Start SSH session'))
    await screen.findByText('cluster-a')
    expect(screen.queryByRole('menuitem', { name: /piko's list of chats/ })).toBeNull()
  })

  // Where the server says piko never opens here (Windows, for one), the
  // menu has no piko, and with nothing else no arrow at all.
  it('offers no piko where the server says it never opens', async () => {
    share({ authEnabled: false })
    stubTargets(false, false)
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'local' }))
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(fetch).toHaveBeenCalledWith('/api/terminal/libraries', expect.anything()))
    await act(async () => {})
    expect(screen.queryByLabelText('Start SSH session')).toBeNull()
  })

  // Split beside piko is a shell on this computer, not a second piko on
  // the same session.
  it('splits a piko tab with a shell on this computer', async () => {
    render(<TerminalPanel />)
    act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(1))
    act(() => { screen.getByLabelText('Split terminal').click() })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledTimes(2))
    expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'local' })
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(2))
    expect(mocks.openTerminal.mock.calls[1][0]).toEqual({ kind: 'local' })
  })

  // Signed in, Split beside piko on a cluster chat is what + opens, the
  // viewer's workspace: never a shell on the Studio's computer.
  it('splits a piko tab with the workspace when signed in', async () => {
    share({ authEnabled: true })
    stubTargets(true)
    render(<TerminalPanel />)
    act(() => { openPikoInTerminal({ session: 'e1', label: 'On the cluster' }) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledWith({ kind: 'piko', session: 'e1' }))
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(mocks.openTerminal).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(screen.getByLabelText('Start SSH session')).toBeTruthy())
    act(() => { screen.getByLabelText('Split terminal').click() })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'pw', site: 'workspace' }))
  })

  // The terminal theme setting: Match Studio by default, and the whole
  // panel (its toolbar, tabs, settings, menus and views) in the look it gives.
  // Hide puts the terminal away: shown again, each view is the one it was,
  // with its output, what came while it was hidden, and the keyboard.
  it('keeps each view while hidden, with what came meanwhile', async () => {
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(document.querySelector('.terminal-tabpanes .xterm')).not.toBeNull())
    const view = document.querySelector('.terminal-tabpanes .xterm')
    const say = (text: string) => act(() => { mocks.links[0]!.data.forEach(h => h(text)) })
    say('before-hiding\r\n')

    fireEvent.click(screen.getByLabelText('Hide terminal'))
    expect((document.querySelector('section.terminal-panel') as HTMLElement).hidden).toBe(true)
    say('while-hidden\r\n')
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })

    expect((document.querySelector('section.terminal-panel') as HTMLElement).hidden).toBe(false)
    expect(document.querySelector('.terminal-tabpanes .xterm')).toBe(view)
    await waitFor(() => expect(view!.querySelector('.xterm-rows')?.textContent).toContain('while-hidden'))
    expect(view!.querySelector('.xterm-rows')?.textContent).toContain('before-hiding')
    expect(view!.contains(document.activeElement)).toBe(true)
    expect(mocks.openTerminal).toHaveBeenCalledTimes(1)
    expect(mocks.links[0]!.closed).toBe(false)
  })

  // Gone from the page (the terminal switched off), the panel ends its
  // shells: nothing would be left to reach them.
  it('ends its shells when it leaves the page', async () => {
    const page = render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(shellsRunning()).toBe(1))
    page.unmount()
    expect(mocks.links[0]!.closed).toBe(true)
    expect(shellsRunning()).toBe(0)
  })

  // Settings, once the person said yes, asks for the shells to end.
  it('ends its shells when Settings asks', async () => {
    render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
    await act(async () => { mocks.answer(null) })
    await waitFor(() => expect(shellsRunning()).toBe(1))
    act(() => { endShells() })
    expect(mocks.links[0]!.closed).toBe(true)
    await waitFor(() => expect(shellsRunning()).toBe(0))
    expect(screen.queryByLabelText('Terminal')).toBeNull()
  })

  describe('as a page', () => {
    // A host that moves the panel between the drawer and the page as the
    // app does, and records each ask.
    let asked: boolean[] = []
    function Host({ start = false }: { start?: boolean }) {
      const [page, setPage] = useState(start)
      return <TerminalPanel page={page} onPlace={p => { asked.push(p); setPage(p) }} />
    }
    const section = () => document.querySelector('section.terminal-panel') as HTMLElement
    const selected = () => [...document.querySelectorAll('[role="tab"][aria-selected="true"]')].map(e => e.textContent)
    beforeEach(() => { asked = [] })

    async function twoShells() {
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledTimes(1))
      await act(async () => { mocks.answer(null) })
      await waitFor(() => expect(document.querySelectorAll('.terminal-tabpanes').length).toBe(1))
      fireEvent.click(screen.getByLabelText('New shell on this computer'))
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledTimes(2))
      await act(async () => { mocks.answer(null) })
      await waitFor(() => expect(document.querySelectorAll('.terminal-tabpanes').length).toBe(2))
      return [...document.querySelectorAll('.terminal-tabpanes .xterm')]
    }

    // One terminal in two places: the page has the drawer's tabs, the tab
    // chosen, the same views and the keyboard, and back as the drawer it is
    // the tab chosen on the page. Nothing is made anew.
    it('is the same terminal on the page and in the drawer, with the tab chosen', async () => {
      render(<Host />)
      const views = await twoShells()
      const tabs = () => [...document.querySelectorAll('.terminal-list-tab')] as HTMLElement[]
      fireEvent.click(tabs()[0]!)
      expect(tabs()[0]!.getAttribute('aria-selected')).toBe('true')
      expect(screen.queryByLabelText('Maximize')).toBeNull()

      fireEvent.click(screen.getByLabelText('Open as a page'))
      expect(asked).toEqual([true])
      expect(section().classList.contains('as-page')).toBe(true)
      expect(section().hidden).toBe(false)
      expect([...document.querySelectorAll('.terminal-tabpanes .xterm')]).toEqual(views)
      expect(tabs()[0]!.getAttribute('aria-selected')).toBe('true')
      await waitFor(() => expect(views[0]!.contains(document.activeElement)).toBe(true))
      expect(screen.queryByLabelText('Hide terminal')).toBeNull()

      fireEvent.click(tabs()[1]!)
      fireEvent.click(screen.getByLabelText('Show as a drawer'))
      expect(asked).toEqual([true, false])
      expect(section().classList.contains('as-page')).toBe(false)
      expect(section().hidden).toBe(false)
      expect(tabs()[1]!.getAttribute('aria-selected')).toBe('true')
      expect([...document.querySelectorAll('.terminal-tabpanes .xterm')]).toEqual(views)
      expect(mocks.openTerminal).toHaveBeenCalledTimes(2)
      expect(mocks.links.every(l => !l.closed)).toBe(true)
      expect(selected().length).toBeGreaterThan(0)
    })

    // Leaving the page another way (the sidebar) leaves the drawer as it
    // was before the page: closed stays closed, open stays open.
    it('leaves the drawer as it was when the page is left', async () => {
      const view = render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
      await act(async () => { mocks.answer(null) })
      await waitFor(() => expect(document.querySelector('.terminal-tabpanes .xterm')).not.toBeNull())
      fireEvent.click(screen.getByLabelText('Hide terminal'))
      expect(section().hidden).toBe(true)
      view.rerender(<TerminalPanel page />)
      expect(section().hidden).toBe(false)
      view.rerender(<TerminalPanel />)
      expect(section().hidden).toBe(true)

      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      expect(section().hidden).toBe(false)
      view.rerender(<TerminalPanel page />)
      view.rerender(<TerminalPanel />)
      expect(section().hidden).toBe(false)
      expect(section().classList.contains('as-page')).toBe(false)
    })

    // A double click on the bar changes place both ways, as Maximize and
    // Restore did; the sidebar's icon and Ctrl+` on the page show it as the
    // drawer.
    it('changes place on a double click on the bar, and on the icon from the page', async () => {
      render(<Host />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalled())
      fireEvent.doubleClick(document.querySelector('.terminal-panel-head')!)
      expect(asked).toEqual([true])
      fireEvent.doubleClick(document.querySelector('.terminal-panel-head')!)
      expect(asked).toEqual([true, false])
      expect(section().hidden).toBe(false)
      fireEvent.doubleClick(document.querySelector('.terminal-panel-head')!)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      expect(asked).toEqual([true, false, true, false])
      expect(section().classList.contains('as-page')).toBe(false)
      expect(section().hidden).toBe(false)
    })

    // The chat's button, with the terminal on the page, shows its tab there;
    // the drawer, closed before, stays closed after the page.
    it("shows a chat's piko tab on the page, leaving the drawer as it was", async () => {
      const view = render(<TerminalPanel page />)
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenCalledTimes(1))
      await act(async () => { mocks.answer(null) })
      act(() => { openPikoInTerminal({ session: 'e1', label: 'Fix the build' }) })
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith({ kind: 'piko', session: 'e1' }))
      await act(async () => { mocks.answer(null) })
      await waitFor(() => expect(screen.getAllByText('Fix the build').length).toBeGreaterThan(0))
      expect(section().classList.contains('as-page')).toBe(true)
      view.rerender(<TerminalPanel />)
      expect(section().hidden).toBe(true)
    })

    // Opened with no shell that opens by itself, the page says what can be
    // opened, with the list + has beside it.
    it("has the app's buttons at the two ends of its bar as the page, and none as the drawer", async () => {
      const ends = { lead: <button>First</button>, tail: <button>Last</button> }
      const { container, rerender } = render(<TerminalPanel page {...ends} />)
      const bar = container.querySelector<HTMLElement>('.terminal-panel-head')!
      const buttons = [...bar.querySelectorAll('button')]
      expect(buttons[0].textContent).toBe('First')
      expect(buttons.at(-1)!.textContent).toBe('Last')
      rerender(<TerminalPanel {...ends} />)
      expect(screen.queryByText('First')).toBeNull()
      expect(screen.queryByText('Last')).toBeNull()
    })

    it('lists what can be opened where no shell opens by itself', async () => {
      share({ authEnabled: false })
      vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
        const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
        const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
        if (url.pathname === '/api/terminal/libraries') return json({ libraries: [{ id: 'lab', label: 'Lab data', where: 'This computer', folder: '/data/lab' }], piko: true })
        if (url.pathname === '/api/user-libraries') return json({ libraries: [], available: true })
        if (url.pathname === '/api/user-libraries/pw/systems') return json({ usable: false, systems: [], error: null })
        return json({})
      }))
      mocks.checkTerminal.mockImplementationOnce(() => Promise.resolve('Shells on this computer are off here.'))
      render(<TerminalPanel page />)
      const list = await screen.findByRole('group', { name: 'Open a shell' })
      expect(within(list).getByText('Lab data')).toBeInTheDocument()
      expect(within(list).getByText("piko's list of chats on this computer")).toBeInTheDocument()
      fireEvent.click(within(list).getByText('Lab data'))
      await waitFor(() => expect(mocks.checkTerminal).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'library' })))
    })
  })

  describe('terminal theme', () => {
    const KEY = 'ade-terminal-settings'
    const panel = () => document.querySelector('section.terminal-panel')!
    beforeEach(() => { localStorage.removeItem(KEY); delete document.documentElement.dataset.theme })
    afterEach(() => { localStorage.removeItem(KEY); delete document.documentElement.dataset.theme })
    async function openSettings() {
      fireEvent.click(await screen.findByLabelText('Terminal actions'))
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Terminal settings' }))
      return screen.findByRole('dialog', { name: 'Terminal settings' })
    }

    it('follows the Studio by default, and a switch of the page in place', async () => {
      render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(panel().className).toContain('theme-light'))
      act(() => { document.documentElement.dataset.theme = 'dark' })
      await waitFor(() => expect(panel().className).toContain('theme-dark'))
      const dialog = await openSettings()
      expect(within(dialog).getByRole('button', { name: 'Match Studio' }).getAttribute('aria-pressed')).toBe('true')
    })

    // Settings are written whole, so someone who only changed the font size
    // has the old default, Dark, stored without having chosen it.
    it('reads a Dark stored before Match Studio as Match Studio, keeping the rest', async () => {
      localStorage.setItem(KEY, JSON.stringify({ theme: 'dark', fontSize: 17 }))
      render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(panel().className).toContain('theme-light'))
      const dialog = await openSettings()
      expect(within(dialog).getByRole('button', { name: 'Match Studio' }).getAttribute('aria-pressed')).toBe('true')
      expect((within(dialog).getByLabelText('Terminal font size') as HTMLInputElement).value).toBe('17')
    })

    it('keeps a stored Light under a dark Studio', async () => {
      document.documentElement.dataset.theme = 'dark'
      localStorage.setItem(KEY, JSON.stringify({ theme: 'light', fontSize: 14 }))
      render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(panel().className).toContain('theme-light'))
    })

    it('keeps a Dark chosen now, under a light Studio and after a reload', async () => {
      const view = render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      const dialog = await openSettings()
      fireEvent.click(within(dialog).getByRole('button', { name: 'Dark' }))
      await waitFor(() => expect(panel().className).toContain('theme-dark'))
      expect(JSON.parse(localStorage.getItem(KEY)!)).toMatchObject({ theme: 'dark', v: 2 })
      view.unmount()
      render(<TerminalPanel />)
      act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
      await waitFor(() => expect(panel().className).toContain('theme-dark'))
    })
  })
})
