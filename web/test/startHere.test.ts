import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// The desktop window's script for a Restart, or a port move, that takes a
// while (desktop/wails/shell/starthere.js): it shows the window's start
// page, unless the page holds text not saved, or cannot say whether it does.
// `hash` is the place a move asked for ('' for a Restart).
const source = readFileSync('../desktop/wails/shell/starthere.js', 'utf8')
  .replace('__STUDIO_START__', JSON.stringify('http://127.0.0.1:1/__shell/'))

function run(win: Record<string, unknown>, hash = '') {
  const went: string[] = []
  const location = { hash: '#view=library', replace: (u: string) => { went.push(u) } }
  new Function('window', 'location', source.replace('__STUDIO_HASH__', JSON.stringify(hash)))(win, location)
  return went
}

describe('starthere.js', () => {
  it('shows the start page, keeping the place, where nothing is unsaved', () => {
    expect(run({ __studioUnsaved: () => false, __studioShell: {} })).toEqual(['http://127.0.0.1:1/__shell/#view=library'])
  })
  it('leaves a page with unsaved text where it is', () => {
    expect(run({ __studioUnsaved: () => true, __studioShell: {} })).toEqual([])
    expect(run({ __studioUnsaved: () => true, __studioShell: {} }, '#view=settings')).toEqual([])
  })
  // The start page opens the Studio at its own hash once the server
  // answers, and the shell opens the place the move asked for: both must
  // be that place, or the window can end on the old one.
  it('during a port move, keeps the place the move asked for', () => {
    expect(run({ __studioUnsaved: () => false, __studioShell: {} }, '#view=settings')).toEqual(['http://127.0.0.1:1/__shell/#view=settings'])
  })
  it('leaves an older page, which cannot say, where it is', () => {
    expect(run({ __studioShell: {} })).toEqual([])
  })
})
