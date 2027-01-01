import { Fragment, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { Button, CopyButton, Loader, Meter, RelativeTime, TagList, formatBytes } from '@parallelworks/ui'
import { api, currentLibrary, onLibraryChange, type EntryDetails, type PublicLibrary } from '../api'
import { type MachineRef, shortMachine } from '../machines'
import { libraryMachine, MachineLabel } from './MachineLabel'
import { useAppConfig } from '../config'
import { libraryLabel } from '../libraryLabel'
import { missingFolderText, readOnlyHint } from './LibraryScope'

/**
 * The folder or file selected in the Library view's tree, and what the
 * status panel shows for it (GET /api/kb/details): its size, file and
 * folder counts, the latest change, the types taking the most space, its
 * labels and those below it, and which library and index it comes from.
 * With nothing selected the panel describes the library itself; with all
 * libraries showing, one has to be picked first.
 */

export interface Selection { path: string; isDir: boolean }

let selection: Selection | null = null
const subs = new Set<() => void>()
const emit = () => { for (const fn of subs) fn() }

/** The tree reports what was clicked; null clears it. */
export function selectLibraryEntry(next: Selection | null): void {
  if (next?.path === selection?.path && next?.isDir === selection?.isDir) return
  selection = next
  emit()
}

const under = (p: string, root: string) => p === root || (root === '' ? true : p.startsWith(root + '/'))

/** What was selected is gone (deleted, with whatever was under it). */
export function forgetSelectionUnder(path: string): void {
  if (selection && under(selection.path, path)) selectLibraryEntry(null)
}

/** What was selected was renamed or moved: it is selected under its new name. */
export function renameSelection(from: string, to: string): void {
  if (selection && under(selection.path, from)) selectLibraryEntry({ ...selection, path: to + selection.path.slice(from.length) })
}

/** What is selected now. */
export function librarySelection(): Selection | null { return selection }

function useSelection(): Selection | null {
  return useSyncExternalStore(fn => { subs.add(fn); return () => { subs.delete(fn) } }, () => selection)
}

// Moving through the tree comes back to the same folders; their details
// are kept for a short while, and dropped when the library changes.
const KEEP_MS = 30_000
const kept = new Map<string, { at: number; value: EntryDetails }>()
const forget = () => kept.clear()
// The entry whose details were last read, kept while another page shows.
let lastDetailsKey = ''
if (typeof window !== 'undefined') {
  window.addEventListener('ade-kb-changed', forget)
  window.addEventListener('ade-tags-changed', forget)
}

export interface DetailsState {
  selection: Selection | null; details: EntryDetails | null; loading: boolean; error: string; pick: boolean
  /** Counts a remote library's whole index, which is not counted until asked. */
  count?: () => void
}

/** The details of what is selected, fetched a moment after the selection
 *  settles so a quick run of clicks asks once; nothing is asked while
 *  `active` is false (another page is showing). */
export function useEntryDetails(active = true): DetailsState {
  const sel = useSelection()
  const [lib, setLib] = useState(currentLibrary())
  useEffect(() => onLibraryChange(id => { setLib(id); forget(); selectLibraryEntry(null) }), [])
  const [state, setState] = useState<{ key: string; details: EntryDetails | null; error: string; loading: boolean }>({ key: '', details: null, error: '', loading: false })
  // A change to the library (a transfer, an upload, a sync) reads what is
  // selected again; the kept details were dropped (forget, above).
  const [tick, setTick] = useState(0)
  useEffect(() => {
    const again = () => setTick(t => t + 1)
    window.addEventListener('ade-kb-changed', again)
    return () => window.removeEventListener('ade-kb-changed', again)
  }, [])
  const all = lib === 'all'
  const path = !active ? null : sel?.path ?? (all ? null : '')
  const key = path === null ? '' : `${lib}|${path}`
  // The same entry read again: after a change (tick), or as the Library is
  // shown again (another page showed, the panel was closed) with it still
  // selected: the page's own read (AUTO_REQUEST), which tries no computer
  // that refused the sign-in. An entry the person selects is theirs.
  useEffect(() => {
    if (path === null) { setState({ key, details: null, error: '', loading: false }); return }
    const auto = lastDetailsKey === key
    const hit = kept.get(key)
    if (hit && Date.now() - hit.at < KEEP_MS) { lastDetailsKey = key; setState({ key, details: hit.value, error: '', loading: false }); return }
    let live = true
    setState(s => ({ key, details: s.key === key ? s.details : null, error: '', loading: true }))
    const t = window.setTimeout(() => {
      // Kept as it goes out, so a read called off before it went (a quick
      // run of clicks, or React running the effect twice) is not counted.
      lastDetailsKey = key
      api.details(path, false, auto)
        .then(d => { kept.set(key, { at: Date.now(), value: d }); if (live) setState({ key, details: d, error: '', loading: false }) })
        .catch(e => { if (live) setState({ key, details: null, error: String((e as Error).message ?? e), loading: false }) })
    }, 120)
    return () => { live = false; window.clearTimeout(t) }
  }, [key, path, tick])
  const countWhole = () => {
    if (path === null) return
    setState(s => ({ ...s, loading: true, error: '' }))
    api.details(path, true)
      .then(d => { kept.set(key, { at: Date.now(), value: d }); setState(s => (s.key === key ? { key, details: d, error: '', loading: false } : s)) })
      .catch(e => setState(s => (s.key === key ? { ...s, error: String((e as Error).message ?? e), loading: false } : s)))
  }
  return { selection: sel, details: state.key === key ? state.details : null, loading: state.loading, error: state.error, pick: path === null, count: countWhole }
}

const count = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString()} ${n === 1 ? one : many}`

/** The card's header line: what is selected, and how big it is. */
export function detailsSummary(s: DetailsState): string {
  if (s.pick) return 'nothing selected'
  if (!s.details) return s.loading ? 'reading…' : s.error ? 'not available' : ''
  const d = s.details
  if (d.counted === false) return d.unknown ? d.name : `${d.name} · ${count(d.files, 'file')}`
  return `${d.name} · ${formatBytes(d.size)}`
}


export function DetailsBody({ state }: { state: DetailsState }) {
  const { details: d, loading, error, pick } = state
  if (d?.counted === false) return <Uncounted state={state} d={d} />
  if (pick) return <p className="details-note">Select a folder or file in the tree to see its size, contents, and labels.</p>
  if (!d) {
    if (error) return <p className="details-note">{error}</p>
    return <div className="details-loading"><Loader inline size={14} label="Reading the index…" /></div>
  }
  const dir = d.type === 'dir'
  const largest = d.types[0]?.bytes || 0
  const labels = [...d.labels.own.map(l => ({ key: `own:${l}`, label: l })), ...d.labels.inherited.map(l => ({ key: `inh:${l}`, label: <span className="details-inherited" title="From a folder above">{l}</span> }))]
  return (
    <div className={`details${loading ? ' details-stale' : ''}`} aria-busy={loading}>
      <div className="details-head">
        <span className="details-name" title={d.path || d.name}>{d.name}</span>
        {d.path.includes('/') && <span className="details-path" title={d.path}>{d.path}</span>}
      </div>
      <dl className="details-stats">
        <div><dt>Size</dt><dd>{formatBytes(d.size)}</dd></div>
        {dir && <div><dt>Files</dt><dd>{d.files.toLocaleString()}</dd></div>}
        {dir && <div><dt>Folders</dt><dd>{d.dirs.toLocaleString()}</dd></div>}
        <div><dt>{dir ? 'Latest change' : 'Modified'}</dt><dd>{d.mtime ? <RelativeTime value={d.mtime * 1000} /> : '—'}</dd></div>
      </dl>
      {dir && d.types.length > 0 && (
        <div className="details-section">
          <div className="details-label">Largest types</div>
          {d.types.map(t => (
            <Meter key={t.ext} size="sm" tone="accent" value={largest ? t.bytes / largest : 0} max={1} showValue="end" minFill={2} trackClassName="details-track"
              label={<span className="details-type"><span>.{t.ext === '(none)' ? '—' : t.ext}</span><span className="details-type-count">{count(t.count, 'file')}</span></span>}
              valueText={() => formatBytes(t.bytes)} getAriaValueText={() => `${formatBytes(t.bytes)} in ${count(t.count, 'file')}`} />
          ))}
        </div>
      )}
      {(labels.length > 0 || d.labels.within.length > 0) && (
        <div className="details-section">
          {labels.length > 0 && <><div className="details-label">Labels</div><TagList tags={labels} /></>}
          {dir && d.labels.within.length > 0 && (
            <>
              <div className="details-label">Labels inside</div>
              <TagList tags={d.labels.within.map(l => ({ key: l.label, label: `${l.label} ${l.count.toLocaleString()}` }))} max={8} />
            </>
          )}
        </div>
      )}
      <div className="details-section details-source">
        <div className="details-label">Library</div>
        <AccessLine library={d.library} />
        {/* The library by its own folder, as Settings names it, where it has one here; any other by its index.
            A folder not there is named in the line above, once. */}
        {d.library.missing ? null : d.folder ? (
          <div className="details-index">
            <code title={d.folder}>{breakAtSlashes(d.folder)}</code>
            <CopyButton text={d.folder} label="folder path" size="xs" />
          </div>
        ) : d.index && (
          <div className="details-index">
            <code title={d.index}>{breakAtSlashes(d.index)}</code>
            <CopyButton text={d.index} label="index path" size="xs" />
          </div>
        )}
        {!d.fullText && <div className="details-muted">Names and metadata only: this index has no text.</div>}
      </div>
    </div>
  )
}

/** The machine a library is on, named as its card and its mark in the tree
 *  name it; by its site where it is not among the viewer's libraries. */
function useLibraryOn({ id, site, kind }: EntryDetails['library']): MachineRef {
  const l = useAppConfig().libraries?.find(x => x.id === id)
  return libraryMachine(l) ?? { name: site, kind: / over ssh$/.test(kind) ? 'ssh' : undefined }
}
function LibraryOn({ library }: { library: EntryDetails['library'] }) {
  return <MachineLabel machine={useLibraryOn(library)} />
}

/** What a library is, as the server says it, with its machine as a label. */
/** The library's name with its mark (libraryLabel.tsx); its kind, beside
 *  it, says where it is. */
function LibraryName({ library }: { library: EntryDetails['library'] }) {
  const { libraries, signIn } = useAppConfig()
  const l = libraries?.find(x => x.id === library.id)
  return <>{l ? libraryLabel(l, signIn, { machine: false }) : library.label}</>
}

function LibraryKind({ library }: { library: EntryDetails['library'] }) {
  const { site, kind } = library
  const on = useLibraryOn(library)
  const said = [on.name, site, shortMachine(site)].filter(Boolean).map(n => ` on ${n}`).find(n => site && kind.includes(n))
  if (!said) return <>{kind}</>
  const at = kind.indexOf(said)
  const after = kind.slice(at + said.length)
  return <>{kind.slice(0, at)} on <MachineLabel machine={on} />{after}</>
}

/** A remote library's whole index before it is counted: the counts from
 *  its connection test, where there was one, and a button that counts it. */
function Uncounted({ state, d }: { state: DetailsState; d: EntryDetails }) {
  return (
    <div className="details" aria-busy={state.loading}>
      <div className="details-head"><span className="details-name">{d.name}</span></div>
      {!d.unknown && (
        <dl className="details-stats">
          <div><dt>Files</dt><dd>{d.files.toLocaleString()}</dd></div>
          <div><dt>Folders</dt><dd>{d.dirs.toLocaleString()}</dd></div>
        </dl>
      )}
      <p className="details-note">
        {d.unknown
          ? <>Not counted yet. Its files, folders, size and types need a pass over the whole index on <LibraryOn library={d.library} />, which can take minutes on a large one.</>
          : <>As of its connection test. Size and types need a pass over the whole index on <LibraryOn library={d.library} />, which can take minutes on a large one.</>}
      </p>
      {state.error && <p className="details-note">{state.error}</p>}
      <Button size="sm" loading={state.loading} onClick={() => state.count?.()}>{state.loading ? 'Counting…' : 'Count size and types'}</Button>
      <div className="details-section details-source">
        <div className="details-label">Library</div>
        <AccessLine library={d.library} />
        {d.index && (
          <div className="details-index">
            <code title={d.index}>{breakAtSlashes(d.index)}</code>
            <CopyButton text={d.index} label="index path" size="xs" />
          </div>
        )}
      </div>
    </div>
  )
}

/** A path that wraps after its slashes. A part short enough to fit the
 *  card is kept whole (a browser would otherwise also break it after a
 *  hyphen); a longer one may still break anywhere. */
export function breakAtSlashes(path: string): ReactNode {
  return path.split('/').map((part, i) => (
    <Fragment key={i}>{i > 0 && <>/<wbr /></>}{part.length <= 32 ? <span className="path-part">{part}</span> : part}</Fragment>
  ))
}

/** Under a library's access in Details: why a library of a folder on this
 *  computer is read only, or where to make it Read and write. */
function ReadOnlyHint({ id }: { id: string }) {
  const hint = readOnlyHint(useAppConfig().libraries?.find(l => l.id === id))
  return hint ? <div className="details-muted" data-testid="details-read-only-hint">{hint}</div> : null
}

/** What Details says after a library's kind: its folder not found, as the
 *  details say it now (the app's config may be older), or found empty and
 *  held by a sync (the config's heldWhy), else what the viewer may do. */
export function detailsAccess(library: { writable: boolean; missing?: string }, listed: Pick<PublicLibrary, 'heldWhy'> | undefined): string {
  if (library.missing) return ', folder not found'
  if (library.writable) return ', read and write'
  return listed?.heldWhy ? ', folder empty' : ', read only'
}

/** The library's name, what it is and what the viewer may do in it; where
 *  its folder on this computer is not there any more, that, as the details
 *  say it now (the app's config may be older). */
function AccessLine({ library }: { library: EntryDetails['library'] }) {
  const listed = useAppConfig().libraries?.find(l => l.id === library.id)
  return (
    <>
      <div><LibraryName library={library} /> <span className="details-muted">· <LibraryKind library={library} />{detailsAccess(library, listed)}</span></div>
      {library.missing
        ? <div className="details-muted" data-testid="details-missing">{missingFolderText(library.missing)}</div>
        : <ReadOnlyHint id={library.id} />}
    </>
  )
}
