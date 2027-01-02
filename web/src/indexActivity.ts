import { useSyncExternalStore } from 'react'
import { type IndexJob, type IndexPhase, type IndexStatus } from './api'
import { indexSynced } from './indexSynced'
import { writtenElsewhere } from './libraryCatchUp'
import { readNow, watch, type Watch } from './live'
import { plural } from './plural'

/**
 * The index's status, read once for every view that shows it: the footer's
 * index line, the status panel, Settings, Indexing, Libraries and Statistics all
 * subscribe here, so they agree. While a job runs it is read every second;
 * otherwise every 15 seconds, and not while the tab is hidden (live.ts).
 * When a job ends, a first build makes the names searchable, or the index
 * changed since the last read (its change count grew: a re-index after a
 * transfer or an upload, or a sync that found changes made outside Studio),
 * the views that read the index are told (ade-kb-changed), whatever page is
 * open. When files or labels were changed in the library the page shows, by
 * a chat's tool or in another tab (its count in writes), the views of files
 * and labels are told.
 */

const PATH = '/api/index/status'

let state: IndexStatus | null = null
const subs = new Set<() => void>()
let watching: Watch | null = null
let seen: { running: boolean; searchable: string | null; changes: number | null; writes: Record<string, number> | null; scan: boolean; read: boolean; synced: string | null } = { running: false, searchable: null, changes: null, writes: null, scan: false, read: false, synced: null }

let FAST_MS = 1000
let SLOW_MS = 15_000

/** Tests poll faster. */
export function setIndexPollingForTests(fastMs: number, slowMs: number): void { FAST_MS = fastMs; SLOW_MS = slowMs }
/** Tests start from nothing read. */
export function resetIndexStatusForTests(): void { state = null; seen = { running: false, searchable: null, changes: null, writes: null, scan: false, read: false, synced: null } }

function notify(): void { for (const fn of subs) fn() }

function take(s: IndexStatus): void {
  const searchable = s.job?.searchableAt ?? null
  const changes = typeof s.changes === 'number' ? s.changes : null
  // A count that differs from the last one read, either way: a server
  // that restarted counts from 0 again.
  const counted = changes !== null && seen.changes !== null && changes !== seen.changes
  const changed = (seen.running && !s.running) || (!!searchable && searchable !== seen.searchable) || counted
  // A scan begins between two readings of a page that was not told: read once
  // more now, so its first count shows, and go on at the running job's pace.
  const scanStarted = !!s.scan && !seen.scan
  // A sync ended since the last reading (a timed one, or one asked for
  // elsewhere): what it found of a library's folders shows in the lists of
  // libraries only, so their views read them again (indexSynced.ts). Not
  // at the first reading, which the views made as they opened.
  const synced = s.lastSweepAt ?? null
  const syncEnded = seen.read && !!synced && synced !== seen.synced
  const writes = s.writes ?? null
  const before = seen.writes
  const written = writes && before ? [...new Set([...Object.keys(writes), ...Object.keys(before)])].filter(id => writes[id] !== before[id]) : []
  seen = { running: s.running, searchable, changes, writes, scan: !!s.scan, read: true, synced }
  state = s
  // A scan runs before the job exists; read it at the pace of a running job.
  watching?.every(s.running || s.scan ? FAST_MS : SLOW_MS)
  if (changed) window.dispatchEvent(new Event('ade-kb-changed'))
  writtenElsewhere(written, changed)
  if (syncEnded) indexSynced()
  if (scanStarted) void readNow<IndexStatus>(PATH).then(s2 => { if (s2) take(s2) }).catch(() => {})
  notify()
}

/** Read the status now; resolves to it (or the last one, on a failure). */
export async function refreshIndexStatus(): Promise<IndexStatus | null> {
  try {
    const s = await readNow<IndexStatus>(PATH)
    // With nobody watching, the reading goes nowhere else.
    if (!watching) take(s)
  } catch { notify() /* the next read */ }
  return state
}

/** After starting or stopping something: read now, and at the pace of what
 *  it says. */
export function kickIndexStatus(): void { void refreshIndexStatus() }

function subscribe(fn: () => void): () => void {
  subs.add(fn)
  watching ??= watch<IndexStatus>(PATH, state?.running || state?.scan ? FAST_MS : SLOW_MS, take, notify)
  return () => {
    subs.delete(fn)
    if (!subs.size) { watching?.stop(); watching = null }
  }
}

export function useIndexStatus(): IndexStatus | null {
  return useSyncExternalStore(subscribe, () => state)
}

// ---- what to say about it ----

export type Tone = 'info' | 'success' | 'warning' | 'error' | 'muted'

export interface IndexSummary {
  tone: Tone
  pulse: boolean
  /** The short line: the footer, the status panel, a tile. */
  text: string
  /** The same in a few letters, for the line at the foot of the one sidebar (footLine.ts). */
  brief: string
  /** The job or condition behind it, in a sentence. */
  detail: string | null
  /** How far the job has come, 0 to 100, or null when not known. */
  percent: number | null
  running: boolean
}

const SHORT: Record<IndexPhase['id'], string> = { names: 'names', documents: 'documents', text: 'text', meaning: 'meaning' }

/** What each phase is doing, in the words a person reads in the footer. */
const STAGE: Record<IndexPhase['id'], string> = { names: 'file names', documents: 'finding documents', text: 'reading file contents', meaning: 'search by meaning' }

/** The phase a job is in now, if any. */
export function currentPhase(job: IndexJob | null | undefined): IndexPhase | null {
  return job?.phases?.find(p => p.state === 'running') ?? null
}

/** About how long one of each phase's units takes, in milliseconds, as
 *  measured on a build of 5,232 folders, 65,472 files and 1,320 documents:
 *  a folder named, a document converted, a folder's text read, a passage
 *  given meaning. Only their ratios matter. */
const UNIT_MS: Record<IndexPhase['id'], number> = { names: 0.67, documents: 14.8, text: 1.9, meaning: 3 }
/** For a phase that has not counted its work yet: documents and passages
 *  a folder gives, as in that build. */
const DOCUMENTS_PER_FOLDER = 0.25
const PASSAGES_PER_FOLDER = 10

/** The share of a job each phase is, by its own count of work (folders,
 *  documents, passages) times how long one takes, so the bar moves as fast
 *  as the work does whatever the tree holds. A phase that has not counted
 *  yet is estimated from the folders. */
function phaseCosts(phases: IndexPhase[]): number[] {
  const folders = phases.find(p => p.id === 'names')?.total || 0
  return phases.map(p => {
    // Running or not, a phase still counting its work is estimated from the
    // folders: counted as nothing, it would let the bar run to the end of
    // the phase before it.
    let units = p.total > 0 ? p.total : 0
    if (!units && p.state !== 'done') {
      units = p.id === 'text' ? folders : p.id === 'meaning' ? folders * PASSAGES_PER_FOLDER : p.id === 'documents' ? folders * DOCUMENTS_PER_FOLDER : 0
    }
    return Math.max(units * (UNIT_MS[p.id] ?? 1), 1)
  })
}

/** The highest each job has shown: a phase that counts its work late can
 *  make the estimate fall, and a bar going back reads as a fault. */
const shown = new Map<string, number>()

/** How far a job has come, each phase weighted by the time its work takes. */
export function jobPercent(job: IndexJob | null | undefined): number | null {
  const phases = (job?.phases ?? []).filter(p => p.state !== 'skipped')
  if (!phases.length) return null
  const costs = phaseCosts(phases)
  let sum = 0
  let all = 0
  phases.forEach((p, i) => {
    all += costs[i]
    if (p.state === 'done') sum += costs[i]
    else if (p.state === 'running' && p.total > 0) sum += costs[i] * Math.min(1, p.done / p.total)
  })
  let pct = Math.min(99, Math.round((sum / all) * 100))
  if (phases.every(p => p.state === 'done')) pct = 100
  if (job?.id != null) {
    const key = `${job.id}:${job.startedAt}`
    pct = Math.max(pct, shown.get(key) ?? 0)
    shown.set(key, pct)
    if (shown.size > 20) shown.delete(shown.keys().next().value as string)
  }
  return pct
}

/** The running phase as a short line: "meaning 21%". Meaning's vectors are
 *  written to the index after its passages are counted to the end, a count
 *  of its own that would read as the percent starting over. */
export function phaseLine(job: IndexJob | null | undefined): string | null {
  const ph = currentPhase(job)
  if (!ph) return null
  if (ph.id === 'meaning' && ph.step === 'write') return 'meaning, writing to the index'
  return `${SHORT[ph.id]}${ph.total > 0 ? ` ${Math.min(100, Math.round((ph.done / ph.total) * 100))}%` : ''}`
}

/** `files` is the count of the library selected; `of` names it when it is
 *  not the main library, so the line does not pass one library's count off
 *  as another's. */
export function indexSummary(s: IndexStatus | null, files?: number, of?: string): IndexSummary {
  const base = { pulse: false, detail: null, percent: null, running: false }
  if (!s) return { ...base, tone: 'muted', text: 'Index loading', brief: 'Index loading' }
  const job = s.job ?? null
  if (job) {
    const ph = currentPhase(job)
    const pct = jobPercent(job)
    const what = job.kind === 'delete' ? 'Deleting the index' : job.kind === 'move' ? 'Moving the index' : job.kind === 'extdb' ? "Writing GUFI's format" : 'Indexing'
    // The whole job's share, so the number never drops back as a phase ends,
    // then what it is doing now.
    // The percent is always shown when there is one, so it matches the bar.
    const text = ph
      ? `${what}${pct != null ? ` ${pct}%` : ''}: ${STAGE[ph.id]}`
      : `${what}${pct != null ? ` ${pct}%` : '…'}`
    const doing = job.kind === 'delete' ? 'Deleting index' : job.kind === 'move' ? 'Moving index' : job.kind === 'extdb' ? 'Converting index' : 'Indexing'
    return { tone: 'info', pulse: true, text, brief: `${doing}${pct != null ? ` ${pct}%` : ''}`, detail: job.label ?? null, percent: pct, running: true }
  }
  if (s.scan) {
    const text = typeof s.scan.folders === 'number' ? `Looking for changes: ${s.scan.folders.toLocaleString()} folders checked` : 'Looking for changes'
    return { ...base, tone: 'info', pulse: true, text, brief: 'Syncing', detail: 'Looking for what changed since the last sync.', running: true }
  }
  if (s.running || (s.queued?.length ?? 0) > 0) return { ...base, tone: 'info', pulse: true, text: 'Indexing…', brief: 'Indexing', running: true }
  if (s.lastError) return { ...base, tone: 'warning', text: 'Index needs attention', brief: 'Index error', detail: s.lastError }
  if (s.incomplete) {
    return { ...base, tone: 'warning', text: 'Index incomplete', brief: 'Index incomplete',
      detail: s.lastBuild?.state === 'cancelled' ? 'The last build was stopped before it finished. Update the index to finish it.' : 'The last build did not finish. Update the index to finish it.' }
  }
  if (s.indexed === false) return { ...base, tone: 'muted', text: 'Not indexed', brief: 'Not indexed', detail: 'Build the index under Settings, Indexing, Libraries.' }
  return { ...base, tone: 'success', text: files != null ? `${plural(files, 'file')} indexed${of ? ` in ${of}` : ''}` : 'Indexed', brief: 'Indexed' }
}

/** A duration as people read it: 850 ms, 12 s, 4 min 12 s, 1 h 3 min. */
export function fmtDuration(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms)) return ''
  if (ms < 1000) return `${Math.max(0, Math.round(ms))} ms`
  const s = ms / 1000
  if (s < 60) return `${s < 10 ? s.toFixed(1) : Math.round(s)} s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m} min ${Math.round(s - m * 60)} s`
  return `${Math.floor(m / 60)} h ${m % 60} min`
}

/** The time a running job has taken so far. */
export function elapsed(job: IndexJob | null | undefined, now = Date.now()): number | null {
  const from = job?.runningAt ?? job?.startedAt
  return from ? Math.max(0, now - Date.parse(from)) : null
}

/** One line on a finished job's phases: "names 0.1 s, text 1 min 5 s, …". */
export function phaseTimes(job: IndexJob | null | undefined): string {
  return (job?.phases ?? []).filter(p => p.ms != null).map(p => `${SHORT[p.id]} ${fmtDuration(p.ms)}`).join(', ')
}
