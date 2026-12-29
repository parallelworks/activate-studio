import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { TerminalConnection } from '../src/terminal/connection'

// The fit addon, standing in for xterm's measure: each fit takes the rows
// the cell gives, and proposeDimensions the rows the cell gives now. xterm
// measures its cell after a resize: growTo is the cell it then finds.
const fit = vi.hoisted(() => ({ calls: 0, rows: [] as number[], cell: 19, growTo: 0, room: 279 }))
vi.mock('@xterm/addon-fit', () => ({
  FitAddon: class {
    term: { resize(c: number, r: number): void } | null = null
    activate(t: { resize(c: number, r: number): void }) { this.term = t }
    dispose() {}
    proposeDimensions() { return { cols: 80, rows: Math.floor(fit.room / fit.cell) } }
    fit() {
      fit.calls++
      const rows = Math.floor(fit.room / fit.cell)
      fit.rows.push(rows)
      this.term?.resize(80, rows)
      if (fit.growTo) { fit.cell = fit.growTo; fit.growTo = 0 }
    }
  },
}))

import { Terminal } from '../src/terminal/Terminal'

let size = { w: 600, h: 279 }
let observed: (() => void) | null = null
beforeEach(() => {
  fit.calls = 0; fit.rows = []; fit.cell = 19; fit.growTo = 0
  size = { w: 600, h: 279 }
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { constructor(cb: () => void) { observed = cb } observe() {} unobserve() {} disconnect() {} })
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) { return this.classList.contains('terminal-host') ? size.w : 0 })
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockImplementation(function (this: HTMLElement) { return this.classList.contains('terminal-host') ? size.h : 0 })
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb: FrameRequestCallback) => { cb(0); return 0 })
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); observed = null })

function connection(sizes: [number, number][]) {
  return {
    onData: () => () => {}, write() {}, onExit: () => () => {},
    resize(c: number, r: number) { sizes.push([c, r]) },
  } as unknown as TerminalConnection
}

// The first view after a start measures its cell before the font has
// loaded; xterm measures again after a resize (a split), and the cell has
// grown: 14 rows of 20 px in room for 13. The view fits again to the new
// cell, so its last row is not cut.
it('fits again when the cell grew after a fit', () => {
  const sizes: [number, number][] = []
  render(<Terminal connection={connection(sizes)} termTheme="light" />)
  expect(new Set(fit.rows)).toEqual(new Set([14]))
  size = { w: 300, h: 279 }
  fit.growTo = 20
  act(() => { observed?.() })
  // Without the second fit the view kept 14 rows that no longer fit.
  expect(fit.rows.at(-1)).toBe(13)
  expect(sizes.at(-1)).toEqual([80, 13])
})

// Hidden, the view has no size: it is not fitted, and the shell keeps the
// size it had, not one for a view of nothing.
it('keeps its size while its host has none', () => {
  const sizes: [number, number][] = []
  render(<Terminal connection={connection(sizes)} termTheme="light" />)
  const before = fit.calls
  const said = sizes.length
  size = { w: 0, h: 0 }
  act(() => { observed?.() })
  expect(fit.calls).toBe(before)
  expect(sizes.length).toBe(said)
  size = { w: 600, h: 279 }
  act(() => { observed?.() })
  expect(fit.calls).toBeGreaterThan(before)
})
