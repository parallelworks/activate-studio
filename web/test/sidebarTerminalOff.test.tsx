import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { END_SHELLS_EVENT, setRunningShells } from '../src/terminal/socket'
import { SidebarSwitches } from '../src/views/SetupWizard'

// A switch forwards its press to its hidden input as a PointerEvent, which
// jsdom does not have.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

let ended = 0
const onEnd = () => { ended++ }
beforeEach(() => {
  ended = 0
  window.addEventListener(END_SHELLS_EVENT, onEnd)
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
})
afterEach(() => {
  cleanup()
  setRunningShells(0)
  window.removeEventListener(END_SHELLS_EVENT, onEnd)
  vi.unstubAllGlobals()
})

const terminalSwitch = () => screen.getByRole('switch', { name: 'Terminal' })
const checked = (el: HTMLElement) => el.getAttribute('aria-checked') === 'true'

// The terminal switched off with shells running asks first, as closing the
// terminal does; no leaves it on, yes ends them and switches it off.
it('asks before switching the terminal off over running shells', () => {
  setRunningShells(2)
  const onChange = vi.fn()
  render(<SidebarSwitches value={undefined} platform onChange={onChange} />)
  fireEvent.click(terminalSwitch())
  const ask = screen.getByRole('alertdialog', { name: 'Switch the terminal off' })
  expect(ask.textContent).toContain('2 shells still running in the terminal. Switch it off and end them?')
  expect(onChange).not.toHaveBeenCalled()

  fireEvent.click(within(ask).getByRole('button', { name: 'Keep it on' }))
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect(checked(terminalSwitch())).toBe(true)
  expect(onChange).not.toHaveBeenCalled()
  expect(ended).toBe(0)

  fireEvent.click(terminalSwitch())
  fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Switch off and end' }))
  expect(ended).toBe(1)
  expect(onChange).toHaveBeenCalledTimes(1)
  expect(onChange.mock.calls[0][0]).not.toContain('terminal')
  expect(checked(terminalSwitch())).toBe(false)
})

it('switches the terminal off at once with no shell running, and any other page', () => {
  const onChange = vi.fn()
  render(<SidebarSwitches value={undefined} platform onChange={onChange} />)
  fireEvent.click(terminalSwitch())
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect(onChange.mock.calls[0][0]).not.toContain('terminal')

  setRunningShells(1)
  fireEvent.click(screen.getByRole('switch', { name: 'Search' }))
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect(onChange).toHaveBeenCalledTimes(2)
  expect(ended).toBe(0)
})
