import { cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { TerminalConnection } from '../src/terminal/connection'

// The WebGL addon, recorded: what it was made with.
const made = vi.hoisted(() => ({ args: [] as unknown[][] }))
vi.mock('@xterm/addon-webgl', () => ({
  WebglAddon: class {
    constructor(...args: unknown[]) { made.args.push(args) }
    activate() {}
    dispose() {}
    onContextLoss() { return { dispose() {} } }
  },
}))

import { Terminal } from '../src/terminal/Terminal'

beforeEach(() => {
  made.args = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('WebGL2RenderingContext', class {})
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(((kind: string) =>
    kind === 'webgl2' ? ({} as RenderingContext) : null) as typeof HTMLCanvasElement.prototype.getContext)
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

// WebKit (the Linux app) shows a WebGL frame whose buffer is swapped only
// when the next frame starts: the last frame drawn stayed unseen, after a
// switch of theme, after output with no key, in a pane without focus.
// Kept between frames, the drawing buffer is shown as drawn.
it('draws with WebGL keeping its drawing buffer', () => {
  const connection = {
    onData: () => () => {}, write() {}, resize() {}, onExit: () => () => {},
  } as unknown as TerminalConnection
  render(<Terminal connection={connection} termTheme="light" />)
  expect(made.args).toEqual([[true]])
})
