import { act, cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Terminal } from '../src/terminal/Terminal'
import type { TerminalConnection } from '../src/terminal/connection'

// A connection the test drives: what the program writes goes in through
// feed, and what the view sends the program is kept in sent.
function fakeConnection() {
  let onData: (d: string | ArrayBuffer) => void = () => {}
  const sent: string[] = []
  const connection = {
    onData: (h: (d: string | ArrayBuffer) => void) => { onData = h; return () => {} },
    write: (d: string) => { sent.push(d) },
    resize() {},
    close() {},
    onState: () => () => {},
    onExit: () => () => {},
  } as unknown as TerminalConnection
  return { connection, sent, feed: (d: string) => act(() => { onData(d) }) }
}

const DARK_REPORT = '\x1b[?997;1n'
const LIGHT_REPORT = '\x1b[?997;2n'

describe('Terminal theme switches', () => {
  beforeEach(() => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  // piko sets mode 2031 to hear of a switch between dark and light, and asks
  // for the colors again when it does; xterm.js itself has no such mode.
  it('tells a program that asked (mode 2031) of a switch, after the colors changed', async () => {
    const { connection, sent, feed } = fakeConnection()
    const view = render(<Terminal connection={connection} termTheme="dark" />)
    await feed('\x1b[?2031h')
    await waitFor(() => expect(sent).toEqual([]))
    // xterm parses what it is given on its own schedule.
    await new Promise(r => setTimeout(r, 50))
    view.rerender(<Terminal connection={connection} termTheme="light" />)
    await waitFor(() => expect(sent).toContain(LIGHT_REPORT))
    view.rerender(<Terminal connection={connection} termTheme="dark" />)
    await waitFor(() => expect(sent).toContain(DARK_REPORT))
    // The same look again says nothing.
    sent.length = 0
    view.rerender(<Terminal connection={connection} termTheme="dark" />)
    await new Promise(r => setTimeout(r, 50))
    expect(sent).toEqual([])
  })

  it('says nothing to a program that did not ask, or stopped asking', async () => {
    const { connection, sent, feed } = fakeConnection()
    const view = render(<Terminal connection={connection} termTheme="dark" />)
    view.rerender(<Terminal connection={connection} termTheme="light" />)
    await new Promise(r => setTimeout(r, 50))
    expect(sent.filter(s => s.includes('997'))).toEqual([])
    await feed('\x1b[?2031h')
    await new Promise(r => setTimeout(r, 50))
    await feed('\x1b[?2031l')
    await new Promise(r => setTimeout(r, 50))
    view.rerender(<Terminal connection={connection} termTheme="dark" />)
    await new Promise(r => setTimeout(r, 50))
    expect(sent.filter(s => s.includes('997'))).toEqual([])
    // A full reset turns the mode off too.
    await feed('\x1b[?2031h\x1bc')
    await new Promise(r => setTimeout(r, 50))
    view.rerender(<Terminal connection={connection} termTheme="light" />)
    await new Promise(r => setTimeout(r, 50))
    expect(sent.filter(s => s.includes('997'))).toEqual([])
  })

  it('answers which look it is (CSI ? 996 n) and whether the mode is on (DECRQM)', async () => {
    const { connection, sent, feed } = fakeConnection()
    render(<Terminal connection={connection} termTheme="light" />)
    await feed('\x1b[?996n')
    await waitFor(() => expect(sent).toContain(LIGHT_REPORT))
    await feed('\x1b[?2031$p')
    await waitFor(() => expect(sent).toContain('\x1b[?2031;2$y'))
    await feed('\x1b[?2031h\x1b[?2031$p')
    await waitFor(() => expect(sent).toContain('\x1b[?2031;1$y'))
  })

  // A report no question asked for goes as a notice, which the server drops
  // where the shell itself is in front (a program that set the mode was
  // killed); the answers to questions are typed, as the program waits for them.
  it('sends a switch as a notice where the connection takes one, and answers as typed input', async () => {
    const { connection, sent, feed } = fakeConnection()
    const notices: string[] = []
    const withNotice = { ...connection, notify: (d: string) => { notices.push(d) } } as TerminalConnection
    const view = render(<Terminal connection={withNotice} termTheme="dark" />)
    await feed('\x1b[?2031h')
    await new Promise(r => setTimeout(r, 50))
    view.rerender(<Terminal connection={withNotice} termTheme="light" />)
    await waitFor(() => expect(notices).toEqual([LIGHT_REPORT]))
    expect(sent.filter(s => s.includes('997'))).toEqual([])
    await feed('\x1b[?996n')
    await waitFor(() => expect(sent).toContain(LIGHT_REPORT))
    expect(notices).toEqual([LIGHT_REPORT])
  })

  // What the rows leave at the foot of the view is the terminal's own
  // background, not xterm's black viewport.
  it("gives what is behind the rows the look's background", () => {
    const { connection } = fakeConnection()
    const view = render(<Terminal connection={connection} termTheme="light" />)
    const host = () => view.container.querySelector<HTMLElement>('.terminal-host')!
    expect(host().style.background).toBe('rgb(251, 251, 250)')
    view.rerender(<Terminal connection={connection} termTheme="dark" />)
    expect(host().style.background).toBe('rgb(22, 24, 29)')
  })

  // xterm answers OSC 11 from its palette: what piko reads its band from.
  it('answers a color question from the palette of the look in force', async () => {
    const { connection, sent, feed } = fakeConnection()
    const view = render(<Terminal connection={connection} termTheme="dark" />)
    await feed('\x1b]11;?\x1b\\')
    await waitFor(() => expect(sent.join('')).toContain('\x1b]11;rgb:1616/1818/1d1d'))
    view.rerender(<Terminal connection={connection} termTheme="light" />)
    await feed('\x1b]11;?\x1b\\')
    await waitFor(() => expect(sent.join('')).toContain('\x1b]11;rgb:fbfb/fbfb/fafa'))
  })
})
