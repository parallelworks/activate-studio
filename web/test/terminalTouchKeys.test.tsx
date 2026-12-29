import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { TerminalConnection } from '../src/terminal/connection'

// A switch forwards its press as a PointerEvent, which jsdom does not have.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const mocks = vi.hoisted(() => {
  const writes: string[] = []
  const feeds: ((d: string) => void)[] = []
  return { writes, feeds, checkTerminal: vi.fn(async () => null as string | null) }
})
vi.mock('../src/terminal/socket', async importOriginal => {
  const real = await importOriginal<typeof import('../src/terminal/socket')>()
  return {
    ...real,
    checkTerminal: mocks.checkTerminal,
    openTerminal: () => ({
      onData: (h: (d: string) => void) => { mocks.feeds.push(h); return () => {} },
      write(d: string) { mocks.writes.push(d) },
      resize() {}, close() {},
      onState: () => () => {}, onExit: () => () => {},
    }),
  }
})

import { rowKeySequence, Terminal, type TermHandle } from '../src/terminal/Terminal'
import { TerminalPanel } from '../src/terminal/TerminalPanel'
import { share } from '../src/statusShare'

let coarse = true
beforeEach(() => {
  coarse = true
  mocks.writes.length = 0
  mocks.feeds.length = 0
  localStorage.removeItem('ade-terminal-keys')
  share({ authEnabled: false })
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('coarse') ? coarse : false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ libraries: [], available: true, usable: false, systems: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })))
})
afterEach(() => { cleanup(); share({ authEnabled: null }); vi.unstubAllGlobals(); vi.useRealTimers(); localStorage.removeItem('ade-terminal-keys') })

describe('what a key of the row sends', () => {
  it('sends the arrows as the keyboard does, in either cursor key mode, and with Ctrl', () => {
    expect(rowKeySequence('up', false, false)).toBe('\x1b[A')
    expect(rowKeySequence('left', false, true)).toBe('\x1bOD')
    expect(rowKeySequence('right', true, true)).toBe('\x1b[1;5C')
    expect(rowKeySequence('esc', false, false)).toBe('\x1b')
    expect(rowKeySequence('tab', true, false)).toBe('\t')
    expect(rowKeySequence('/', true, false)).toBe('\x1f')
    expect(rowKeySequence('~', true, false)).toBe('~')
    expect(rowKeySequence('|', false, false)).toBe('|')
  })

  // The program's own mode is read at each press: a program that set
  // application cursor keys (DECCKM, as vim and piko do) gets ESC O.
  it("follows the program's cursor key mode, and Ctrl applies to the next key typed", async () => {
    let h: TermHandle | null = null
    const writes: string[] = []
    let feed: (d: string) => void = () => {}
    const connection = {
      onData: (f: (d: string) => void) => { feed = f; return () => {} }, write: (d: string) => { writes.push(d) },
      resize() {}, onExit: () => () => {},
    } as unknown as TerminalConnection
    render(<Terminal connection={connection} termTheme="light" onHandle={x => { h = x }} />)
    act(() => { h!.press('up', false) })
    expect(writes.at(-1)).toBe('\x1b[A')
    act(() => { feed('\x1b[?1h') })
    await waitFor(() => { act(() => { h!.press('up', false) }); expect(writes.at(-1)).toBe('\x1bOA') })

    const textarea = document.querySelector('.xterm-helper-textarea') as HTMLTextAreaElement
    const type = (ch: string) => {
      fireEvent.keyDown(textarea, { key: ch, keyCode: ch.toUpperCase().charCodeAt(0) })
    }
    const used = vi.fn()
    act(() => { h!.setCtrl('once', used) })
    type('c')
    expect(writes.at(-1)).toBe('\x03')
    expect(used).toHaveBeenCalledTimes(1)
    type('c')
    expect(writes.at(-1)).toBe('c')
    act(() => { h!.setCtrl('lock') })
    type('a'); type('b')
    expect(writes.slice(-2)).toEqual(['\x01', '\x02'])
  })
})

describe('the row of keys', () => {
  async function openPanel() {
    const view = render(<TerminalPanel />)
    act(() => { window.dispatchEvent(new Event('ade:toggle-terminal')) })
    await waitFor(() => expect(document.querySelector('.terminal-tabpanes .xterm')).not.toBeNull())
    return view
  }

  it('shows on a touch screen only', async () => {
    coarse = false
    await openPanel()
    expect(screen.queryByRole('toolbar', { name: 'Keys' })).toBeNull()
    cleanup()
    coarse = true
    await openPanel()
    const row = screen.getByRole('toolbar', { name: 'Keys' })
    expect([...row.querySelectorAll('button')].map(b => b.textContent)).toEqual(['esc', 'tab', 'ctrl', '↑', '↓', '←', '→', '/', '~', '|', '-', ''])
  })

  // An iPad in a keyboard case says its pointer is fine and calls itself a
  // Mac: its keyboard may have no esc, and its screen is still touched.
  it('shows on an iPad with a keyboard case', async () => {
    coarse = false
    const own = (key: string, value: unknown) => Object.defineProperty(navigator, key, { value, configurable: true })
    own('platform', 'MacIntel'); own('maxTouchPoints', 5)
    try {
      await openPanel()
      expect(screen.getByRole('toolbar', { name: 'Keys' })).toBeInTheDocument()
    } finally {
      for (const key of ['platform', 'maxTouchPoints']) Reflect.deleteProperty(navigator, key)
    }
  })

  // A press keeps the terminal's focus (and so the on-screen keyboard), and
  // sends what the key sends.
  it("keeps the terminal's focus, and sends esc", async () => {
    await openPanel()
    const textarea = document.querySelector('.xterm-helper-textarea') as HTMLTextAreaElement
    textarea.focus()
    const esc = screen.getByRole('button', { name: 'Escape' })
    const kept = fireEvent.pointerDown(esc)
    expect(kept).toBe(false)
    fireEvent.pointerUp(esc)
    expect(mocks.writes.at(-1)).toBe('\x1b')
    expect(document.activeElement).toBe(textarea)
  })

  it('takes ctrl for the next key, locks it on a second press, and lets go on a third', async () => {
    await openPanel()
    const ctrl = () => screen.getByRole('button', { name: /^Control/ })
    fireEvent.pointerDown(ctrl())
    expect(ctrl().getAttribute('aria-pressed')).toBe('true')
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Up' }))
    fireEvent.pointerUp(screen.getByRole('button', { name: 'Up' }))
    expect(mocks.writes.at(-1)).toBe('\x1b[1;5A')
    expect(ctrl().getAttribute('aria-pressed')).toBe('false')

    fireEvent.pointerDown(ctrl())
    fireEvent.pointerDown(ctrl())
    expect(ctrl().getAttribute('aria-label')).toBe('Control, locked down')
    for (const k of ['Slash', 'Hyphen']) {
      fireEvent.pointerDown(screen.getByRole('button', { name: k }))
      fireEvent.pointerUp(screen.getByRole('button', { name: k }))
    }
    expect(mocks.writes.slice(-2)).toEqual(['\x1f', '\x1f'])
    fireEvent.pointerDown(ctrl())
    expect(ctrl().getAttribute('aria-pressed')).toBe('false')
  })

  it('repeats an arrow while it is held', async () => {
    await openPanel()
    vi.useFakeTimers({ toFake: ['setTimeout', 'setInterval', 'clearTimeout', 'clearInterval'] })
    const down = screen.getByRole('button', { name: 'Down' })
    const before = mocks.writes.length
    fireEvent.pointerDown(down)
    act(() => { vi.advanceTimersByTime(400 + 60 * 5) })
    fireEvent.pointerUp(down)
    const sent = mocks.writes.length - before
    expect(sent).toBeGreaterThanOrEqual(5)
    act(() => { vi.advanceTimersByTime(1000) })
    expect(mocks.writes.length - before).toBe(sent)
    expect(mocks.writes.slice(before).every(w => w === '\x1b[B')).toBe(true)
  })

  // ctrl is the row's: when the row goes, or another pane comes to the
  // front, the view it leaves lets go, or every letter typed there after
  // would be a control character with nothing on screen to say so.
  const typeIn = (textarea: Element, ch: string) => { fireEvent.keyDown(textarea, { key: ch, keyCode: ch.toUpperCase().charCodeAt(0) }) }
  const pressCtrl = () => { fireEvent.pointerDown(screen.getByRole('button', { name: /^Control/ })) }

  it('lets go of ctrl when the keys are put away, locked or for the next key', async () => {
    await openPanel()
    const textarea = document.querySelector('.terminal-tabpanes.active .xterm-helper-textarea')!
    pressCtrl(); pressCtrl()
    typeIn(textarea, 'a')
    expect(mocks.writes.at(-1)).toBe('\x01')
    fireEvent.click(screen.getByRole('button', { name: 'Put the keys away' }))
    typeIn(textarea, 'c')
    expect(mocks.writes.at(-1)).toBe('c')

    fireEvent.click(screen.getByLabelText('Terminal actions'))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Show the row of keys' }))
    pressCtrl()
    fireEvent.click(screen.getByRole('button', { name: 'Put the keys away' }))
    typeIn(textarea, 'c')
    expect(mocks.writes.at(-1)).toBe('c')
  })

  it('lets go of ctrl when a mouse or trackpad takes over and the row leaves', async () => {
    const listeners = new Set<() => void>()
    vi.stubGlobal('matchMedia', (q: string) => ({
      get matches() { return q.includes('coarse') ? coarse : false }, media: q,
      addEventListener: (_: string, f: () => void) => { if (q.includes('coarse')) listeners.add(f) },
      removeEventListener: (_: string, f: () => void) => { listeners.delete(f) }, addListener() {}, removeListener() {},
    }))
    await openPanel()
    const textarea = document.querySelector('.terminal-tabpanes.active .xterm-helper-textarea')!
    pressCtrl(); pressCtrl()
    coarse = false
    act(() => { listeners.forEach(f => f()) })
    expect(screen.queryByRole('toolbar', { name: 'Keys' })).toBeNull()
    typeIn(textarea, 'c')
    expect(mocks.writes.at(-1)).toBe('c')
  })

  it('lets go of ctrl on the pane left when another comes to the front, and takes it there', async () => {
    await openPanel()
    act(() => { screen.getByLabelText('Split terminal').click() })
    await waitFor(() => expect(document.querySelectorAll('.terminal-tabpanes.active .xterm')).toHaveLength(2))
    const [first, second] = [...document.querySelectorAll('.terminal-tabpanes.active .terminal-pane')]
    const textareaOf = (pane: Element) => pane.querySelector('.xterm-helper-textarea')!
    fireEvent.mouseDown(first)
    await waitFor(() => expect(first.classList.contains('active')).toBe(true))
    pressCtrl(); pressCtrl()
    fireEvent.mouseDown(second)
    await waitFor(() => expect(second.classList.contains('active')).toBe(true))
    typeIn(textareaOf(first), 'c')
    expect(mocks.writes.at(-1)).toBe('c')
    typeIn(textareaOf(second), 'c')
    expect(mocks.writes.at(-1)).toBe('\x03')
    expect(screen.getByRole('button', { name: /^Control/ }).getAttribute('aria-label')).toBe('Control, locked down')
  })

  // With a keyboard attached the row is put away, and stays away; the
  // actions menu brings it back.
  it('is put away, stays away, and comes back from the actions menu', async () => {
    const view = await openPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Put the keys away' }))
    expect(screen.queryByRole('toolbar', { name: 'Keys' })).toBeNull()
    view.unmount()
    await openPanel()
    expect(screen.queryByRole('toolbar', { name: 'Keys' })).toBeNull()
    fireEvent.click(screen.getByLabelText('Terminal actions'))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Show the row of keys' }))
    expect(within(document.body).getByRole('toolbar', { name: 'Keys' })).toBeInTheDocument()
  })
})

// On an upright iPad and a phone the row scrolls sideways; Put away stays
// at its right end on the row's background, with the keys going under it.
it('keeps Put away in sight at the right end of the row', () => {
  const css = readFileSync(path.join(__dirname, '../src/styles.css'), 'utf8')
  const rule = css.match(/^\.terminal-keys-away \{([^}]*)\}/m)?.[1] ?? ''
  expect(rule).toMatch(/position: sticky; right: 0;/)
  expect(rule).toMatch(/background: var\(--theme-panel-bg\)/)
  expect(rule).toMatch(/z-index: 1/)
})
