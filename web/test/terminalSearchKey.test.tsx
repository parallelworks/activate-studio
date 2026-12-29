import { cleanup, fireEvent, render } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { Terminal as XTerm } from '@xterm/xterm'
import { Terminal } from '../src/terminal/Terminal'
import type { TerminalConnection } from '../src/terminal/connection'

// Search opens on the window's own keydown (App.tsx), so a key the terminal
// keeps from the window does not open it. While you type in the terminal
// Ctrl+K and a Mac's ⌘K are the terminal's.
const MAC = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15'
const LINUX = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15'
let writes: string[]
let reached: ReturnType<typeof vi.fn>
beforeEach(() => {
  writes = []
  reached = vi.fn()
  window.addEventListener('keydown', reached as unknown as EventListener)
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => { window.removeEventListener('keydown', reached as unknown as EventListener); cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

function shell(userAgent: string) {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(userAgent)
  const connection = { onData: () => () => {}, write: (d: string) => { writes.push(d) }, resize() {}, onExit: () => () => {} } as unknown as TerminalConnection
  render(<Terminal connection={connection} termTheme="light" />)
  return document.querySelector('.xterm-helper-textarea') as HTMLTextAreaElement
}

it('clears the screen with ⌘K on a Mac, with Search left shut and nothing sent to the shell', () => {
  const clear = vi.spyOn(XTerm.prototype, 'clear')
  fireEvent.keyDown(shell(MAC), { key: 'k', keyCode: 75, metaKey: true })
  expect(clear).toHaveBeenCalledTimes(1)
  expect(reached).not.toHaveBeenCalled()
  expect(writes).toEqual([])
})

it.each([['a Mac', MAC], ['Linux', LINUX]])('gives Ctrl+K to the shell on %s, where it cuts to the end of the line', (_, ua) => {
  fireEvent.keyDown(shell(ua), { key: 'k', keyCode: 75, ctrlKey: true })
  expect(writes).toEqual(['\x0b'])
  expect(reached).not.toHaveBeenCalled()
})
