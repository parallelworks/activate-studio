import { cleanup } from '@testing-library/react'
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

import { leftFromBefore, load, stored, type } from './personPage'

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); sessionStorage.clear(); location.hash = '' })

vi.setConfig({ testTimeout: 30_000 })

describe('what someone typed in a new chat and did not send, on a browser two people use', () => {
  it("is not in the next person's box, and is the first one's again when they are back", async () => {
    await type(await load({ as: 'bob' }), "bob's words")
    expect((await load({ as: 'dan' })).value).toBe('')
    await type(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!, "dan's words")
    expect((await load({ as: 'bob' })).value).toBe("bob's words")
    expect((await load({ as: 'dan' })).value).toBe("dan's words")
  })

  it('stays with its person through a sign-out: only what was typed signed out goes into the next sign-in', async () => {
    await type(await load({ as: 'bob' }), "bob's words")
    const out = await load('visitor')
    expect(out.value).toBe('')
    await type(out, 'typed signed out')
    expect((await load({ as: 'dan' })).value).toBe('typed signed out')
    expect((await load({ as: 'bob' })).value).toBe("bob's words")
  })

  it('stays with its person when the sign-in ends by itself and another one signs in', async () => {
    await type(await load({ as: 'bob' }), "bob's words")
    expect((await load({ as: 'dan' })).value).toBe('')
    expect((await load('visitor')).value).toBe('')
    expect((await load({ as: 'bob' })).value).toBe("bob's words")
  })

  it('typed before the page knew who it was for, is the one last signed in, not the next one\'s nor a visitor\'s', async () => {
    await load({ as: 'bob' })
    await type(await load('unanswered'), 'typed while the Studio did not answer')
    expect((await load('visitor')).value).toBe('')
    expect((await load({ as: 'dan' })).value).toBe('')
    expect((await load({ as: 'bob' })).value).toBe('typed while the Studio did not answer')
  })

  it('typed before the page knew who it was for, where no one was signed in, goes into the sign-in', async () => {
    await load('visitor')
    await type(await load('unanswered'), 'typed while the Studio did not answer')
    expect((await load({ as: 'dan' })).value).toBe('typed while the Studio did not answer')
  })

  it("is not in the disabled box of the person's chat that another one reads, where chats are shared", async () => {
    await load({ as: 'bob' }, { owner: 'bob' })
    // bob's chat's box, as ui's ChatInput keeps it while he types there.
    await type(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!, "bob's unsent reply")
    const read = await load({ as: 'dan' }, { owner: 'bob' })
    expect(read).toBeDisabled()
    expect(read.value).toBe('')
    expect((await load({ as: 'bob' }, { owner: 'bob' })).value).toBe("bob's unsent reply")
  })

  it('on a Studio of one, is there as before, a draft from before this version too', async () => {
    leftFromBefore('from before')
    expect((await load('single')).value).toBe('from before')
    await type(document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')!, 'typed now')
    expect((await load('single')).value).toBe('typed now')
    expect(stored('aiChatDraft:new')).toContain('typed now')
  })

  it('typed by a visitor, is there as before, a draft from before this version too, and goes into the sign-in', async () => {
    leftFromBefore('from before')
    expect((await load('visitor')).value).toBe('from before')
    expect((await load({ as: 'dan' })).value).toBe('from before')
    expect((await load({ as: 'bob' })).value).toBe('')
  })

  it('left from before this version on a Studio with sign-in, goes to the first one to open the page, as before, and to no one else', async () => {
    leftFromBefore('from before')
    expect((await load({ as: 'bob' })).value).toBe('from before')
    expect((await load({ as: 'dan' })).value).toBe('')
    expect((await load({ as: 'bob' })).value).toBe('from before')
  })
})
