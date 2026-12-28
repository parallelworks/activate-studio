import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// A window left open and in front follows a folder library's folder going
// away and coming back: the listing it reads every minute (the Status
// panel's own) is compared with what the page shows, and the page reads
// its libraries again only where they differ.
const reloadAppConfig = vi.hoisted(() => vi.fn())
const libs = vi.hoisted(() => ({ known: undefined as unknown[] | undefined }))
vi.mock('../src/config', () => ({ reloadAppConfig, knownLibraries: () => libs.known, readLibraries: vi.fn(async () => libs.known) }))

import { resetLiveForTests } from '../src/live'
import { FOLDER_GONE, noticeRefusal } from '../src/api'
import { LIBRARIES_CHANGED_EVENT, LISTING_EVERY_MS, followLibraries, librariesKey, librariesRead, resetLibraryWatchForTests } from '../src/libraryWatch'

const WHY = 'Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected.'
const MAIN = { id: 'kb', label: 'My library', primary: true, writable: true, caps: { index: true, fullText: true, vectors: false } }
// As the configuration has it.
const THERE = { id: 'papers', label: 'Papers', primary: false, writable: true, caps: { index: true, fullText: true, vectors: false }, access: { where: 'here', write: true, index: 'built' }, writeChoice: { on: true }, fullDownload: false }
const GONE = { ...THERE, writable: false, access: { ...THERE.access, write: false }, writeChoice: { on: true, why: WHY }, missing: '/home/u/papers' }
// As the listing has it: its folders and its build, which moves on its own.
let n = 0
const listed = (l: typeof THERE | typeof GONE) => {
  n++
  const { fullDownload: _, ...rest } = l
  return { ...rest, indexRoot: '/home/u/ix/papers', sourceRoot: '/home/u/papers', readThrough: null, build: { state: 'ready', builtAt: `2026-12-27T10:${String(n).padStart(2, '0')}:00Z`, files: 100 + n, dirs: 3, progress: null } }
}

let listing: unknown[] = []
let asked: string[] = []
const changed = vi.fn()
const tick = (ms: number) => vi.advanceTimersByTimeAsync(ms)

beforeEach(() => {
  vi.useFakeTimers()
  asked = []
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => 'visible')
  vi.stubGlobal('fetch', vi.fn(async (u: RequestInfo | URL) => {
    asked.push(String(u))
    return new Response(JSON.stringify({ libraries: listing }))
  }))
  window.addEventListener(LIBRARIES_CHANGED_EVENT, changed)
})
afterEach(() => {
  window.removeEventListener(LIBRARIES_CHANGED_EVENT, changed)
  resetLiveForTests(); resetLibraryWatchForTests()
  reloadAppConfig.mockClear(); changed.mockClear()
  vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks()
})

describe('a window that stays in front', () => {
  it('reads its libraries again when the folder goes away, within the minute, and once', async () => {
    libs.known = [MAIN, THERE]
    listing = [MAIN, listed(THERE)]
    const stop = followLibraries()
    await tick(0)
    expect(reloadAppConfig).not.toHaveBeenCalled()
    listing = [MAIN, listed(GONE)]
    await tick(LISTING_EVERY_MS)
    expect(reloadAppConfig).toHaveBeenCalledTimes(1)
    expect(changed).toHaveBeenCalledTimes(1)
    // The configuration read again has it gone: nothing more each minute.
    libs.known = [MAIN, GONE]
    await tick(3 * LISTING_EVERY_MS)
    expect(reloadAppConfig).toHaveBeenCalledTimes(1)
    stop()
  })

  it('and when it comes back', async () => {
    libs.known = [MAIN, GONE]
    listing = [MAIN, listed(GONE)]
    const stop = followLibraries()
    await tick(LISTING_EVERY_MS)
    expect(reloadAppConfig).not.toHaveBeenCalled()
    listing = [MAIN, listed(THERE)]
    await tick(LISTING_EVERY_MS)
    expect(reloadAppConfig).toHaveBeenCalledTimes(1)
    expect(changed).toHaveBeenCalledTimes(1)
    stop()
  })

  it('tells nothing while only counts and times move, minute after minute', async () => {
    libs.known = [MAIN, THERE]
    const stop = followLibraries()
    for (let i = 0; i < 6; i++) {
      listing = [MAIN, listed(THERE)]
      await tick(LISTING_EVERY_MS)
    }
    expect(asked.filter(u => u === '/api/libraries').length).toBeGreaterThanOrEqual(6)
    expect(reloadAppConfig).not.toHaveBeenCalled()
    expect(changed).not.toHaveBeenCalled()
    stop()
  })

  it('tells a list that stays unlike the page once, not at every reading', async () => {
    libs.known = [MAIN, THERE]
    const stop = followLibraries()
    for (let i = 0; i < 4; i++) {
      // A library the listing has and the configuration does not.
      listing = [MAIN, listed(THERE), { id: 'other', label: 'Other' }]
      await tick(LISTING_EVERY_MS)
    }
    expect(reloadAppConfig).toHaveBeenCalledTimes(1)
    stop()
  })
})

describe('what is compared', () => {
  it('a library as the listing and as the configuration have it is the same', () => {
    expect(librariesKey([MAIN, listed(THERE)])).toBe(librariesKey([THERE, MAIN]))
    expect(librariesKey([MAIN, listed(GONE)])).not.toBe(librariesKey([MAIN, THERE]))
  })

  it('a new field of a library is compared too', () => {
    expect(librariesKey([{ ...THERE, empty: true }])).not.toBe(librariesKey([THERE]))
  })

  it('nothing is told before the page has read its configuration', () => {
    libs.known = undefined
    expect(librariesRead('listing', [MAIN, listed(GONE)])).toBe(false)
    expect(reloadAppConfig).not.toHaveBeenCalled()
  })
})

describe('a change refused because the folder is not there', () => {
  it('makes every list of libraries read its own again', () => {
    const config = vi.fn()
    window.addEventListener('ade:config-changed', config)
    try {
      noticeRefusal(409, WHY)
      expect(changed).toHaveBeenCalledTimes(1)
      expect(config).toHaveBeenCalledTimes(1)
      noticeRefusal(409, 'name already exists')
      noticeRefusal(400, WHY)
      expect(changed).toHaveBeenCalledTimes(1)
    } finally {
      window.removeEventListener('ade:config-changed', config)
    }
    expect(WHY.startsWith(FOLDER_GONE)).toBe(true)
  })
})
