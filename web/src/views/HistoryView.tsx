import { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, EmptyState, IconButton, Loader, StatTile, StatTileGroup } from '@parallelworks/ui'
import { CloseIcon } from '@parallelworks/ui/icons'
import { plural } from '../plural'

/**
 * The corpus over time: pick a moment on the scrubber and the panel shows
 * the knowledge base as the index found it then, with the changes that
 * arrived at that moment listed beside it.
 *
 * The receding stack behind the panel is the older snapshots. It is a
 * borrowed metaphor and it earns its place by making the direction of
 * travel obvious: the depth is time, and the scrubber moves through it.
 *
 * Snapshots hold the census, not the bytes, so a file can be inspected as
 * a name, a size, and a date, and opened only if it still exists today.
 */

/** earlier: how many of files were last read before it was taken, in folders
 * that could not be read then. */
interface Snap { id: string; takenAt: number; files: number; bytes: number; disk: number; earlier?: number }
interface Check { at: number }
interface LevelDir { name: string; path: string; files: number; bytes: number; notRead?: boolean; asOf?: number }
interface LevelFile { name: string; path: string; size: number; mtime: number }
interface Level { available: boolean; dir?: string; dirs?: LevelDir[]; files?: LevelFile[]; totals?: { files: number; bytes: number }
  /** The folder that could not be read which dir is in, or is. */
  notRead?: { path: string; files: number; asOf?: number }
}
/** A folder that could not be read at one of two snapshots: the later one,
 * or the earlier (then), where its files are new to History (new) or the
 * later has none of them (gone). */
interface NotReadLine { path: string; files: number; asOf?: number; then?: boolean; new?: boolean; gone?: boolean }
interface Diff {
  available: boolean
  counts?: { added: number; removed: number; modified: number; renamed: number }
  added?: { path: string }[]
  removed?: { path: string }[]
  modified?: { path: string }[]
  renamed?: { from: string; to: string }[]
  /** Changes made in the Studio between the two snapshots, with who. */
  changes?: Change[]
  notRead?: NotReadLine[]
  /** How many more such folders there are than are named. */
  notReadMore?: number
  /** Files that may be in a folder that could not be read and is not named. */
  unsure?: number
}
/** One change made to the main library in the Studio (mainlib.Changed). */
interface Change { at: number; account: string; action: string; path: string; to?: string }

/** What a change did, as a verb before its path. */
const DID: Record<string, string> = {
  upload: 'uploaded', add: 'added', 'new folder': 'made the folder', 'new file': 'made', edit: 'edited', copy: 'copied',
  move: 'moved', rename: 'renamed', label: 'labeled', delete: 'deleted', 'save chat': 'saved a chat to',
  'agents.md': 'changed the instructions in', 'transfer in': 'transferred files into', 'transfer out': 'transferred out',
}
export function changeLine(c: Change): string {
  return `${c.account} ${DID[c.action] ?? c.action} ${c.path}${c.to ? ` to ${c.to}` : ''}`
}

function bytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(0)} KB`
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`
  return `${(n / 1024 ** 3).toFixed(2)} GB`
}

function when(ts: number, long = false): string {
  const d = new Date(ts * 1000)
  return d.toLocaleString(undefined, long
    ? { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }
    : { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

/** The day files were last read, with the year where it is not this one. */
function day(ts: number): string {
  const d = new Date(ts * 1000)
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', ...(d.getFullYear() === new Date().getFullYear() ? {} : { year: 'numeric' }) })
}

const asOf = (ts?: number) => ts ? `as of ${day(ts)}` : 'as last known'

/** What is said of a folder that could not be read, at a level in it. */
export function notReadNote(n: { path: string; files: number; asOf?: number }, dir: string): string {
  const what = n.path === dir ? 'This folder' : `This folder is in ${n.path}, which`
  return `${what} could not be read when the snapshot was taken. ${n.files
    ? `Its files are shown ${asOf(n.asOf)}.` : 'None of its files are known from before.'}`
}

/** The folders a comparison cannot tell the changes of. */
function NotReadLines({ diff, onDir }: { diff: Diff; onDir: (path: string) => void }) {
  const all = diff.notRead ?? []
  const more = diff.notReadMore ?? 0
  const unsure = diff.unsure ?? 0
  const groups: [string, string, NotReadLine[], (n: NotReadLine) => string][] = [
    ['Could not be read', 'What changed in these folders is not known, so nothing of theirs is counted as removed.',
      all.filter(n => !n.then), n => `${plural(n.files, 'file')} ${asOf(n.asOf)}`],
    ['Could not be read before', 'The snapshot before could not read these folders, so their changes may be older than it.',
      all.filter(n => n.then), n => n.new ? `${plural(n.files, 'file')}, not counted as added` : `${plural(n.files, 'file')} ${asOf(n.asOf)}${n.gone ? ', none there now' : ''}`],
  ]
  return (
    <>
      {groups.filter(([, , list]) => list.length).map(([label, hint, list, meta]) => (
        <div key={label} className="hist-changes hist-unread">
          <p className="hist-change-label">{label}</p>
          <p className="muted hist-hint">{hint}</p>
          {list.map(n => (
            <div key={n.path} className="ov-row" onClick={() => onDir(n.path)}>
              <span className="ov-row-path">{n.path}/</span>
              <span className="ov-row-meta">{meta(n)}</span>
            </div>
          ))}
        </div>
      ))}
      {more > 0 && <p className="muted hist-hint">and {plural(more, 'more folder')} that could not be read</p>}
      {unsure > 0 && (
        <p className="muted hist-hint">
          {plural(unsure, 'file')} {unsure === 1 ? 'is' : 'are'} not counted as added or removed: more folders could not be read than a snapshot names, and {unsure === 1 ? 'it' : 'they'} may be in one of those.
        </p>
      )}
    </>
  )
}

export function HistoryView({ onOpen }: { onOpen: (path: string) => void }) {
  const [snaps, setSnaps] = useState<Snap[] | null>(null)
  const [stored, setStored] = useState(0)
  const [checks, setChecks] = useState<Check[]>([])
  const [idx, setIdx] = useState(0)
  const [dir, setDir] = useState('')
  const [level, setLevel] = useState<Level | null>(null)
  const [diff, setDiff] = useState<Diff | null>(null)
  const [busy, setBusy] = useState(false)
  // Why no snapshot is taken now, and why the last one asked for was not.
  const [waits, setWaits] = useState('')
  const [failed, setFailed] = useState('')

  const load = useCallback(() => fetch('/api/kb/history')
    .then(r => r.json())
    .then((d: { snapshots?: Snap[]; storedBytes?: number; checks?: Check[]; waits?: string }) => {
      const list = d.snapshots ?? []
      setSnaps(list)
      setStored(d.storedBytes ?? 0)
      setChecks(d.checks ?? [])
      setWaits(d.waits ?? '')
      setIdx(Math.max(0, list.length - 1))
    })
    .catch(() => setSnaps([])), [])

  useEffect(() => { load() }, [load])

  const current = snaps && snaps.length > 0 ? snaps[Math.min(idx, snaps.length - 1)] : null

  // Each pick clears what the last one showed, so the panels never show one
  // pass's contents or changes under another's date, and an answer that
  // arrives after a newer pick is dropped.
  useEffect(() => {
    if (!current) return
    const ctl = new AbortController()
    setLevel(null)
    fetch(`/api/kb/history/level?id=${current.id}&dir=${encodeURIComponent(dir)}`, { signal: ctl.signal })
      .then(r => r.json()).then(setLevel).catch(() => { if (!ctl.signal.aborted) setLevel(null) })
    return () => ctl.abort()
  }, [current, dir])

  useEffect(() => {
    setDiff(null)
    if (!snaps || !current || idx === 0) return
    const ctl = new AbortController()
    fetch(`/api/kb/history/diff?from=${snaps[idx - 1].id}&to=${current.id}`, { signal: ctl.signal })
      .then(r => r.json()).then(setDiff).catch(() => { if (!ctl.signal.aborted) setDiff(null) })
    return () => ctl.abort()
  }, [snaps, current, idx])

  // Arrow keys travel through time, which is the whole point of a scrubber.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!snaps) return
      if (e.key === 'ArrowUp') { setIdx(i => Math.min(snaps.length - 1, i + 1)); e.preventDefault() }
      if (e.key === 'ArrowDown') { setIdx(i => Math.max(0, i - 1)); e.preventDefault() }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [snaps])

  const capture = async () => {
    setBusy(true)
    try {
      setFailed('')
      const res = await fetch('/api/kb/history/capture', { method: 'POST' })
      if (!res.ok) {
        const body = await res.json().catch(() => null) as { error?: string } | null
        setFailed(body?.error ?? 'No snapshot was taken.')
      }
      await load()
    } catch {
      setFailed('No snapshot was taken: the Studio did not answer.')
    } finally { setBusy(false) }
  }

  // Deleting the newest snapshot of a live corpus is not an error: the
  // reload's visit captures a fresh one, so the timeline stays truthful.
  const remove = (id: string) =>
    fetch(`/api/kb/history/snapshot?id=${id}`, { method: 'DELETE' }).then(load)

  const pruneTo = (keep: number) =>
    fetch('/api/kb/history/prune', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ keep }),
    }).then(load)

  const crumbs = useMemo(() => {
    const parts = dir ? dir.split('/') : []
    return parts.map((p, i) => ({ name: p, path: parts.slice(0, i + 1).join('/') }))
  }, [dir])

  const notTaken = failed || waits

  if (snaps === null) return <div className="hist-view"><Loader size={24} label="Loading history…" /></div>

  if (snaps.length === 0) {
    return (
      <div className="hist-view">
        <EmptyState className="hist-empty" title="No history yet"
          description={<>
            A snapshot is recorded after each index pass, and the timeline needs at least one to start.
            Snapshots hold the list of files with their sizes and dates, not their contents.
            {notTaken && <span className="hist-wait" role="status">{notTaken}</span>}
          </>}
          action={<Button variant="primary" loading={busy} onClick={() => void capture()}>{busy ? 'Capturing…' : 'Capture the first snapshot'}</Button>} />
      </div>
    )
  }

  const changed = diff?.counts
    ? diff.counts.added + diff.counts.modified + diff.counts.renamed + diff.counts.removed
    : 0

  // The body is built from the same pieces as the Stats page (card ov-list
  // sections, 13px h3 headings, ov-row rows) so it matches the rest of the
  // app by construction; only the layout grid and the timeline ticks are
  // this view's own.
  return (
    <div className="hist-view">
      <p className="muted view-note hist-note">
        Snapshots record the file list with sizes and dates, not file contents, so opening a file here shows it as it is today.
      </p>

      <StatTileGroup className="hist-tiles">
        <StatTile value={snaps.length} label={`${snaps.length === 1 ? 'snapshot' : 'snapshots'} · ${bytes(stored)} on disk`} />
        <StatTile value={current!.files} label={current!.earlier
          ? `files at this point, ${current!.earlier.toLocaleString()} of them last read earlier` : 'files at this point'} />
        <StatTile value={bytes(current!.bytes)} label="corpus size then" />
        <StatTile value={idx === 0 ? '—' : diff?.counts ? changed : '…'} label="changes in this pass" />
      </StatTileGroup>

      <div className="hist-main">
        <section className="card ov-list">
          <div className="hist-head-row">
            <h3>
              Contents on {when(current!.takenAt, true)}
              <span className="muted hist-head-note">
                {idx === snaps.length - 1
                  ? ' · the most recent pass'
                  : ` · ${snaps.length - 1 - idx} pass${snaps.length - 1 - idx === 1 ? '' : 'es'} ago`}
              </span>
            </h3>
            <Button variant="secondary" loading={busy} onClick={() => void capture()}>{busy ? 'Capturing…' : 'Capture now'}</Button>
          </div>
          {notTaken && <p className="hist-wait" role="status">{notTaken}</p>}
          <p className="hist-crumbs">
            <Button variant="ghost" size="sm" onClick={() => setDir('')}>knowledge base</Button>
            {crumbs.map(c => (
              <span key={c.path}> / <Button variant="ghost" size="sm" onClick={() => setDir(c.path)}>{c.name}</Button></span>
            ))}
          </p>
          {!level && <Loader inline size={14} label="Loading this pass…" />}
          {level?.notRead && <p className="muted hist-hint" data-testid="hist-not-read-here">{notReadNote(level.notRead, dir)}</p>}
          {level?.dirs?.map(d => (
            <div key={d.path} className="ov-row" onClick={() => setDir(d.path)}>
              <span className="ov-row-path">{d.name}/</span>
              <span className="ov-row-meta">
                {d.notRead && <span className="hist-not-read">could not be read</span>}
                {d.notRead && d.files > 0 && ' · '}
                {(d.files > 0 || !d.notRead) && <>{plural(d.files, 'file')}{d.notRead && ` ${asOf(d.asOf)}`} · {bytes(d.bytes)}</>}
              </span>
            </div>
          ))}
          {level?.files?.map(f => (
            <div key={f.path} className="ov-row" onClick={() => onOpen(f.path)} title="Open the file as it is today">
              <span className="ov-row-path">{f.name}</span>
              <span className="ov-row-meta">{bytes(f.size)} · {when(f.mtime)}</span>
            </div>
          ))}
          {level && !level.notRead && (level.dirs?.length ?? 0) + (level.files?.length ?? 0) === 0 && (
            <p className="muted">This directory held nothing at this point.</p>
          )}
        </section>

        <section className="card ov-list">
          <h3>What this pass changed</h3>
          {idx === 0 ? (
            <p className="muted">This is the earliest snapshot, so there is nothing before it to compare against.</p>
          ) : diff?.counts ? (
            <>
              <p className="hist-counts">
                <span className="hist-tally add">+{diff.counts.added} added</span>
                <span className="hist-tally mod">~{diff.counts.modified} changed</span>
                <span className="hist-tally move">→{diff.counts.renamed} moved</span>
                <span className="hist-tally del">−{diff.counts.removed} removed</span>
              </p>
              {[['Added', diff.added?.map(e => e.path)], ['Changed', diff.modified?.map(e => e.path)],
                ['Moved', diff.renamed?.map(e => e.to)], ['Removed', diff.removed?.map(e => e.path)]]
                .filter(([, list]) => (list as string[] | undefined)?.length)
                .map(([label, list]) => (
                  <div key={label as string} className="hist-changes">
                    <p className="hist-change-label">{label as string}</p>
                    {(list as string[]).slice(0, 12).map(p => (
                      <div key={p} className="ov-row" onClick={() => onOpen(p)}>
                        <span className="ov-row-path">{p}</span>
                      </div>
                    ))}
                    {(list as string[]).length > 12 && <p className="muted">and {(list as string[]).length - 12} more</p>}
                  </div>
                ))}
              <NotReadLines diff={diff} onDir={setDir} />
              {!!diff.changes?.length && (
                <div className="hist-changes" data-testid="hist-who">
                  <p className="hist-change-label">Who changed what</p>
                  {diff.changes.slice(-12).reverse().map(c => (
                    <div key={`${c.at}:${c.action}:${c.path}`} className="ov-row" onClick={() => c.action !== 'delete' && onOpen(c.to || c.path)}>
                      <span className="ov-row-path">{changeLine(c)}</span>
                      <span className="muted">{when(Math.floor(c.at / 1000))}</span>
                    </div>
                  ))}
                  {diff.changes.length > 12 && <p className="muted">and {diff.changes.length - 12} earlier</p>}
                </div>
              )}
              {diff.counts.added + diff.counts.modified + diff.counts.renamed + diff.counts.removed === 0 && (
                <p className="muted">{diff.notRead?.length || diff.unsure ? 'No other change was found in this pass.' : 'Nothing changed in this pass.'}</p>
              )}
            </>
          ) : <Loader inline size={14} label="Comparing…" />}
        </section>
      </div>

      <section className="card ov-list hist-rail" role="slider" aria-label="Snapshot" aria-valuenow={idx} aria-valuemin={0} aria-valuemax={snaps.length - 1}>
        <h3>Index passes</h3>
        <p className="muted hist-stored">{snaps.length} kept · {bytes(stored)} on disk</p>
        {/* Days the index was examined and found unchanged, shown above
            the snapshots so a quiet timeline reads as verified rather
            than as nothing watching. Only checks newer than the latest
            snapshot are informative; older ones are implied by it. */}
        {checks.filter(c => c.at > (snaps[snaps.length - 1]?.takenAt ?? 0)).reverse().map(c => (
          <span key={c.at} className="hist-check" title="The index was examined and nothing had changed.">
            <span className="hist-tick-label">{when(c.at)} ·</span> <span className="hist-check-said">checked, no change</span>
          </span>
        ))}
        {[...snaps].reverse().map((s) => {
          const i = snaps.indexOf(s)
          return (
          <div key={s.id} className="hist-tick-row">
            <button
              className={`hist-tick${i === idx ? ' active' : ''}`}
              onClick={() => setIdx(i)}
              title={`${when(s.takenAt, true)} · ${plural(s.files, 'file')}`}
            >
              <span className="hist-tick-label">{when(s.takenAt)}</span>
              {i === snaps.length - 1 && <> <span className="hist-now">now</span></>}
            </button>
            <IconButton className="hist-tick-del" icon={<CloseIcon />} label={`Delete this snapshot (${bytes(s.disk)})`} onClick={() => remove(s.id)} />
          </div>
          )
        })}
        {snaps.length > 10 && (
          <Button variant="ghost" size="sm" className="hist-prune" onClick={() => pruneTo(10)}>Remove all but the last 10</Button>
        )}
      </section>
    </div>
  )
}
