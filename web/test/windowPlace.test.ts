import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const who = vi.hoisted(() => ({ person: undefined as string | undefined }))
vi.mock('../src/keptByPerson', () => ({ pagePerson: () => who.person, recordedPerson: () => who.person ?? null }))

import { forgetWindowPlace, tellWindowPlace, tellWindowPlaceChanges } from '../src/windowPlace'

const WINDOWS = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0'
const LINUX = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko)'
const told = vi.fn(async (_m: unknown) => true)
const places = () => told.mock.calls.map(c => c[0] as { action: string; place: string; by: string }).filter(m => m.action === 'place').map(m => [m.place, m.by])
const go = (hash: string) => history.pushState(null, '', location.pathname + hash)

function inWindow(ua: string, handler = true) {
  vi.stubGlobal('navigator', { ...navigator, userAgent: ua })
  Object.assign(window, { webkit: handler ? { messageHandlers: { studioShell: { postMessage: told } } } : undefined })
}

beforeEach(() => { who.person = undefined; history.replaceState(null, '', location.pathname) })
afterEach(() => { vi.unstubAllGlobals(); told.mockClear(); delete (window as { webkit?: unknown }).webkit })

// An update on Windows reopens the window with no word from the page, so
// the page tells the window where it is as it moves, and the window opens
// again there (desktop/wails, reopenplace.BeforeSwap).
describe('the place the page tells the app\'s window on Windows', () => {
  it('clears what the window held as the page loads, and tells nothing before it knows who for', () => {
    inWindow(WINDOWS)
    tellWindowPlaceChanges()
    go('#chat=abc')
    expect(places()).toEqual([['', '']])
  })

  it('follows each move, by its hash and by pushState and replaceState, once each', () => {
    inWindow(WINDOWS)
    tellWindowPlaceChanges()
    go('#chat=abc')
    who.person = 'ada'
    tellWindowPlace()
    go('#view=library')
    history.replaceState(null, '', location.pathname + '#view=library')
    location.hash = '#open=file:notes%2Fq4.md'
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    go('#view=settings:general')
    expect(places()).toEqual([['', ''], ['#chat=abc', 'ada'], ['#view=library', 'ada'], ['#open=file:notes%2Fq4.md', 'ada'], ['', 'ada']])
  })

  it('tells another person\'s place as theirs once the page loads again for them, and none after a sign-out', () => {
    inWindow(WINDOWS)
    who.person = 'ada'
    tellWindowPlaceChanges()
    go('#chat=abc')
    forgetWindowPlace()
    // The page loads again for the next person.
    who.person = 'bo'
    tellWindowPlaceChanges()
    tellWindowPlace()
    expect(places()).toEqual([['', ''], ['#chat=abc', 'ada'], ['', ''], ['', ''], ['#chat=abc', 'bo']])
  })

  it('tells nothing outside Windows or outside the app\'s window', () => {
    inWindow(LINUX)
    who.person = 'ada'
    tellWindowPlaceChanges()
    go('#chat=abc')
    expect(told).not.toHaveBeenCalled()
    inWindow(WINDOWS, false)
    go('#chat=def')
    expect(told).not.toHaveBeenCalled()
  })
})

describe('the shell\'s bridge', () => {
  it('hands the page\'s place to KeepPlace', async () => {
    const calls: { name: string; args: unknown[] }[] = []
    Object.assign(window, { webkit: { messageHandlers: { external: { postMessage(s: string) {
      const m = JSON.parse(s.slice(1)) as { name: string; args: unknown[]; callbackID: string }
      calls.push({ name: m.name.replace('main.Bridge.', ''), args: m.args })
      queueMicrotask(() => (window as unknown as { wails: { Callback(j: string): void } }).wails.Callback(JSON.stringify({ callbackid: m.callbackID, result: true })))
    } } } } })
    HTMLCanvasElement.prototype.getContext = (() => null) as never
    const shim = readFileSync('../desktop/wails/shell/shim.js', 'utf8').replace('__STUDIO_SHELL_CONFIG__', '{}')
    new Function(shim)()
    const h = (window as unknown as { webkit: { messageHandlers: { studioShell: { postMessage(m: unknown): Promise<unknown> } } } }).webkit.messageHandlers.studioShell
    await expect(h.postMessage({ action: 'place', place: '#chat=abc', by: 'ada' })).resolves.toBe(true)
    expect(calls).toContainEqual({ name: 'KeepPlace', args: ['#chat=abc', 'ada'] })
  })
})
