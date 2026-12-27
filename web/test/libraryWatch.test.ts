import { afterEach, describe, expect, it, vi } from 'vitest'

// A library added from the Library page's dialog joins the switcher when its
// build finishes, without Settings open: the app config is read again then.
const state = { user: [] as { id: string; state: string }[], here: [] as unknown[] }
const api = vi.hoisted(() => ({
  userLibraries: vi.fn(),
  libraries: vi.fn(),
}))
vi.mock('../src/api', () => ({ api }))
const reloadAppConfig = vi.hoisted(() => vi.fn())
// What the page shows (known) and what the server has now (server).
const libs = vi.hoisted(() => ({ known: [] as unknown[], server: [] as unknown[] }))
const readLibraries = vi.hoisted(() => vi.fn())
vi.mock('../src/config', () => ({ reloadAppConfig, knownLibraries: () => libs.known, readLibraries }))

import { LIBRARIES_CHANGED_EVENT, followLibrariesOnReturn, reloadWhenLibrariesBuilt, resetLibraryWatchForTests } from '../src/libraryWatch'

api.userLibraries.mockImplementation(async () => ({ libraries: state.user }))
api.libraries.mockImplementation(async () => ({ libraries: state.here }))

afterEach(() => { resetLibraryWatchForTests(); reloadAppConfig.mockClear(); state.user = []; state.here = [] })

describe('after a library is added', () => {
  it('reads the library list again when its build finishes, and stops', async () => {
    state.user = [{ id: 'u-space-ada', state: 'building' }]
    reloadWhenLibrariesBuilt({ everyMs: 10 })
    await new Promise(r => setTimeout(r, 40))
    expect(reloadAppConfig).not.toHaveBeenCalled()
    state.user = [{ id: 'u-space-ada', state: 'ready' }]
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalled())
    const calls = api.userLibraries.mock.calls.length
    await new Promise(r => setTimeout(r, 40))
    expect(api.userLibraries.mock.calls.length).toBe(calls)
  })

  it('covers a library built on this computer too', async () => {
    state.here = [{ id: 'docs', build: { state: 'building' }, caps: { index: false } }]
    reloadWhenLibrariesBuilt({ everyMs: 10 })
    await new Promise(r => setTimeout(r, 40))
    expect(reloadAppConfig).not.toHaveBeenCalled()
    state.here = [{ id: 'docs', build: { state: 'ready' }, caps: { index: true } }]
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalled())
  })

  it('tells every list of libraries, and the views that read an index, when a build finishes', async () => {
    // The Library's tree leaves a library out of All libraries until its
    // first build has made its index; the set of libraries is the same
    // before and after, so it reads its tree again on these.
    const changed = vi.fn(), kb = vi.fn()
    window.addEventListener(LIBRARIES_CHANGED_EVENT, changed)
    window.addEventListener('ade-kb-changed', kb)
    try {
      state.here = [{ id: 'share', build: { state: 'building' }, caps: { index: false } }]
      reloadWhenLibrariesBuilt({ everyMs: 10 })
      expect(changed).toHaveBeenCalledTimes(1) // added
      await new Promise(r => setTimeout(r, 40))
      expect(kb).not.toHaveBeenCalled()
      state.here = [{ id: 'share', build: { state: 'ready' }, caps: { index: true } }]
      await vi.waitFor(() => expect(kb).toHaveBeenCalled())
      expect(changed.mock.calls.length).toBeGreaterThan(1)
    } finally {
      window.removeEventListener(LIBRARIES_CHANGED_EVENT, changed)
      window.removeEventListener('ade-kb-changed', kb)
    }
  })

  it('tells them too when the build ended before the first look', async () => {
    const kb = vi.fn()
    window.addEventListener('ade-kb-changed', kb)
    try {
      state.here = [{ id: 'small', build: { state: 'ready' }, caps: { index: true } }]
      reloadWhenLibrariesBuilt({ everyMs: 10 })
      await vi.waitFor(() => expect(kb).toHaveBeenCalledTimes(1))
      expect(reloadAppConfig).toHaveBeenCalled()
    } finally {
      window.removeEventListener('ade-kb-changed', kb)
    }
  })

  it('runs one watch at a time', async () => {
    state.user = [{ id: 'u-space-ada', state: 'building' }]
    const before = api.userLibraries.mock.calls.length
    reloadWhenLibrariesBuilt({ everyMs: 10 })
    reloadWhenLibrariesBuilt({ everyMs: 10 })
    await new Promise(r => setTimeout(r, 35))
    // One watch polls about every 10 ms: two would ask twice as often.
    expect(api.userLibraries.mock.calls.length - before).toBeLessThanOrEqual(5)
    state.user = [{ id: 'u-space-ada', state: 'failed' }]
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalled())
  })

  it('keeps watching when one list fails to answer, rather than reading it as empty', async () => {
    state.user = [{ id: 'u-space-ada', state: 'building' }]
    let fail = 0
    api.userLibraries.mockImplementation(async () => { if (fail-- > 0) throw new Error('502'); return { libraries: state.user } })
    reloadWhenLibrariesBuilt({ everyMs: 10 })
    await new Promise(r => setTimeout(r, 25))
    fail = 3
    await new Promise(r => setTimeout(r, 60))
    // The failures were not taken as nothing building: no reload yet, and
    // the watch is still asking.
    expect(reloadAppConfig).not.toHaveBeenCalled()
    state.user = [{ id: 'u-space-ada', state: 'ready' }]
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalled())
    api.userLibraries.mockImplementation(async () => ({ libraries: state.user }))
  })
})

describe('as the page comes back to the front', () => {
  // A second tab or window of the Studio: the Access of ext-ro is changed in
  // the first while this one shows it Read only.
  const ro = { id: 'ext-ro', label: 'ext-ro', writable: false }
  const rw = { ...ro, writable: true }
  let visibility: DocumentVisibilityState = 'visible'
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility })
  const show = (v: DocumentVisibilityState) => { visibility = v; document.dispatchEvent(new Event('visibilitychange')) }
  readLibraries.mockImplementation(async () => libs.server)
  let stop: () => void = () => {}
  const changed = vi.fn()
  const follow = () => { stop = followLibrariesOnReturn(); window.addEventListener(LIBRARIES_CHANGED_EVENT, changed) }
  afterEach(() => { stop(); window.removeEventListener(LIBRARIES_CHANGED_EVENT, changed); changed.mockClear(); readLibraries.mockClear(); visibility = 'visible' })

  it('reads the libraries again when another tab changed them while it was hidden', async () => {
    libs.known = [ro]; libs.server = [ro]
    follow()
    show('hidden')
    libs.server = [rw]
    expect(readLibraries).not.toHaveBeenCalled()
    show('visible')
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalledTimes(1))
    expect(changed).toHaveBeenCalledTimes(1)
    expect(readLibraries).toHaveBeenCalledTimes(1)
  })

  it('does so when its window is focused after another window had it', async () => {
    libs.known = [ro]; libs.server = [ro]
    follow()
    window.dispatchEvent(new Event('blur'))
    libs.server = [rw]
    window.dispatchEvent(new Event('focus'))
    await vi.waitFor(() => expect(reloadAppConfig).toHaveBeenCalledTimes(1))
    expect(changed).toHaveBeenCalledTimes(1)
  })

  it('reads once and tells nothing where the libraries are the same', async () => {
    libs.known = [ro]; libs.server = [ro]
    follow()
    show('hidden')
    show('visible')
    // A switch of tab sends both: one look.
    window.dispatchEvent(new Event('focus'))
    await vi.waitFor(() => expect(readLibraries).toHaveBeenCalledTimes(1))
    await new Promise(r => setTimeout(r, 20))
    expect(readLibraries).toHaveBeenCalledTimes(1)
    expect(reloadAppConfig).not.toHaveBeenCalled()
    expect(changed).not.toHaveBeenCalled()
  })

  it('reads nothing on a focus that did not follow a time away, nor after it stops', async () => {
    libs.known = [ro]; libs.server = [rw]
    follow()
    window.dispatchEvent(new Event('focus'))
    show('visible')
    stop()
    show('hidden')
    show('visible')
    await new Promise(r => setTimeout(r, 20))
    expect(readLibraries).not.toHaveBeenCalled()
  })

  it('tells nothing when the read fails', async () => {
    libs.known = [ro]
    readLibraries.mockImplementationOnce(async () => { throw new Error('502') })
    follow()
    show('hidden')
    show('visible')
    await vi.waitFor(() => expect(readLibraries).toHaveBeenCalledTimes(1))
    await new Promise(r => setTimeout(r, 20))
    expect(reloadAppConfig).not.toHaveBeenCalled()
  })
})
