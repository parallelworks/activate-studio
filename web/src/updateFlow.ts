import { useSyncExternalStore } from 'react'
import { updatesApi, type UpdatePolicy, type UpdateState, type UpdatesStatus } from './api'
import { reopenApp } from './nativeShell'
import { reloadOntoNewest } from './shellWorker'
import { onServerBack } from './live'
import { leavePage, unsavedPath, whenSaved } from './unsaved'
import { askTerminalsEnd } from './terminalsEnd'

/**
 * The page's one view of updates: the status the server reports, a check,
 * install or rollback under way, and the wait for the new version after the
 * restart. The footer and Settings, Updates both read it,
 * so an install started from any of them is followed once.
 *
 * An install ends with the server restarting on the new version. The page
 * then waits until /api/version reports that version and reloads, since its
 * own code is the old build. The status is read when the first reader
 * appears, every two minutes after, and again when the window is shown or
 * focused, or the server is back after the page lost it (an update started
 * elsewhere restarts it), which also starts a check the server finds due (GET /api/updates
 * does), so a version found while the Mac slept shows within seconds. A
 * release that replaces the whole app ends in the relaunch state instead:
 * the server does not restart, and the page asks the app to reopen. A
 * check under way is read again until it ends. With no readers left,
 * everything is forgotten.
 */

/** Sent by the macOS app's Check for Updates menu item: check now. */
export const CHECK_EVENT = 'ade:check-updates'

export interface Waiting {
  /** The version the page waits for; null takes any but `from`. */
  version: string | null
  from: string
  timedOut: boolean
  /** The new version runs, and the reload waits for text not saved in the
   *  Library to be saved or discarded. */
  held?: boolean
}

export interface UpdateFlow {
  status: UpdatesStatus | null
  /** This Studio says nothing of updates: an older server. */
  none: boolean
  /** The status could not be read, and why. */
  readError: string
  busy: 'check' | 'install' | 'rollback' | null
  /** The last check, install or rollback failed, and why. */
  error: string
  /** The last install or rollback failed; `error` or the status says why. */
  failed: boolean
  /** That was a roll back: said as Roll back, beside it. */
  rollbackFailed: boolean
  waiting: Waiting | null
  /** An install of a picked version, or a roll back, that did not start as
   *  another was under way; gone when that one ends. */
  notStarted: { kind: 'version' | 'rollback'; version: string } | null
}

/** The server's work on an install, which the page follows. */
export const UNDER_WAY = new Set<UpdateState>(['downloading', 'verifying', 'installing'])

/** An install or rollback is under way, or the page waits for its restart
 *  or for the app to reopen. */
export const underWay = (f: UpdateFlow): boolean =>
  !!f.waiting || (!!f.status && (UNDER_WAY.has(f.status.state) || f.status.state === 'restarting' || f.status.state === 'relaunch'))

// A release as both sides report it: no leading v, and no git describe
// suffix (v1.140-1-gabc1234 is the v1.140 release built a commit later).
export const bare = (v: string) => v.trim().replace(/^v/i, '').replace(/-\d+-g[0-9a-f]+$/i, '')

function parts(v: string): number[] | null {
  const m = /^v?(\d+)\.(\d+)(?:\.(\d+))?/i.exec(String(v ?? '').trim())
  return m ? [Number(m[1]), Number(m[2]), Number(m[3] ?? 0)] : null
}

/** Whether `a` is a release newer than `b`; a version of no known form
 *  (dev) is newer than nothing and older than every release. */
export function isNewer(a: string, b: string): boolean {
  const x = parts(a)
  if (!x) return false
  const y = parts(b) ?? [0, 0, 0]
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i]
  return false
}

export const isVersion = (v: string) => parts(v) !== null

const DEFAULTS = { pollMs: 1500, giveUpMs: 180_000, refreshMs: 2 * 60_000, closeRefreshMs: 30_000, focusGapMs: 10_000, checkingMs: 2000, reload: () => { void reloadOntoNewest() } }
const options = { ...DEFAULTS }

/** Reloads the page, onto the version now running. */
export const reloadPage = () => options.reload()

/** Timings and the reload, for tests. Reset when the last reader goes. */
export function setUpdateFlowOptions(o: Partial<typeof DEFAULTS>): void {
  for (const [k, v] of Object.entries(o)) if (v !== undefined) Object.assign(options, { [k]: v })
}

const EMPTY: UpdateFlow = { status: null, none: false, readError: '', busy: null, error: '', failed: false, rollbackFailed: false, waiting: null, notStarted: null }
let flow: UpdateFlow = EMPTY
const listeners = new Set<() => void>()
/** Bumped on reset, so an answer to a forgotten request is dropped. */
let gen = 0
/** The version an install or rollback is going to. */
let target: string | null = null
/** The version an install or rollback under way goes to, when known. */
export const installTarget = (): string | null => target
/** The install or rollback was started on this page, not by the server. */
let asked = false
let lastState: UpdateState = 'idle'
/** The app was asked to reopen after a relaunch install, once. */
let reopenAsked = false
let follow: { timer: number; from: string } | null = null
let refresh: number | null = null
/** How often the refresh reads now (refreshMs, or closeRefreshMs). */
let refreshEvery = 0
/** Settings, Updates sections open (watchUpdatesClosely). */
let closely = 0
let waitRun: object | null = null
/** When the status was last asked for, so focus and visibility do not ask
 *  again within focusGapMs. */
let lastRead = 0
/** A re-read pending while the server's check runs. */
let checkingTimer: number | null = null
let checkingReads = 0
let detach: (() => void) | null = null

const sleep = (ms: number) => new Promise(r => setTimeout(r, ms))
const errText = (e: unknown) => String((e as Error)?.message ?? e)

function set(patch: Partial<UpdateFlow>): void {
  flow = { ...flow, ...patch }
  if (flow.notStarted && (!another() || flow.waiting?.timedOut)) flow = { ...flow, notStarted: null }
  for (const fn of [...listeners]) fn()
  settle()
}

/** Set before the reload after an install or rollback the person started
 *  on this page: the version it went to. The page that loads takes it to
 *  reopen the app's window, when the update changed it (afterUpdate.ts). */
const REOPEN_KEY = 'ade-reopen-after-update'

/** A reload waiting for text not saved in the Library: what calls it off. */
let heldReload: (() => void) | null = null
/** The same for the window's reopen after an update that changed it. */
let heldReopen: (() => void) | null = null

function reloadOnNewVersion(): void {
  if (asked && target) { try { sessionStorage.setItem(REOPEN_KEY, target) } catch { /* reopened by hand */ } }
  // Nobody pressed anything just now: text not saved in the Library holds
  // the reload, with no question, until it is saved or discarded.
  if (heldReload) return
  if (unsavedPath() === null) { options.reload(); return }
  heldReload = whenSaved(() => { heldReload = null; options.reload() })
  set({ waiting: { version: target, from: '', timedOut: false, ...flow.waiting, held: true } })
}

/** Whether this page loaded after an install or rollback of `version` that
 *  the person started; true once only. */
export function takeReopenRequest(version: string): boolean {
  let v: string | null = null
  try {
    v = sessionStorage.getItem(REOPEN_KEY)
    sessionStorage.removeItem(REOPEN_KEY)
  } catch { return false }
  return !!v && bare(v) === bare(version)
}

function waitFor(version: string | null, from: string): void {
  if (!flow.waiting) set({ waiting: { version, from, timedOut: false } })
}

function apply(s: UpdatesStatus): void {
  // An install that ends in an error failed; one under way again has not.
  const was = lastState
  const ran = flow.status?.current.version
  const failed = s.state === 'error' ? flow.failed || UNDER_WAY.has(was) || was === 'restarting' : UNDER_WAY.has(s.state) ? false : flow.failed
  lastState = s.state
  // The server says which version is going in, which can be another than
  // this page offers: someone else picked it, or a newer one came out.
  if (s.installing) target = s.installing
  set({ status: s, readError: '', failed })
  armRefresh()
  // A check the server is running (one this read started, say): read again
  // shortly for its answer, a bounded number of times.
  if (s.state === 'checking' && checkingTimer === null && checkingReads < 15) {
    checkingReads++
    checkingTimer = window.setTimeout(() => { checkingTimer = null; read(false) }, options.checkingMs)
  } else if (s.state !== 'checking') checkingReads = 0
  // A restart quick enough to fall between two reads: the server already
  // runs the version being installed.
  if (target && s.state === 'idle' && bare(s.current.version) === bare(target)) { reloadOnNewVersion(); return }
  // Another version runs than the one this page was loaded from: an update
  // started elsewhere came and went between two reads.
  if (ran && !flow.waiting && bare(s.current.version) !== bare(ran)) { target = s.current.version; reloadOnNewVersion(); return }
  // In place, and runs once the app reopens: asked for at once when the
  // person started it here; otherwise Settings offers Reopen now.
  if (s.state === 'relaunch') {
    // Text typed in the Library since, not saved, holds it with no
    // question; Reopen now asks.
    if (asked && !reopenAsked) { reopenAsked = true; heldReopen = whenSaved(() => { heldReopen = null; void reopenApp() }) }
    return
  }
  // An install the server started on its own is followed the same way.
  if (!target && s.latest && (UNDER_WAY.has(s.state) || s.state === 'restarting')) target = s.latest.version
  if (s.state === 'restarting') waitFor(target, s.current.version)
}

/** Starts or stops following an install, and waiting for the restart, as
 *  the state asks. Once the download is in hand, the server not answering
 *  means it is restarting; during the download it is taken for a passing
 *  failure and read again. */
function settle(): void {
  const following = !!flow.status && UNDER_WAY.has(flow.status.state) && !flow.waiting
  if (following && !follow) {
    const my = gen
    const from = flow.status!.current.version
    const timer = window.setInterval(() => {
      updatesApi.status()
        .then(s => { if (my === gen && follow?.timer === timer && s) apply(s) })
        .catch(() => { if (my === gen && follow?.timer === timer && lastState !== 'downloading') waitFor(target, from) })
    }, options.pollMs)
    follow = { timer, from }
  } else if (!following && follow) {
    window.clearInterval(follow.timer)
    follow = null
  }
  if (!flow.waiting || flow.waiting.timedOut) { waitRun = null; return }
  if (waitRun) return
  const run = {}
  waitRun = run
  const w = flow.waiting
  const until = Date.now() + options.giveUpMs
  const arrived = (v: string) => (w.version ? bare(v) === bare(w.version) : bare(v) !== bare(w.from))
  void (async () => {
    while (waitRun === run && Date.now() < until) {
      await sleep(options.pollMs)
      if (waitRun !== run) return
      try {
        const res = await fetch('/api/version')
        const b = res.ok ? await res.json() as { version?: string } : null
        if (waitRun === run && b?.version && arrived(b.version)) { reloadOnNewVersion(); return }
      } catch { /* still restarting */ }
    }
    if (waitRun === run) { waitRun = null; set({ waiting: { ...w, timedOut: true } }) }
  })()
}

function read(first: boolean): void {
  const my = gen
  lastRead = Date.now()
  updatesApi.status()
    .then(s => {
      if (my !== gen) return
      if (s) apply(s)
      else set({ none: true })
    })
    .catch(e => { if (my === gen && first) set({ readError: errText(e) }) })
}

const idle = () => !flow.none && !flow.busy && !follow && !flow.waiting

/** An update that installs by itself once the Studio is idle: what it
 *  waits for comes and goes as programs start and end. */
const installsWhenIdle = (s: UpdatesStatus | null) =>
  !!s && s.policy.install === 'auto' && !!s.available && s.canInstall && !UNDER_WAY.has(s.state) && s.state !== 'restarting' && s.state !== 'relaunch'

/** The status is read every refreshMs; every closeRefreshMs while Settings,
 *  Updates is open on an update that installs by itself, so that what it
 *  waits for follows (the server looks every 30 s). The same timer, set
 *  again when the period changes. */
function armRefresh(): void {
  if (!detach) return
  const every = closely > 0 && installsWhenIdle(flow.status) ? options.closeRefreshMs : options.refreshMs
  if (refresh !== null && every === refreshEvery) return
  if (refresh !== null) window.clearInterval(refresh)
  refreshEvery = every
  refresh = window.setInterval(() => { if (idle() && document.visibilityState !== 'hidden') read(false) }, every)
}

/** Settings, Updates is open: the status is read more often while an
 *  update waits to install by itself. Returns the undo. */
export function watchUpdatesClosely(): () => void {
  closely++
  armRefresh()
  return () => { closely--; armRefresh() }
}

function start(): void {
  read(true)
  // Shown again (unhidden, woken, switched back to): read now.
  const onShow = () => {
    if (document.visibilityState !== 'hidden' && idle() && Date.now() - lastRead >= options.focusGapMs) read(false)
  }
  const onCheck = () => { if (!flow.none && !flow.status?.adminsOnly && !flow.busy) void updateActions.check() }
  // A page with an update under way is already asking.
  const offBack = onServerBack(() => { if (idle() && document.visibilityState !== 'hidden') read(false) })
  document.addEventListener('visibilitychange', onShow)
  window.addEventListener('focus', onShow)
  window.addEventListener(CHECK_EVENT, onCheck)
  detach = () => {
    offBack()
    document.removeEventListener('visibilitychange', onShow)
    window.removeEventListener('focus', onShow)
    window.removeEventListener(CHECK_EVENT, onCheck)
  }
  armRefresh()
}

function reset(): void {
  gen++
  if (follow) window.clearInterval(follow.timer)
  if (refresh !== null) window.clearInterval(refresh)
  if (checkingTimer !== null) window.clearTimeout(checkingTimer)
  detach?.()
  detach = null
  follow = null
  refresh = null
  refreshEvery = 0
  checkingTimer = null
  checkingReads = 0
  lastRead = 0
  waitRun = null
  target = null
  asked = false
  reopenAsked = false
  heldReload?.()
  heldReload = null
  heldReopen?.()
  heldReopen = null
  lastState = 'idle'
  flow = EMPTY
  Object.assign(options, DEFAULTS)
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn)
  if (listeners.size === 1) start()
  return () => {
    listeners.delete(fn)
    if (listeners.size === 0) reset()
  }
}

const snapshot = () => flow

export function useUpdateFlow(): UpdateFlow {
  return useSyncExternalStore(subscribe, snapshot, snapshot)
}

/** Whether another install or rollback, this page's or anyone's, is under
 *  way: a press meanwhile starts nothing, and its progress is on the page. */
const another = () => flow.busy === 'install' || flow.busy === 'rollback' || underWay(flow)

/** Says that the picked version, or the roll back, did not start, unless the
 *  one under way goes to that version too. */
function sayNotStarted(kind: 'version' | 'rollback', version: string | null): void {
  if (version && !(target && bare(target) === bare(version))) set({ notStarted: { kind, version } })
}

/** The status after a refusal, where it says more than the refusal does: an
 *  install or rollback is under way, another version runs by now, or Update
 *  now has nothing to install any more. */
async function supersedes(updateNow: boolean): Promise<UpdatesStatus | null> {
  const s = await updatesApi.status().catch(() => null)
  if (!s) return null
  const ran = flow.status?.current.version
  const moved = !!ran && bare(s.current.version) !== bare(ran)
  return underWay({ ...EMPTY, status: s }) || moved || (updateNow && !s.available && s.state !== 'error') ? s : null
}

async function act(kind: 'check' | 'install' | 'rollback', call: () => Promise<UpdatesStatus>, picked: string | null = null): Promise<boolean> {
  set({ busy: kind, error: '', failed: false, rollbackFailed: false })
  try {
    apply(await call())
    return true
  } catch (e) {
    if (kind !== 'check') {
      target = null
      asked = false
      // Refused because someone else's is under way: that one is followed.
      const my = gen
      const s = await supersedes(kind === 'install' && !picked)
      if (my !== gen) return false
      if (s) {
        apply(s)
        if (picked && another()) sayNotStarted(kind === 'rollback' ? 'rollback' : 'version', picked)
        return false
      }
    }
    set({ error: errText(e), failed: kind !== 'check', rollbackFailed: kind === 'rollback' })
    return false
  } finally {
    set({ busy: null })
  }
}

export const updateActions = {
  check: () => act('check', updatesApi.check),
  // An install or rollback ends in a restart and a reload: text not saved
  // in the Library is asked about first, and keeping it starts nothing.
  // A terminal in use is asked about too, unless the person already said
  // yes to a question that named it (`terminalsAsked`).
  install: async (terminalsAsked = false) => {
    if (!(await leavePage())) return false
    if (!terminalsAsked && !(await askTerminalsEnd('Updating', 'Update now'))) return false
    if (another()) return false
    target = flow.status?.latest?.version ?? null
    asked = true
    return act('install', updatesApi.install)
  },
  /** A version the person picked, which may be older than the one running. */
  installVersion: async (version: string, restoreState = false, terminalsAsked = false) => {
    if (!(await leavePage())) return false
    if (!terminalsAsked && !(await askTerminalsEnd('Installing it', 'Install'))) return false
    if (another()) { sayNotStarted('version', version); return false }
    target = version
    asked = true
    return act('install', () => updatesApi.installVersion(version, restoreState), version)
  },
  /** The version the last update replaced, downloaded and installed as a
   *  picked version is, then the restart; followed as an install is. */
  rollback: async (terminalsAsked = false) => {
    if (!(await leavePage())) return false
    if (!terminalsAsked && !(await askTerminalsEnd('Rolling back', 'Roll back'))) return false
    const previous = flow.status?.previous?.version ?? null
    if (another()) { sayNotStarted('rollback', previous); return false }
    target = previous
    asked = true
    return act('rollback', updatesApi.rollback, previous)
  },
  /** Shows a policy at once, before or after it is saved. */
  showPolicy: (policy: UpdatePolicy) => {
    // A policy saved is no longer the one the first start chose.
    if (flow.status) set({ status: { ...flow.status, policy, channelFromInstall: false } })
  },
}

/** The update error shown is Roll back's: from the server's status, or from
 *  the page's own press of Roll back. */
export const rollbackFailed = (f: UpdateFlow): boolean =>
  f.error ? f.rollbackFailed : (f.status?.state === 'error' && !!f.status.rollbackFailed)
