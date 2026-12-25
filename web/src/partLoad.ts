import { useSyncExternalStore } from 'react'
import { pageEntries, runsBuild } from './shellWorker'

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
 * - A part's stylesheet that fails to load (Vite loads it before the part's
 *   script) is let go, so the script loads or fails as above, and the
 *   stylesheet is put back once the Studio has it.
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

/** What the Studio has of a file: it cannot be reached (or something else
 *  answers in its place), it serves the file, it was updated (its page, of
 *  another build, answers in the file's place), or the file is missing from
 *  this page's own build. */
export type FileState = 'away' | 'there' | 'updated' | 'missing'

/** Asks the Studio for `url`, past the browser's caches and the service
 *  worker (which leaves an address with a query to the network). Every
 *  version of the Studio answers a missing file under /assets/ with its own
 *  page, which names its entry files there; anything else, such as a
 *  platform's sign-in page, a 403 or 404, or a proxy's 502 while the Studio
 *  restarts, is not the Studio's answer, and is asked again. */
export async function fileState(url: string, f: typeof fetch = fetch, page: string[] = pageEntries()): Promise<FileState> {
  let res: Response
  try {
    res = await f(`${url}${url.includes('?') ? '&' : '?'}check=${Date.now()}`, { cache: 'no-store', credentials: 'same-origin' })
  } catch {
    return 'away'
  }
  const type = res.headers.get('Content-Type') ?? ''
  if (res.status !== 200) { res.body?.cancel().catch(() => {}); return 'away' }
  if (!type.startsWith('text/html')) { res.body?.cancel().catch(() => {}); return 'there' }
  const text = await res.text().catch(() => '')
  const served = pageEntries(new DOMParser().parseFromString(text, 'text/html'))
  if (served.length === 0) return 'away'
  return runsBuild(served, page) ? 'missing' : 'updated'
}

/** How long to wait between asks while the Studio cannot be reached. */
export const ASK_EVERY_MS = [1000, 2000, 4000, 8000]

let trouble: PartTrouble | null = null
const listeners = new Set<() => void>()
const tell = () => { for (const l of [...listeners]) l() }
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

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

/** Waits while the Studio cannot be reached; then what it has of `url`. */
async function settled(url: string, deps: AgainDeps): Promise<Exclude<FileState, 'away'>> {
  const state = deps.state ?? fileState
  const wait = deps.wait ?? pause
  for (let i = 0; ; i++) {
    const s = await state(url)
    if (s !== 'away') return s
    await wait(ASK_EVERY_MS[Math.min(i, ASK_EVERY_MS.length - 1)])
  }
}

async function again(error: unknown, url: string, file: string, deps: AgainDeps): Promise<unknown> {
  const load = deps.load ?? ((u: string) => import(/* @vite-ignore */ u))
  try {
    const s = await settled(url, deps)
    if (s === 'updated') throw new PartFailed('updated', file, error)
    // In this page's own build and not served: nothing to wait for.
    if (s === 'missing') throw new PartFailed('failed', file, error)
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
  }
}

const CSS_FAILED = /^Unable to preload CSS for (\S+)/
const styles = new Map<string, Promise<void>>()

/** A part's stylesheet that failed to load: once the Studio has it, it is
 *  put back, under another address; where it cannot come, the page says
 *  why as for a script. */
export function styleAgain(href: string, deps: AgainDeps & { put?: (url: string) => void } = {}): Promise<void> {
  const url = new URL(href, document.baseURI).href
  let p = styles.get(url)
  if (!p) {
    p = (async () => {
      const s = await settled(url, deps)
      if (s === 'updated') return sayTrouble('updated')
      if (s === 'missing') return sayTrouble('failed')
      const put = deps.put ?? ((u: string) => {
        const link = document.createElement('link')
        link.rel = 'stylesheet'
        link.href = u
        document.head.appendChild(link)
      })
      put(`${url}?again=${++tries}`)
    })()
    styles.set(url, p)
  }
  return p
}

/** Vite loads a part's stylesheets before its script, and gives up on the
 *  part where one fails, before the script's own way back is reached. The
 *  stylesheet is let go here (the part loads, or waits and fails as its
 *  script does) and put back once the Studio has it. */
export function onPreloadError(e: Event & { payload?: unknown }): void {
  const m = e.payload instanceof Error ? CSS_FAILED.exec(e.payload.message) : null
  if (!m) return
  e.preventDefault()
  void styleAgain(m[1]!)
}

declare global {
  // eslint-disable-next-line no-var
  var __studioPartAgain: typeof partAgain | undefined
}

/** Makes partAgain the place web/vite.config.ts's partRetry sends a failed load. */
export function catchPartLoads(): void {
  globalThis.__studioPartAgain = partAgain
  window.addEventListener('vite:preloadError', onPreloadError)
}

/** For tests: forgets what has loaded and what failed. */
export function resetPartLoads(): void {
  loads.clear()
  styles.clear()
  trouble = null
  tries = 0
  tell()
}
