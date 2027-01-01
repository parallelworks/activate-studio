import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { act, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SheetGrid } from '../src/components/SheetGrid'
import { followDevice, isTouchDevice, setTextSize, textSizeChoice } from '../src/textSize'

// index.html's boot script decides the text size and the device before the
// app does. It cannot import the app's code, so the two are run side by side.
const html = readFileSync(resolve(__dirname, '../index.html'), 'utf8')
const script = /<script id="theme-boot">([\s\S]*?)<\/script>/.exec(html)?.[1] ?? ''
const root = document.documentElement
const MAC = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15'
const WIN = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36'
const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Tablet) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36'

interface Device { platform: string; userAgent: string; maxTouchPoints: number; coarse: boolean }
const TOLD = ['platform', 'userAgent', 'maxTouchPoints'] as const
let change: (() => void) | undefined
function device(d: Device) {
  vi.stubGlobal('matchMedia', (q: string) => ({
    matches: q.includes('coarse') && d.coarse, media: q,
    addEventListener: (_: string, f: () => void) => { if (q.includes('coarse')) change = f }, removeEventListener() {},
  }))
  // On the object itself: jsdom has no maxTouchPoints to spy on.
  for (const k of TOLD) Object.defineProperty(navigator, k, { configurable: true, get: () => d[k] })
}
function boot() {
  root.removeAttribute('data-touch'); root.removeAttribute('data-text-size')
  new Function(script)()
  return { touch: root.hasAttribute('data-touch'), size: root.dataset.textSize }
}

beforeEach(() => localStorage.clear())
afterEach(() => {
  vi.unstubAllGlobals(); vi.restoreAllMocks()
  for (const k of TOLD) Reflect.deleteProperty(navigator, k)
  root.removeAttribute('data-touch'); root.removeAttribute('data-text-size'); root.removeAttribute('style')
})

describe('the device the first frame is drawn for', () => {
  it.each<[string, Device, boolean]>([
    ['an iPad', { platform: 'MacIntel', userAgent: MAC, maxTouchPoints: 5, coarse: true }, true],
    ['an iPad with a keyboard case or a mouse', { platform: 'MacIntel', userAgent: MAC, maxTouchPoints: 5, coarse: false }, true],
    ['an iPhone', { platform: 'iPhone', userAgent: 'iPhone', maxTouchPoints: 5, coarse: true }, true],
    ['an Android tablet with a mouse', { platform: 'Linux armv81', userAgent: ANDROID, maxTouchPoints: 5, coarse: false }, true],
    ['a Windows tablet without its keyboard', { platform: 'Win32', userAgent: WIN, maxTouchPoints: 10, coarse: true }, true],
    ['a Windows touch laptop used with a mouse', { platform: 'Win32', userAgent: WIN, maxTouchPoints: 10, coarse: false }, false],
    ['a Mac', { platform: 'MacIntel', userAgent: MAC, maxTouchPoints: 0, coarse: false }, false],
  ])('%s', (_name, d, touch) => {
    device(d)
    expect(boot().touch).toBe(touch)
    expect(isTouchDevice()).toBe(touch)
  })

  it('is followed as the keyboard comes off', () => {
    const d = { platform: 'Win32', userAgent: WIN, maxTouchPoints: 10, coarse: false }
    device(d)
    const stop = followDevice()
    expect(root.hasAttribute('data-touch')).toBe(false)
    d.coarse = true
    change?.()
    expect(root.hasAttribute('data-touch')).toBe(true)
    stop()
  })
})

describe('the text size', () => {
  it('is in the first frame as this browser chose it, and Standard for no choice or one it does not know', () => {
    for (const s of ['small', 'large', 'larger'] as const) {
      setTextSize(s)
      expect(root.dataset.textSize).toBe(s)
      expect(boot().size).toBe(s)
      expect(textSizeChoice()).toBe(s)
    }
    setTextSize('standard')
    expect(localStorage.getItem('ade-text-size')).toBeNull()
    expect(boot().size).toBe('standard')
    localStorage.setItem('ade-text-size', 'huge')
    expect(boot().size).toBe('standard')
    expect(textSizeChoice()).toBe('standard')
  })

  it('is Standard where storage cannot be read, and still applies to the page', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked') })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked') })
    expect(boot().size).toBe('standard')
    setTextSize('large')
    expect(root.dataset.textSize).toBe('large')
  })

  it('follows a choice made in another tab', () => {
    const stop = followDevice()
    localStorage.setItem('ade-text-size', 'larger')
    window.dispatchEvent(new StorageEvent('storage', { key: 'ade-text-size' }))
    expect(root.dataset.textSize).toBe('larger')
    stop()
  })
})

describe('a spreadsheet', () => {
  it('grows its columns and rows with the text, and at 12 pixels is as the file says', async () => {
    const data = { name: 'S', rows: 1, cols: 1, totalRows: 1, totalCols: 1, colWidths: [120], cells: [{ r: 0, c: [[0, 'Lift']] }] } as Parameters<typeof SheetGrid>[0]['data']
    render(<SheetGrid data={data} label="Sheet" />)
    const cell = () => [...document.querySelectorAll('.sg-cell')].find(e => e.textContent === 'Lift')
    expect(cell()).toHaveStyle({ width: '120px' })
    root.style.setProperty('--t-dense-sm', '0.875rem')
    await act(async () => { setTextSize('larger'); await Promise.resolve() })
    expect(cell()).toHaveStyle({ width: '140px' })
  })
})
