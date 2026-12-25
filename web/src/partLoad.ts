import { useSyncExternalStore } from 'react'

/**
 * Parts of the page that load on first use: the Markdown renderer, the
 * editors, the viewers. Each is a file of the build (/assets/…), fetched
 * the first time it is drawn. web/vite.config.ts (partRetry) sends every
 * such load that fails here:
 *
 * - While the Studio cannot be reached, the load waits, and the part shows
 *   what it shows while loading (Markdown its text as written). Once the
 *   Studio answers, the file is fetched again, under another address: the
 *   browser keeps a failed module for the life of the page, so the same
 *   address would fail again.
 * - Where the Studio answers without the file (it was updated since the
 *   page opened, and the new build's files have other names), or the file
 *   came and still did not load, the load fails with PartFailed, and the
 *   place the part belongs to says so with a way to reload (PartBoundary).
 */

/** Why a part could not load: the Studio no longer has its file, or it
 *  did not load even once the Studio answered. */
export type PartTrouble = 'updated' | 'failed'

/** A part of the page that cannot load until the page is reloaded. */
export class PartFailed extends Error {
  readonly trouble: PartTrouble
  constructor(trouble: PartTrouble, readonly file: string, cause?: unknown) {
    super(trouble === 'updated' ? `${file} is not on the Studio any more: it was updated` : `${file} did not load`, { cause })
    this.name = 'PartFailed'
    this.trouble = trouble
  }
}

/** Messages the browsers give a module that failed to load: Chromium,
 *  WebKit, Firefox, and Vite's own for a stylesheet. */
const LOAD_FAILED = /Failed to fetch dynamically imported module|Importing a module script failed|error loading dynamically imported module|Unable to preload CSS|Loading chunk|module script failed/i

/** The error is a part of the page that failed to load, as against one
 *  that loaded and failed to draw. */
export function isLoadFailure(e: unknown): boolean {
  if (e instanceof PartFailed) return true
  if (!(e instanceof Error)) return false
  if (e.name === 'ChunkLoadError' || LOAD_FAILED.test(e.message)) return true
  return e.cause !== undefined && e.cause !== e && isLoadFailure(e.cause)
}

/** What the Studio has of a file: it cannot be reached, it serves the
 *  file, or it answers without it (the page in its place, or a 404). */
export type FileState = 'away' | 'there' | 'gone'

/** Asks the Studio for `url`, past the browser's caches and the service
 *  worker (which leaves an address with a query to the network). */
export async function fileState(url: string, f: typeof fetch = fetch): Promise<FileState> {
  let res: Response
  try {
    res = await f(`${url}${url.includes('?') ? '&' : '?'}check=${Date.now()}`, { cache: 'no-store', credentials: 'same-origin' })
  } catch {
    return 'away'
  }
  res.body?.cancel().catch(() => {})
  // A proxy in front of a Studio that is down or restarting.
  if (res.status >= 500 || res.status === 408 || res.status === 429) return 'away'
  const type = res.headers.get('Content-Type') ?? ''
  return res.ok && !type.startsWith('text/html') ? 'there' : 'gone'
}

/** How long to wait between asks while the Studio cannot be reached. */
export const ASK_EVERY_MS = [1000, 2000, 4000, 8000]

let waiting = 0
let trouble: PartTrouble | null = null
const listeners = new Set<() => void>()
const tell = () => { for (const l of [...listeners]) l() }
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

/** A part waits for the Studio to answer. */
export const useAPartWaits = (): boolean => useSyncExternalStore(subscribe, () => waiting > 0, () => false)
/** Why a part of the page cannot load until a reload, or null. */
export const usePartTrouble = (): PartTrouble | null => useSyncExternalStore(subscribe, () => trouble, () => null)

function sayTrouble(t: PartTrouble): void {
  // The Studio's update is the reason that matters to the person, so it stays.
  if (trouble === 'updated') return
  trouble = t
  tell()
}

/** A pause that ends early when the browser says it is back online or
 *  the window is shown again. */
function pause(ms: number): Promise<void> {
  return new Promise(resolve => {
    const done = () => {
      clearTimeout(timer)
      window.removeEventListener('online', done)
      document.removeEventListener('visibilitychange', shown)
      resolve()
    }
    const shown = () => { if (document.visibilityState === 'visible') done() }
    const timer = setTimeout(done, ms)
    window.addEventListener('online', done)
    document.addEventListener('visibilitychange', shown)
  })
}

export interface AgainDeps {
  state?: (url: string) => Promise<FileState>
  load?: (url: string) => Promise<unknown>
  wait?: (ms: number) => Promise<void>
}

const loads = new Map<string, Promise<unknown>>()
let tries = 0

/** A part's load failed with `error`: `spec` is its file as the importing
 *  file names it, `base` that file's address. Resolves with the module once
 *  the Studio answers and the file loads; fails with PartFailed when it
 *  cannot come. Loads of one file share one wait. */
export function partAgain(error: unknown, spec: string, base: string, deps: AgainDeps = {}): Promise<unknown> {
  const url = new URL(spec, base).href
  const file = new URL(url).pathname
  let load = loads.get(url)
  if (!load) {
    load = again(error, url, file, deps)
    loads.set(url, load)
    // A failure is the page's to reload; the next draw fails the same way at once.
  }
  return load
}

async function again(error: unknown, url: string, file: string, deps: AgainDeps): Promise<unknown> {
  const state = deps.state ?? fileState
  const load = deps.load ?? ((u: string) => import(/* @vite-ignore */ u))
  const wait = deps.wait ?? pause
  waiting++
  tell()
  try {
    for (let i = 0; ; i++) {
      const s = await state(url)
      if (s === 'gone') throw new PartFailed('updated', file, error)
      if (s === 'there') break
      await wait(ASK_EVERY_MS[Math.min(i, ASK_EVERY_MS.length - 1)])
    }
    try {
      return await load(`${url}?again=${++tries}`)
    } catch (e) {
      // The file is there and still did not load: the browser keeps a file
      // it imports that failed earlier, until the page reloads.
      throw new PartFailed('failed', file, e)
    }
  } catch (e) {
    if (e instanceof PartFailed) sayTrouble(e.trouble)
    throw e
  } finally {
    waiting--
    tell()
  }
}

declare global {
  // eslint-disable-next-line no-var
  var __studioPartAgain: typeof partAgain | undefined
}

/** Makes partAgain the place web/vite.config.ts's partRetry sends a failed load. */
export function catchPartLoads(): void {
  globalThis.__studioPartAgain = partAgain
}

/** For tests: forgets what has loaded and what failed. */
export function resetPartLoads(): void {
  loads.clear()
  waiting = 0
  trouble = null
  tries = 0
  tell()
}
