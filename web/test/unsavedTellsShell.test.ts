import { afterEach, describe, expect, it } from 'vitest'
import { holdUnsaved } from '../src/unsaved'

// The app's window hears when the file editor starts and stops holding text
// not saved: a sign-out on Windows says so while it waits (desktop/wails,
// sessionend.go).
type W = { webkit?: unknown }

function withHandler(reply: (m: unknown) => Promise<unknown>) {
  const sent: unknown[] = []
  ;(window as unknown as W).webkit = { messageHandlers: { studioShell: { postMessage: (m: unknown) => { sent.push(m); return reply(m) } } } }
  return sent
}

afterEach(() => { delete (window as unknown as W).webkit })

describe('unsaved text and the app window', () => {
  it('tells the window when text is held and when it is let go', () => {
    const sent = withHandler(() => Promise.resolve(true))
    const release = holdUnsaved({ path: 'notes/a.md', ask: then => then() })
    release()
    expect(sent).toEqual([{ action: 'unsaved', held: true }, { action: 'unsaved', held: false }])
  })

  it('says nothing when an earlier hold is let go after a newer one', () => {
    const sent = withHandler(() => Promise.resolve(true))
    const first = holdUnsaved({ path: 'a.md', ask: then => then() })
    const second = holdUnsaved({ path: 'b.md', ask: then => then() })
    first()
    expect(sent).toEqual([{ action: 'unsaved', held: true }, { action: 'unsaved', held: true }])
    second()
    expect(sent.at(-1)).toEqual({ action: 'unsaved', held: false })
  })

  it('goes on where the window refuses the request or there is none', async () => {
    withHandler(() => Promise.reject(new Error('unknown request unsaved')))
    holdUnsaved({ path: 'a.md', ask: then => then() })()
    delete (window as unknown as W).webkit
    expect(() => holdUnsaved({ path: 'a.md', ask: then => then() })()).not.toThrow()
    await new Promise(r => setTimeout(r, 0))
  })
})
