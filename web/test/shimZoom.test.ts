import { readFileSync } from 'node:fs'
import { afterEach, describe, expect, it } from 'vitest'

// The window's zoom as the Linux and Windows shell's script keeps it
// (desktop/wails/shell/shim.js), with Wails' message channel faked and each
// Zoom call's answer sent when the test says.
type Held = { method: string; args: unknown[]; answer(result: number): void }

function loadShim(): Held[] {
  const held: Held[] = []
  Object.assign(window, { webkit: { messageHandlers: { external: { postMessage(s: string) {
    const m = JSON.parse(s.slice(1)) as { name: string; args: unknown[]; callbackID: string }
    held.push({
      method: m.name.replace('main.Bridge.', ''),
      args: m.args,
      answer(result: number) {
        (window as unknown as { wails: { Callback(j: string): void } }).wails.Callback(JSON.stringify({ callbackid: m.callbackID, result }))
      },
    })
  } } } } })
  const shim = readFileSync('../desktop/wails/shell/shim.js', 'utf8').replace('__STUDIO_SHELL_CONFIG__', '{"zoomKeys":true}')
  new Function(shim)()
  return held
}

const shell = () => (window as unknown as { __studioShell: { zoom(): number; setZoom(z: number): void } }).__studioShell
const settle = () => new Promise(r => setTimeout(r, 0))

afterEach(() => {
  for (const k of ['__studioShell', 'webkit', 'wails']) delete (window as unknown as Record<string, unknown>)[k]
})

describe('the zoom the shell script keeps', () => {
  it('takes the level the shell answers when the page loads', async () => {
    const held = loadShim()
    const load = held.find(h => h.method === 'Zoom')!
    expect(load.args).toEqual([''])
    load.answer(1.25)
    await settle()
    expect(shell().zoom()).toBe(1.25)
  })

  it('keeps the level the shell last said over an answer that comes after it', async () => {
    const held = loadShim()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '=', ctrlKey: true }))
    const [load, press] = held.filter(h => h.method === 'Zoom')
    expect(press.args).toEqual(['in'])
    // The shell applied a later change and said its level; the two calls'
    // own answers, older, come after it.
    shell().setZoom(1.25)
    press.answer(1.1)
    load.answer(1)
    await settle()
    expect(shell().zoom()).toBe(1.25)
  })
})
