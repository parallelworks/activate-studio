import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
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
