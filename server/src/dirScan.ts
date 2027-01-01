import fs from 'node:fs'
import fsp from 'node:fs/promises'
import path from 'node:path'
import { isMainThread, parentPort, Worker, workerData } from 'node:worker_threads'
import { lockedEntry, type Locked } from './indexModes.js'

/**
 * Each folder's latest change under a root: the folder's own time and the
 * newest of the files directly in it, keyed by its path below the root ('' for
 * the root itself), as the background sync records them. Every folder and
 * file is taken, dot names too, as gufi_dir2index indexes them, except the
 * folders `exclude` and `skip` name and the Studio's own staging folders.
 *
 * The walk runs on a worker thread with synchronous calls. The sync asked for
 * every folder and every file one await at a time on the server's own thread,
 * which took 22 to 47 s for a tree of 449,000 folders and 1.5 million files;
 * the same walk with synchronous calls takes about 6 s, and on a worker thread
 * it holds nothing else up.
 */
export function scanLatest(root: string, exclude: Iterable<string>): Promise<Map<string, number>> {
  return scanLatestDetail(root, exclude).then(r => r.latest)
}

/** The same, with the folders that could not be listed for want of
 *  permission (EPERM, which macOS answers where its privacy settings have
 *  not let the app in, or EACCES), by their path below the root. Their
 *  content is left out of the scan, as it is of the index. `locked` are the
 *  folders whose owner may not write them, which gufi_dir2index needs help
 *  with (indexModes.ts); `skip` adds names it passes over that the scan
 *  does not name in `exclude`. */
export function scanLatestDetail(root: string, exclude: Iterable<string>, skip: Iterable<string> = []): Promise<{ latest: Map<string, number>; ctime: Map<string, number>; files: Map<string, number>; denied: string[]; locked: Locked[] }> {
  const done = (r: Walked) => ({ latest: new Map(r.pairs), ctime: new Map(r.ctimes), files: new Map(r.files), denied: r.denied, locked: r.locked })
  return new Promise(resolve => {
    let worker: Worker
    try {
      // The process's own flags, less those a worker refuses (--input-type,
      // --eval) or should not repeat (--test); a loader such as tsx stays.
      const execArgv = process.execArgv.filter(a => !/^--(input-type|eval|print|test)\b/.test(a))
      worker = new Worker(new URL(import.meta.url), { workerData: { dirScan: true, root, exclude: [...exclude], skip: [...skip] }, execArgv })
    } catch {
      // No worker here (a test runner, say): the same walk, on this thread.
      resolve(done(walk(root, new Set(exclude), new Set(skip))))
      return
    }
    worker.once('message', (r: Walked) => resolve(done(r)))
    worker.once('error', () => resolve(done(walk(root, new Set(exclude), new Set(skip)))))
  })
}

interface Walked { pairs: [string, number][]; ctimes: [string, number][]; files: [string, number][]; denied: string[]; locked: Locked[] }

/** The Studio's own in-progress folders (staging.go): nothing lists, reads
 *  or indexes what is in them. */
function stagingName(name: string): boolean {
  if (!name.startsWith('.')) return false
  const n = name.toLowerCase()
  return n.startsWith('.studio-upload-') || n.startsWith('.studio-transfer-')
}

/** What Finder writes in a folder it shows: counted, not timed, so opening a
 *  folder in Finder does not have the next sync read it again. */
const FINDER_FILES = new Set(['.DS_Store', '.localized'])

function walk(root: string, exclude: Set<string>, skip: Set<string>): Walked {
  const out: [string, number][] = []
  const ctimes: [string, number][] = []
  const files: [string, number][] = []
  const denied: string[] = []
  const locked: Locked[] = []
  const passOver = new Set([...exclude, ...skip])
  const visit = (abs: string, rel: string) => {
    let entries: fs.Dirent[]
    try { entries = fs.readdirSync(abs, { withFileTypes: true }) } catch (e) {
      const code = (e as NodeJS.ErrnoException).code
      if (code === 'EPERM' || code === 'EACCES') denied.push(rel)
      return
    }
    let latest = 0
    let ctime = 0
    try {
      const st = fs.statSync(abs, { throwIfNoEntry: false })
      latest = st?.mtimeMs ?? 0
      ctime = Math.floor(st?.ctimeMs ?? 0)
      const l = st && lockedEntry(abs, rel, st.mode, entries, passOver)
      if (l) locked.push(l)
    } catch { /* gone */ }
    const dirs: fs.Dirent[] = []
    let count = 0
    for (const e of entries) {
      if (e.isDirectory()) { if (!passOver.has(e.name) && !stagingName(e.name)) dirs.push(e); continue }
      count++
      if (FINDER_FILES.has(e.name)) continue
      try {
        const s = fs.statSync(path.join(abs, e.name), { throwIfNoEntry: false })
        if (s && s.mtimeMs > latest) latest = s.mtimeMs
        if (s) ctime = Math.max(ctime, Math.floor(s.ctimeMs))
      } catch { /* unreadable: as gone */ }
    }
    out.push([rel, Math.floor(latest)])
    ctimes.push([rel, ctime])
    files.push([rel, count])
    for (const d of dirs) visit(path.join(abs, d.name), rel ? `${rel}/${d.name}` : d.name)
  }
  visit(root, '')
  return { pairs: out, ctimes, files, denied, locked }
}

if (!isMainThread && (workerData as { dirScan?: boolean } | null)?.dirScan) {
  const { root, exclude, skip } = workerData as { root: string; exclude: string[]; skip: string[] }
  parentPort!.postMessage(walk(root, new Set(exclude), new Set(skip)))
}

/** `covers` are the changed folders a step brings up to date (mergeSyncSteps). */
export interface SyncStep { rel: string; alone: boolean; covers?: string[] }

/**
 * What a sync indexes again, from the folders whose own files changed,
 * sorted. A folder that has an index is indexed alone, since the folders in
 * it keep theirs and are listed themselves when they changed; a folder with
 * no index yet is indexed with everything in it.
 */
export function syncSteps(changed: string[], hasIndex: (rel: string) => boolean): SyncStep[] {
  const steps: SyncStep[] = []
  const whole: string[] = []
  for (const rel of changed) {
    if (whole.some(w => rel.startsWith(`${w}/`))) continue
    const alone = hasIndex(rel)
    if (!alone) whole.push(rel)
    steps.push({ rel, alone })
  }
  return steps
}

/** What a sync's jobs cost, in thousandths of a one-folder job's fixed cost
 *  (sweep.go's syncJobCost). */
const SYNC_JOB_COST = 1000
const SYNC_FOLDER_COST = 50
const SYNC_FILE_COST = 40

/**
 * MergeSyncSteps (sweep.go): one job over a subtree whose steps one by one
 * cost more than a job over all of it, as when an untar or a checkout
 * changed every folder in it; a lone change stays a step of its own. The
 * costs are rough, so a merge must save more than a job. `files` is how
 * many files each folder the scan found holds. Never at the top, nor over a
 * folder the scan could not read, which a job over it would drop.
 */
export function mergeSyncSteps(steps: SyncStep[], files: Map<string, number>, denied: string[]): SyncStep[] {
  if (steps.length < 2) return steps.map(st => ({ ...st, covers: [st.rel] }))
  const parentOf = (rel: string) => { const j = rel.lastIndexOf('/'); return j < 0 ? '' : rel.slice(0, j) }
  const keep = new Set<string>()
  for (const d of denied) for (let p = d; p; ) { p = parentOf(p); keep.add(p) }
  const stepAt = new Map(steps.map(st => [st.rel, st]))
  const whole = new Map<string, number>()
  const split = new Map<string, number>()
  const has = new Set<string>()
  const merge = new Set<string>()
  const depth = (rel: string) => (rel ? rel.split('/').length : 0)
  for (const rel of [...files.keys()].sort((a, b) => depth(b) - depth(a))) {
    const own = SYNC_FOLDER_COST + SYNC_FILE_COST * (files.get(rel) ?? 0)
    const w = (whole.get(rel) ?? 0) + own
    let s = split.get(rel) ?? 0
    const st = stepAt.get(rel)
    if (st) { has.add(rel); s = st.alone ? s + SYNC_JOB_COST + own : SYNC_JOB_COST + w }
    if (has.has(rel) && rel && !keep.has(rel) && 2 * SYNC_JOB_COST + w < s) { merge.add(rel); s = SYNC_JOB_COST + w }
    whole.set(rel, w)
    split.set(rel, s)
    const p = parentOf(rel)
    if (rel && files.has(p)) {
      whole.set(p, (whole.get(p) ?? 0) + w)
      split.set(p, (split.get(p) ?? 0) + s)
      if (has.has(rel)) has.add(p)
    }
  }
  const topOf = (rel: string) => {
    let top: string | null = null
    for (let p = rel; p; p = parentOf(p)) if (merge.has(p)) top = p
    return top
  }
  const out: SyncStep[] = []
  const jobs = new Map<string, SyncStep>()
  for (const st of steps) {
    const top = files.has(st.rel) ? topOf(st.rel) : null
    if (top === null) { out.push({ ...st, covers: [st.rel] }); continue }
    let job = jobs.get(top)
    if (!job) { job = { rel: top, alone: false, covers: [] }; jobs.set(top, job); out.push(job) }
    job.covers!.push(st.rel)
  }
  return out
}

/** Where the ctimes of the sync state file `state` are kept. */
export const ctimePath = (state: string) => `${state.replace(/\.json$/, '')}-ctime.json`

/**
 * Each folder's newest ctime as a sync last recorded it, kept beside the
 * sync's state file (ctimes.go). The sync compares mtimes, which a copy that
 * keeps them (cp -p or scp -p onto an existing file) or touch can set back;
 * a write always moves the ctime. Until a sync or build records them, the
 * sync compares mtimes alone, so the first one after an upgrade does not
 * take every folder copied with its times kept for changed.
 */
export class Ctimes {
  readonly path: string
  private saved: Record<string, number> | null = null

  constructor(state: string) {
    this.path = ctimePath(state)
    try {
      const m = JSON.parse(fs.readFileSync(this.path, 'utf8'))
      if (m && typeof m === 'object' && !Array.isArray(m)) this.saved = m
    } catch { /* none recorded yet */ }
  }

  get recorded(): boolean { return this.saved !== null }

  /** Whether a folder's ctime in the scan is newer than recorded. */
  moved(rel: string, ctime: number): boolean {
    return this.saved !== null && (this.saved[rel] ?? 0) < ctime
  }

  /** Records the scan's ctimes. A folder `keep` names keeps its recorded one
   *  (none, when it had none), so a folder whose sync failed is looked at
   *  again; so does one the scan could not read. */
  async save(ctime: Map<string, number>, denied: string[], keep?: (rel: string) => boolean): Promise<void> {
    const next: Record<string, number> = {}
    for (const [rel, v] of ctime) {
      if (keep?.(rel)) {
        if (this.saved?.[rel] !== undefined) next[rel] = this.saved[rel]
      } else next[rel] = v
    }
    for (const [rel, v] of Object.entries(this.saved ?? {})) {
      if (!ctime.has(rel) && denied.some(d => !d || rel === d || rel.startsWith(`${d}/`))) next[rel] = v
    }
    await fsp.mkdir(path.dirname(this.path), { recursive: true })
    await fsp.writeFile(this.path, JSON.stringify(next))
  }
}
