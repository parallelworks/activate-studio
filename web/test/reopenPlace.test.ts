import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@parallelworks/ui'
import { forgetHash, reopenPlaceOf, restoreLastHash, takeReopenPlace } from '../src/lastLocation'
import { reopenApp } from '../src/nativeShell'
import { buildOpenHash } from '../src/nav'

// The place after Reopen: the page gives the app's window where it is, and
// the window that opens again opens the Studio at #reopen=<place>&by=<person>
// (desktop/wails/reopenplace).

const at = (hash: string) => history.replaceState(null, '', location.pathname + hash)
const reopened = (place: string, by: string) => at(`#reopen=${encodeURIComponent(place)}&by=${encodeURIComponent(by)}`)
const settle = () => new Promise(r => setTimeout(r, 20))

beforeEach(() => {
  at('')
  forgetHash()
  localStorage.clear()
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  delete (window as { webkit?: unknown }).webkit
})

describe('Reopen from Updates', () => {
  it('gives the window the chat or library place the page shows, and no other', async () => {
    const sent: unknown[] = []
    ;(window as { webkit?: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async (m: unknown) => { sent.push(m); return true } } } }
    for (const hash of ['#chat=0b8f3c2e-5d1a', '#open=file:notes%2Fq4.md&lib=u-ada', '#view=settings:accounts', '#view=library']) {
      at(hash)
      expect(await reopenApp()).toBe(true)
    }
    expect(sent.map(m => (m as { place: string }).place)).toEqual(['#chat=0b8f3c2e-5d1a', '#open=file:notes%2Fq4.md&lib=u-ada', '', '#view=library'])
    expect(sent[0]).toEqual({ action: 'relaunch', place: '#chat=0b8f3c2e-5d1a', by: '' })
    expect(reopenPlaceOf(`#open=${'a'.repeat(2100)}`)).toBe('')
    expect(reopenPlaceOf('#open=file:a"b')).toBe('')
  })

  it("keeps a file whose name has ! * ' ( ), as the viewer gives it", () => {
    for (const name of ['report (1).pdf', "it's.md", 'notes/draft!*.md', 'é/@team.md']) {
      const hash = buildOpenHash({ kind: 'file', target: name, lib: 'u-ada' })
      expect(reopenPlaceOf(hash)).toBe(hash)
      const page = `#view=library?path=${encodeURIComponent(name)}`
      expect(reopenPlaceOf(page)).toBe(page)
    }
  })

  it('opens again at the library place it was at, as a refresh does', () => {
    localStorage.setItem('studio.person', 'u-ada')
    reopened('#open=file:notes%2Fq4.md&lib=u-ada', 'u-ada')
    takeReopenPlace()
    expect(location.hash).toBe('')
    restoreLastHash()
    expect(location.hash).toBe('#open=file:notes%2Fq4.md&lib=u-ada')
  })

  it('opens again at the chat it was at once the Studio says the person has it', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (u: string) => { asked.push(String(u)); return new Response('{}', { status: 200 }) }))
    const changes: string[] = []
    const on = () => changes.push(location.hash)
    window.addEventListener('hashchange', on)
    reopened('#chat=abc-123', '')
    takeReopenPlace()
    expect(location.hash).toBe('#view=chat')
    await settle()
    window.removeEventListener('hashchange', on)
    expect(asked).toEqual(['/api/chat/conversations/abc-123'])
    expect(location.hash).toBe('#chat=abc-123')
    expect(changes).toEqual(['#chat=abc-123'])
  })

  it('opens New chat, with nothing said, for a chat that is gone or not this person’s to see', async () => {
    const error = vi.spyOn(toast, 'error')
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'conversation not found' }), { status: 404 })))
    reopened('#chat=gone-1', '')
    takeReopenPlace()
    await settle()
    expect(location.hash).toBe('#view=chat')
    expect(error).not.toHaveBeenCalled()
  })

  it('puts nothing back for another person, or for a place no page gives', async () => {
    const fetched = vi.fn(async () => new Response('{}', { status: 200 }))
    vi.stubGlobal('fetch', fetched)
    localStorage.setItem('studio.person', 'u-bo')
    reopened('#chat=abc-123', 'u-ada')
    takeReopenPlace()
    expect(location.hash).toBe('')
    reopened('#open=file:notes.md', 'u-ada')
    takeReopenPlace()
    restoreLastHash()
    expect(location.hash).toBe('')
    localStorage.clear()
    reopened('#view=settings:accounts', '')
    takeReopenPlace()
    restoreLastHash()
    expect(location.hash).toBe('')
    at('#reopen=%E0%A4%A&by=')
    takeReopenPlace()
    expect(location.hash).toBe('')
    await settle()
    expect(fetched).not.toHaveBeenCalled()
  })
})
