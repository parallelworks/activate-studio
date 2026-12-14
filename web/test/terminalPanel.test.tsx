import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The panel's target check is held open by the test, so it can be answered
// after the panel has been closed.
const mocks = vi.hoisted(() => {
  let answer: (why: string | null) => void = () => {}
  const checkTerminal = vi.fn(() => new Promise<string | null>(resolve => { answer = resolve }))
  const openTerminal = vi.fn()
  return { checkTerminal, openTerminal, answer: (why: string | null) => answer(why) }
})

vi.mock('../src/terminal/socket', async importOriginal => {
  const real = await importOriginal<typeof import('../src/terminal/socket')>()
  const link = () => ({
    onData: () => () => {},
    write() {},
    resize() {},
    close() {},
    onState: () => () => {},
    onExit: () => () => {},
  })
  return {
    ...real,
    checkTerminal: mocks.checkTerminal,
    openTerminal: (...args: Parameters<typeof real.openTerminal>) => {
      mocks.openTerminal(...args)
      return link() as unknown as ReturnType<typeof real.openTerminal>
    },
  }
})

import { TerminalPanel } from '../src/terminal/TerminalPanel'
import { share } from '../src/statusShare'

describe('TerminalPanel', () => {
  beforeEach(() => {
    mocks.checkTerminal.mockClear()
    mocks.openTerminal.mockClear()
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
  function stubTargets(pwUsable: boolean) {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
      if (url.pathname === '/api/user-libraries') return json({ libraries: [], available: true })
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
})
