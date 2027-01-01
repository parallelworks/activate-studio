import { act, cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads, and the chat
// page asks the window's size.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})

import { load, own, stored, studio, type, type Who } from './personPage'

const DAY = 24 * 60 * 60_000
const GROUPS = 'studio.code.agentsSessionGroups:studio'

/** Another tab of the browser said who is signed in now. */
function anotherTab(person: string) {
  const before = stored('studio.person')
  own().setItem.call(localStorage, 'studio.person', person)
  window.dispatchEvent(new StorageEvent('storage', { key: 'studio.person', oldValue: before, newValue: person, storageArea: localStorage }))
}

/** The loaded page's own copy of the module, its reload watched. */
async function watched() {
  const kept = await import('../src/keptByPerson')
  const reload = vi.fn()
  kept.page.reload = reload
  return { kept, reload }
}

/** The configuration read again, as the page does, now for `who`. */
async function readAgain(who: Who) {
  studio(who)
  const { reloadAppConfig } = await import('../src/config')
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 100)) })
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); sessionStorage.clear(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

describe('a tab left open as one person', () => {
  it('while another signs in in another tab: it loads again, and what it writes until then stays the first one\'s', async () => {
    const box = await load({ as: 'bob' })
    const { reload } = await watched()
    await type(box, 'bob before')
    // The Studio now answers this page as dan.
    studio({ as: 'dan' })
    anotherTab('id-dan')
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
    // Typed before the reload takes the page, and written again as the box goes.
    await type(box, 'bob before, and after')
    cleanup()
    expect(stored('aiChatDraft:new')).toBeNull()
    expect(stored('studio.person:id-dan:aiChatDraft:new')).toBeNull()
    expect(stored('studio.person:id-bob:aiChatDraft:new')).toContain('bob before, and after')
    expect((await load({ as: 'dan' })).value).toBe('')
    expect((await load({ as: 'bob' })).value).toBe('bob before, and after')
  })

  it('while another signs in in another tab with text in the Library not saved: it loads again only once that is saved or discarded', async () => {
    await load({ as: 'bob' })
    const { reload } = await watched()
    const { holdUnsaved } = await import('../src/unsaved')
    const asks = vi.fn()
    const release = holdUnsaved({ path: 'notes/plan.md', ask: asks })
    studio({ as: 'dan' })
    anotherTab('id-dan')
    await new Promise(r => setTimeout(r, 300))
    expect(reload).not.toHaveBeenCalled()
    // Nobody pressed anything here, so nothing asks.
    expect(asks).not.toHaveBeenCalled()
    release()
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
  })

  it('while another tab signs out: it loads again', async () => {
    await load({ as: 'bob' })
    const { reload } = await watched()
    studio('visitor')
    anotherTab('')
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
  })

  it('beside a page of another Studio at the same address, that answers differently: neither loads again', async () => {
    // One Studio with sign-in, bob's page, and one of one person.
    await load({ as: 'bob' })
    const withSignIn = await watched()
    const asked = (vi.mocked(fetch).mock.calls as unknown[][]).length
    anotherTab('')
    anotherTab('')
    await new Promise(r => setTimeout(r, 100))
    expect(withSignIn.reload).not.toHaveBeenCalled()
    const configReads = (vi.mocked(fetch).mock.calls as unknown[][]).slice(asked).filter(c => String(c[0]).includes('/api/config'))
    expect(configReads).toHaveLength(1)

    await load('single')
    const ofOne = await watched()
    anotherTab('id-bob')
    await new Promise(r => setTimeout(r, 100))
    expect(ofOne.reload).not.toHaveBeenCalled()
    expect(withSignIn.reload).not.toHaveBeenCalled()
  })

  it('where the Studio does not answer as another tab records someone else: it stays as it is', async () => {
    await load({ as: 'bob' })
    const { reload } = await watched()
    studio('unanswered')
    anotherTab('id-dan')
    await new Promise(r => setTimeout(r, 100))
    expect(reload).not.toHaveBeenCalled()
  })

  it('while the same person is signed in again (renewed): it goes on, not loaded again', async () => {
    await load({ as: 'bob' })
    const { reload } = await watched()
    anotherTab('id-bob')
    await readAgain({ as: 'bob' })
    expect(reload).not.toHaveBeenCalled()
  })

  it('whose sign-in ended while it was open: it goes on, and what is typed there stays the person\'s, never no one\'s', async () => {
    const box = await load({ as: 'bob' })
    const { reload } = await watched()
    await readAgain('visitor')
    expect(reload).not.toHaveBeenCalled()
    await type(box, 'typed after it ended')
    expect(stored('aiChatDraft:new')).toBeNull()
    expect(stored('studio.person:id-bob:aiChatDraft:new')).toContain('typed after it ended')
  })

  it('that reads the configuration again as someone else signed in: it loads again', async () => {
    await load({ as: 'bob' })
    const { reload } = await watched()
    await readAgain({ as: 'dan' })
    expect(reload).toHaveBeenCalledTimes(1)
  })
})

describe('the same person in two tabs', () => {
  it('each hears of what the other keeps, as before', async () => {
    await load({ as: 'bob' })
    const heard: (string | null)[] = []
    const on = (e: StorageEvent) => heard.push(e.key)
    window.addEventListener('storage', on)
    window.dispatchEvent(new StorageEvent('storage', { key: `studio.person:id-bob:${GROUPS}`, oldValue: null, newValue: '[]', storageArea: localStorage }))
    window.removeEventListener('storage', on)
    expect(heard).toContain(GROUPS)
  })
})

describe("the Code page's session groups", () => {
  it('are the person\'s own', async () => {
    await load({ as: 'bob' })
    localStorage.setItem(GROUPS, JSON.stringify([{ id: 'g1', name: "bob's group" }]))
    await load({ as: 'dan' })
    expect(localStorage.getItem(GROUPS)).toBeNull()
    await load({ as: 'bob' })
    expect(localStorage.getItem(GROUPS)).toContain("bob's group")
  })

  it('on a Studio of one are where they were', async () => {
    own().setItem.call(localStorage, GROUPS, '[{"id":"g1","name":"mine"}]')
    await load('single')
    expect(localStorage.getItem(GROUPS)).toContain('mine')
    expect(stored(GROUPS)).toContain('mine')
  })
})

describe('the messages held on their way to piko', () => {
  const HELD = 'studio.pwcode.held'
  const entry = JSON.stringify([{ sendId: 'n-1', chat: 'c1', machine: 'studio', session: 's1', text: 'held words', pictures: 0, at: Date.now() - 1000, landed: false, page: 'gone-page', beat: 0 }])

  it('kept by a page of the version before, go to the first one to open the page, and to no one else', async () => {
    own().setItem.call(localStorage, HELD, entry)
    await load({ as: 'bob' })
    expect(localStorage.getItem(HELD)).toContain('held words')
    expect(stored(HELD)).toBeNull()
    await load({ as: 'dan' })
    expect(localStorage.getItem(HELD)).toBeNull()
    await load({ as: 'bob' })
    expect(localStorage.getItem(HELD)).toContain('held words')
  })

  it('on a Studio of one are where they were', async () => {
    own().setItem.call(localStorage, HELD, entry)
    await load('single')
    expect(localStorage.getItem(HELD)).toContain('held words')
    expect(stored(HELD)).toContain('held words')
  })
})

// Words typed with no one signed in (a Studio of one at the same address,
// or a visitor) are somebody's too: they join the person's own unsent
// words, theirs first, and never take their place.
describe("a draft typed with no one signed in, as the person comes back", () => {
  const set = (k: string, v: string) => own().setItem.call(localStorage, k, v)
  const draft = (text: string) => JSON.stringify({ text, savedAt: Date.now() })
  const textOf = (k: string) => { const v = stored(k); return v === null ? null : (JSON.parse(v) as { text: string }).text }
  const BOB = 'studio.person:id-bob:aiChatDraft:new'

  it('joins theirs, theirs first, a blank line between', async () => {
    set(BOB, draft("bob's own words"))
    set('aiChatDraft:new', draft('words from the other Studio'))
    await load({ as: 'bob' })
    expect(textOf(BOB)).toBe("bob's own words\n\nwords from the other Studio")
    expect(stored('aiChatDraft:new')).toBeNull()
  })

  it('the same as theirs, is there once', async () => {
    set(BOB, draft('the same words'))
    set('aiChatDraft:new', draft('the same words'))
    await load({ as: 'bob' })
    expect(textOf(BOB)).toBe('the same words')
    expect(stored('aiChatDraft:new')).toBeNull()
  })

  it('where the two are over what a box keeps, theirs alone, and the other stays where it was', async () => {
    const long = 'y'.repeat(9_990)
    set(BOB, draft("bob's own words"))
    set('aiChatDraft:new', draft(long))
    await load({ as: 'bob' })
    expect(textOf(BOB)).toBe("bob's own words")
    expect(textOf('aiChatDraft:new')).toBe(long)
  })

  it('where the storage takes no more, stays where it was, and theirs too', async () => {
    await load({ as: 'bob' })
    cleanup()
    set(BOB, draft("bob's own words"))
    set('aiChatDraft:new', draft('words from the other Studio'))
    set('aiChatDraft:c1', draft('words in another chat'))
    const at = own(), takes = at.setItem
    let full = true
    at.setItem = function (this: Storage, k: string, v: string) {
      if (full) throw new DOMException('full', 'QuotaExceededError')
      takes.call(this, k, v)
    }
    try { await load({ as: 'bob' }) } finally { full = false; at.setItem = takes }
    expect(textOf(BOB)).toBe("bob's own words")
    expect(textOf('aiChatDraft:new')).toBe('words from the other Studio')
    expect(textOf('aiChatDraft:c1')).toBe('words in another chat')
  })

  it('where they have none, is theirs, as before', async () => {
    set('aiChatDraft:new', draft('words from the other Studio'))
    await load({ as: 'bob' })
    expect(textOf(BOB)).toBe('words from the other Studio')
    expect(stored('aiChatDraft:new')).toBeNull()
  })
})

describe('what is kept for a person', () => {
  it('goes once they have not been here for 30 days, and their drafts older than that', async () => {
    const set = (k: string, v: string) => own().setItem.call(localStorage, k, v)
    const draft = (text: string, age: number) => JSON.stringify({ text, savedAt: Date.now() - age })
    set('studio.person.seen', JSON.stringify({ 'id-old': Date.now() - 31 * DAY, 'id-recent': Date.now() - 29 * DAY }))
    set('studio.person:id-old:aiChatDraft:new', draft('old words', 31 * DAY))
    set(`studio.person:id-old:${GROUPS}`, '[]')
    set('studio.person:id-recent:aiChatDraft:new', draft('recent words', DAY))
    set('studio.person:id-recent:aiChatDraft:c1', draft('stale words', 31 * DAY))
    set('studio.person', 'id-recent')
    await load({ as: 'dan' })
    expect(stored('studio.person:id-old:aiChatDraft:new')).toBeNull()
    expect(stored(`studio.person:id-old:${GROUPS}`)).toBeNull()
    expect(stored('studio.person:id-recent:aiChatDraft:new')).toContain('recent words')
    expect(stored('studio.person:id-recent:aiChatDraft:c1')).toBeNull()
    expect(Object.keys(JSON.parse(stored('studio.person.seen')!))).toEqual(['id-recent', 'id-dan'])
  })
})

describe("the tab's last place", () => {
  /** A page that loads with the tab's last place `by` someone, and reads
   *  its configuration as `who`. */
  async function loadWithPlace(by: string, who: Who, recorded = by) {
    cleanup()
    sessionStorage.setItem('ade-last-hash', '#chat=c-of-bob')
    sessionStorage.setItem('ade-last-hash-by', by)
    own().setItem.call(localStorage, 'studio.person', recorded)
    location.hash = ''
    studio(who)
    vi.resetModules()
    const { restoreLastHash } = await import('../src/lastLocation')
    restoreLastHash()
    const put = location.hash
    const { useAppConfig } = await import('../src/config')
    function Probe() { return <span>{useAppConfig().loaded ? 'loaded' : ''}</span> }
    const { findByText } = render(<Probe />)
    await findByText('loaded')
    return put
  }

  it('is not put back for someone else signed in, with no sign-out pressed', async () => {
    const changed = vi.fn()
    window.addEventListener('hashchange', changed)
    expect(await loadWithPlace('id-bob', { as: 'dan' })).toBe('#chat=c-of-bob')
    window.removeEventListener('hashchange', changed)
    expect(location.hash).toBe('')
    expect(changed).toHaveBeenCalled()
    expect(sessionStorage.getItem('ade-last-hash')).toBeNull()
  })

  it('is not put back at all where another tab already said someone else signed in', async () => {
    expect(await loadWithPlace('id-bob', { as: 'dan' }, 'id-dan')).toBe('')
    expect(sessionStorage.getItem('ade-last-hash')).toBeNull()
  })

  it('is put back for the same person, as before', async () => {
    await loadWithPlace('id-bob', { as: 'bob' })
    expect(location.hash).toBe('#chat=c-of-bob')
  })

  it("a visitor's goes into the sign-in", async () => {
    await loadWithPlace('', { as: 'dan' })
    expect(location.hash).toBe('#chat=c-of-bob')
    expect(sessionStorage.getItem('ade-last-hash-by')).toBe('id-dan')
  })

  it('is forgotten where the sign-in ends while the page is open, the page left where it is', async () => {
    await loadWithPlace('id-bob', { as: 'bob' })
    await readAgain('visitor')
    await waitFor(() => expect(sessionStorage.getItem('ade-last-hash')).toBeNull())
    expect(location.hash).toBe('#chat=c-of-bob')
  })
})
