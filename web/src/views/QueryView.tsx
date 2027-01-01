import { useEffect, useRef, useState } from 'react'
import { NumberEntry, useUnreadableNumbers } from '../numberEntry'
import {
  ActionMenu, Button, buttonClasses, Callout, CopyButton, Field, IconButton, Input, Select, Table, Tabs, Textarea, toast,
  type SelectItem, type TabItem,
} from '@parallelworks/ui'
import { ChevronDownIcon, CloseIcon } from '@parallelworks/ui/icons'
import { TagMenu } from '../components/TagMenu'
import { RowCheck } from '../components/Explorer'
import { LibraryScope } from '../components/LibraryScope'
import { useAppConfig } from '../config'
import { libraryLabel } from '../libraryLabel'
import { warmRemoteHosts } from '../api'
import { revealFolder } from '../nav'
import { openInLibrary, scopeBody, useScope, type Scope } from '../scope'
import { GufiCommands, type GufiCommand } from '../components/GufiCommands'
import { SavedQuerySql } from '../components/SavedQuerySql'
import { OmittedLine, type Omission } from '../components/OmittedLine'
import { exportName, saveText, toTsv } from '../tableExport'
import { saveFromStudio } from '../libraryDownload'
import { ResultsTransferDialog, itemKey, keyItem, useTransfersShown } from '../components/ResultsTransfer'
import { libraryRelative } from '../transferApi'
import { closedSaid } from '../assistantFolders'
import {
  BLANK, DIR_FIELDS, FIELDS, OPS, PLACEHOLDER, PRESETS, fromCanned, newFilter, payloadOf, toState, withField,
  type BuilderState, type Filter,
} from '../queryBuilder'

interface QueryResult {
  columns: string[]
  rows: string[][]
  elapsedMs: number
  truncated: boolean
  /** Across all libraries: each row's library id. */
  rowLibraries?: string[]
  /** The rows whose folder is a library's own top: they show its name. */
  topRows?: number[]
  /** Across all libraries: those that could not answer. */
  failed?: { library: string; error: string }[]
  /** Every library left out, or answered only in part, and why. */
  omitted?: Omission[]
  /** Totals added up across libraries, one inside another's folder: which, whose files count in both. */
  nested?: string
  /** The GUFI commands that produced the rows. */
  gufi?: GufiCommand[]
}

/** What POST /api/query/export answered: the file written on the Studio's
 *  computer, the rows in it, and any warning. */
interface ExportedResult {
  library: string
  format: 'tsv' | 'sqlite'
  path: string
  files: string[]
  table?: string
  columns?: string[]
  rows: number
  bytes: number
  elapsedMs: number
  /** gufi_query's own diagnostic line, when it wrote one. */
  warning?: string
  /** The export folder, or one above it, is writable by other accounts. */
  folderWarning?: string
  omitted?: Omission[]
  download: string[]
}

interface SavedQuery { id: string; name: string; payload: any; createdAt: string }

type Mode = 'builder' | 'sql'
const MODES: TabItem<Mode>[] = [
  { value: 'builder', label: 'Builder' },
  { value: 'sql', label: 'SQL' },
]

const MATCHES: SelectItem<'all' | 'any'>[] = [
  { value: 'all', label: 'all' },
  { value: 'any', label: 'any' },
]

const SOURCES: SelectItem<'files' | 'directories'>[] = [
  { value: 'files', label: 'Files' },
  { value: 'directories', label: 'Directories' },
]
const GROUPINGS: SelectItem<BuilderState['groupBy']>[] = [
  { value: 'none', label: 'No grouping' },
  { value: 'extension', label: 'Extension' },
  { value: 'directory', label: 'Directory' },
  { value: 'owner', label: 'Owner' },
]
const FILE_SORTS: SelectItem<string>[] = [
  { value: 'size', label: 'size' },
  { value: 'modified', label: 'modified' },
  { value: 'name', label: 'name' },
]
const GROUP_SORTS: SelectItem<string>[] = [
  { value: 'bytes', label: 'bytes' },
  { value: 'files', label: 'file count' },
]
const ORDERS: SelectItem<'asc' | 'desc'>[] = [
  { value: 'desc', label: 'descending' },
  { value: 'asc', label: 'ascending' },
]

/** A file's own name, for a download's label. */
const baseName = (p: string) => p.split(/[\\/]/).pop() ?? p

function fmtBytes(v: string): string {
  const n = Number(v)
  if (!Number.isFinite(n)) return v
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`
  return `${(n / 1024 / 1024 / 1024).toFixed(2)} GB`
}

export function QueryView({ onOpen }: { onOpen: (path: string) => void }) {
  // Libraries on other hosts: their ssh login happens now, not on the first query.
  useEffect(() => { warmRemoteHosts() }, [])
  const cfg = useAppConfig()
  const libraries = cfg.libraries ?? []
  const [scope, setScope] = useScope('query', libraries)
  // Said before a run where the scope reads the shared library while Query
  // does not read it (its folder permissions), as the run would be refused.
  const closed = closedSaid(libraries, 'query', libraries.length > 1 ? scope : undefined)
  // Read when a query runs, which can be from an event handler set up once.
  const scopeRef = useRef<Scope>(scope)
  scopeRef.current = scope
  const countRef = useRef(libraries.length)
  countRef.current = libraries.length
  const [mode, setMode] = useState<Mode>('builder')
  const [b, setB] = useState<BuilderState>(BLANK)
  const set = (patch: Partial<BuilderState>) => setB(s => ({ ...s, ...patch }))
  // Limit holding text it can't read: kept as typed, and the builder's query
  // waits for it (numberEntry.ts).
  const unreadable = useUnreadableNumbers()
  // Why the builder's query can't be read as the form shows it, for each
  // reader of the form: run, SQL and save refuse alike.
  const limitWhy = (what: string) => (mode === 'builder' && unreadable.names.size ? `Limit is not a number as typed, so ${what}.` : '')
  // the SQL mode's own scope; the builder's is in b
  const [subtree, setSubtree] = useState('')
  const [sql, setSql] = useState("SELECT rpath(sname, sroll)||'/'||vrpentries.name, size FROM vrpentries WHERE size > 1000000")
  const [result, setResult] = useState<QueryResult | null>(null)
  const [error, setError] = useState<string | null>(null)
  // Read as a number again, the line about it goes.
  const limitOk = unreadable.names.size === 0
  useEffect(() => {
    if (limitOk) setError(e => (e?.startsWith('Limit is not a number as typed') ? null : e))
  }, [limitOk])
  // The commands a failed query ran, with their error output.
  const [failedGufi, setFailedGufi] = useState<GufiCommand[] | undefined>(undefined)
  const [busy, setBusy] = useState(false)
  // The payload and libraries whose rows are on screen, so an export writes
  // the query the result came from even after the form or the ticks change.
  const [resultPayload, setResultPayload] = useState<any>(null)
  const [resultScope, setResultScope] = useState<Scope | null>(null)
  const [exporting, setExporting] = useState(false)
  const [exported, setExported] = useState<ExportedResult | null>(null)
  const [exportError, setExportError] = useState<string | null>(null)
  // The libraries whose rows are on screen: an export writes their result,
  // not one from ticks changed after it ran.
  const exportScope = resultScope ?? scope
  const exportLibrary = exportScope !== 'all' && exportScope.length === 1 ? exportScope[0] : libraries.length === 1 ? libraries[0].id : ''
  // A full export (every matching row) is kept where the query runs or sent
  // here; the server allows it to administrators and each library's owner,
  // or everyone where the Studio's setting says so.
  const [downloaded, setDownloaded] = useState<{ rows: number; name: string } | null>(null)
  // saved
  const [saved, setSaved] = useState<SavedQuery[]>([])
  const [saveName, setSaveName] = useState('')
  const [savingOpen, setSavingOpen] = useState(false)
  // multi-select labeling over result rows that carry a path
  const [sel, setSel] = useState<Set<string>>(new Set())
  const [tagMenuOpen, setTagMenuOpen] = useState(false)
  const [transferOpen, setTransferOpen] = useState(false)
  const transfersShown = useTransfersShown()

  useEffect(() => {
    fetch('/api/query/saved').then(r => r.json()).then(setSaved).catch(() => {})
  }, [])

  // Other views (Stats label/extension clicks) hand a ready-to-run builder
  // payload over this event; adopt it into the form and run it.
  useEffect(() => {
    const onRun = (e: Event) => {
      const p = (e as CustomEvent).detail
      if (!p?.builder) return
      setMode('builder')
      unreadable.clear()
      setB(toState(p.builder))
      void runQuery(p)
    }
    window.addEventListener('ade-run-query', onRun)
    return () => window.removeEventListener('ade-run-query', onRun)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const currentPayload = () => (mode === 'builder' ? payloadOf(b) : { sql, subtree })

  // The query under way: another one, or Reset, stops it.
  const running = useRef<AbortController | null>(null)
  useEffect(() => () => running.current?.abort(), [])

  const runQuery = async (payload?: any, over: Scope = scopeRef.current) => {
    const why = payload ? '' : limitWhy('the query did not run')
    if (why) { setError(why); return }
    const asked = payload ?? currentPayload()
    running.current?.abort()
    const run = running.current = new AbortController()
    setBusy(true)
    setError(null)
    setFailedGufi(undefined)
    setExported(null)
    setExportError(null)
    try {
      const res = await fetch('/api/query', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        // The libraries ticked above: all, one, or several (sent as a list).
        body: JSON.stringify({ ...asked, ...scopeBody(over, countRef.current) }),
        signal: run.signal,
      })
      const data = await res.json()
      if (running.current !== run) return
      if (!res.ok) {
        setFailedGufi(data.gufi)
        throw new Error(data.message ?? data.error ?? `${res.status}`)
      }
      setResult(data)
      setResultPayload(asked)
      setResultScope(over)
      setSel(new Set())
      setTagMenuOpen(false)
      setTransferOpen(false)
    } catch (e) {
      if (running.current !== run) return
      setError(String((e as Error).message ?? e))
      setResult(null)
    } finally {
      if (running.current === run) { running.current = null; setBusy(false) }
    }
  }

  // Every row the query matches, past the 2,000-row cap the rows on screen
  // stop at: kept where the query runs (the library's own host for one
  // there), or sent here. One library, since an export reads one.
  const exportAll = async (destination: 'server' | 'download') => {
    if (!exportLibrary) {
      setExportError('Choose one library to export every row: the menu’s full exports read one library.')
      return
    }
    setExporting(true)
    setExportError(null)
    setExported(null)
    setDownloaded(null)
    try {
      const res = await fetch('/api/query/export', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ...(resultPayload ?? currentPayload()),
          ...scopeBody(exportScope, countRef.current),
          format: 'tsv',
          destination,
        }),
      })
      if (!res.ok) {
        const data = await res.json().catch(() => ({}))
        throw new Error(data.message ?? data.error ?? `${res.status}`)
      }
      if (destination === 'download') {
        // The Studio made the file and answers a link to it: the browser or
        // the app window saves it as it arrives, so the page never holds the
        // rows, however many there are.
        const made = await res.json() as { rows: number; name: string; url: string }
        saveFromStudio(made.url, made.name)
        setDownloaded({ rows: made.rows, name: made.name })
      } else {
        const kept = await res.json()
        setExported(kept)
        toast.success(`Wrote ${Number(kept.rows).toLocaleString()} ${kept.rows === 1 ? 'row' : 'rows'} to ${kept.path}.`)
      }
    } catch (e) {
      setExportError(String((e as Error).message ?? e))
    } finally {
      setExporting(false)
    }
  }

  // Export itself: the rows on screen, at most 2,000, to this computer, as
  // tab-separated text like the full exports. The arrow beside it has the
  // full-query choices.
  const exportRows = (r: QueryResult) => {
    saveText(exportName('query', '', new Date(), 'tsv'), toTsv(r.columns, r.rows), 'text/tab-separated-values;charset=utf-8')
  }

  const saveQuery = async () => {
    if (!saveName.trim()) return
    const why = limitWhy('the query was not saved')
    if (why) { setError(why); return }
    const res = await fetch('/api/query/saved', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: saveName.trim(), payload: currentPayload() }),
    })
    if (res.ok) {
      const entry = await res.json()
      setSaved(s => [entry, ...s])
      setSaveName('')
      setSavingOpen(false)
    }
  }

  const loadSavedQuery = (s: SavedQuery) => {
    const p = s.payload
    // A query saved from the former canned list opens as the builder form
    // that runs it.
    const canned = p.canned ? fromCanned(p) : null
    if (p.builder || canned) {
      const next = canned ?? toState(p.builder)
      unreadable.clear()
      setMode('builder')
      setB(next)
      void runQuery(canned ? payloadOf(next) : p)
    } else if (p.sql) {
      setMode('sql')
      setSql(p.sql)
      setSubtree(p.subtree ?? '')
      void runQuery(p)
    }
  }

  const deleteSaved = async (id: string) => {
    await fetch(`/api/query/saved/${encodeURIComponent(id)}`, { method: 'DELETE' })
    setSaved(s => s.filter(x => x.id !== id))
  }

  const setFilter = (i: number, next: Filter) => setB(s => ({ ...s, filters: s.filters.map((f, j) => (j === i ? next : f)) }))
  const choosePreset = (state: Omit<BuilderState, 'subtree'>) => {
    const next = { ...state, filters: state.filters.length ? state.filters : [newFilter()], subtree: b.subtree }
    setMode('builder')
    unreadable.clear()
    setB(next)
    void runQuery(payloadOf(next))
  }

  // A row opens in the library it came from.
  const maybeOpen = (cell: string, row?: number, col?: number) => {
    // A library's own top opens the library: its name is no path in it.
    if (row != null && col === pathCol && isTop(row)) {
      const id = rowLibrary(row)
      if (id) revealFolder(id, '')
      return
    }
    if (row != null && rowLibrary(row) === 'all') return
    // A folder opens in the tree, whatever its name.
    if (row != null && col === pathCol && result?.columns[col] === 'directory') {
      const id = rowLibrary(row)
      const folder = libraryRelative(cell)
      if (id && folder) revealFolder(id, folder)
      return
    }
    if (!(cell.includes('/') || /\.\w{1,5}$/.test(cell))) return
    const lib = row != null ? result?.rowLibraries?.[row] : undefined
    openInLibrary(onOpen, lib ?? (scope !== 'all' && scope.length === 1 ? scope[0] : undefined), cell)
  }

  // Labeling is offered only when the result set has an explicit path or
  // directory column; heuristic path-shaped cells are fine for opening a
  // viewer but too loose for writing xattrs.
  // Transfers follow the same rule.
  const pathCol = result ? result.columns.findIndex(c => c === 'path' || c === 'directory') : -1
  // A row's library: its own across several, else the one queried. "all"
  // is a row totalled over libraries, which is no single file or folder.
  const oneLibrary = exportLibrary
  // A full export is offered for the one library chosen, to a person who may
  // run one there; everyone else has only the export of the rows shown.
  const exportLib = exportLibrary ? libraries.find(x => x.id === exportLibrary) : undefined
  const exportFullOffered = !!exportLib?.fullExport
  const exportDownloadOffered = !!exportLib?.fullDownload
  // Where a kept full export lands: this computer, or the library's host.
  const exportRemoteHost = (() => {
    const l = libraries.find(x => x.id === exportLibrary)
    const m = l ? /\(on ([^)]+)\)/.exec(libraryLabel(l, cfg.signIn)) : null
    return m ? m[1] : ''
  })()
  const rowLibrary = (i: number) => result?.rowLibraries?.[i] ?? oneLibrary
  // The selection is keyed by library and path, so the same path in two
  // libraries is two rows.
  // A library's own top is keyed "/", never by its name, which a folder in
  // it may have too.
  const isTop = (i: number) => result?.topRows?.includes(i) ?? false
  const keyOfRow = (i: number) => itemKey(rowLibrary(i), isTop(i) ? '/' : result!.rows[i][pathCol])
  const rowKeys = pathCol >= 0 && result ? [...new Set(result.rows.flatMap((r, i) => (r[pathCol] ? [keyOfRow(i)] : [])))] : []
  const allSelected = rowKeys.length > 0 && sel.size === rowKeys.length
  const labeling = pathCol >= 0 && rowKeys.length > 0
  const selItems = [...sel].map(keyItem)
  // Each with its library, for its labels as for a transfer.
  const items = selItems.flatMap(it => {
    const p = it.library && it.library !== 'all' ? libraryRelative(it.path) : null
    return p ? [{ library: it.library, path: p }] : []
  })
  const leftOut = selItems.length - items.length
  const leftOutWhy = leftOut
    ? `${leftOut.toLocaleString()} selected ${leftOut === 1 ? 'row names' : 'rows name'} no single file or folder in one library, and ${leftOut === 1 ? 'is' : 'are'} left out.`
    : ''
  const totalled = result?.rowLibraries?.includes('all') ?? false
  const NOT_ONE = 'Totalled over all libraries: this row is no single file or folder, so it cannot be labeled or transferred.'

  const toggleSel = (key: string) => {
    setSel(s => {
      const next = new Set(s)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  // A sort the current grouping does not offer shows as the first that it
  // does, which is the column the server sorts by in its place.
  const sortItems = b.groupBy === 'none' && b.source === 'files' ? FILE_SORTS : GROUP_SORTS
  const shownSort = sortItems.some(o => o.value === b.sort) ? b.sort : sortItems[0].value
  const fields = b.source === 'directories' ? FIELDS.filter(f => DIR_FIELDS.has(f.value)) : FIELDS

  // Other libraries chosen mean other rows: run the query again there.
  const pick = (next: Scope) => {
    setScope(next)
    scopeRef.current = next
    if (result) void runQuery(undefined, next)
  }
  return (
    <div className="query-view">
      <div className="query-controls card">
        {libraries.length > 1 && <div className="scope-bar"><span className="muted">Querying</span><LibraryScope libraries={libraries} value={scope} onChange={pick} hint="Which libraries to query" /></div>}
        <Tabs
          label="Query mode"
          items={MODES}
          value={mode}
          onValueChange={setMode}
          className="query-tabs"
          end={saved.length > 0 && (
            <ActionMenu
              label="Saved queries"
              align="end"
              triggerClassName={buttonClasses({ variant: 'outline', size: 'sm' })}
              items={saved.map(s => ({ label: s.name, onClick: () => loadSavedQuery(s) }))}
            >
              Saved queries… <ChevronDownIcon aria-hidden="true" />
            </ActionMenu>
          )}
        />
        {mode === 'builder' && (
          <div className="query-form">
            <div className="query-presets" role="group" aria-label="Start from">
              <span className="muted">Start from</span>
              {PRESETS.map(p => (
                <Button key={p.id} size="sm" variant="outline" onClick={() => choosePreset(p.state)}>{p.label}</Button>
              ))}
            </div>
            <div className="query-row query-settings">
              <Field label="Source" size="sm" className="query-cell">
                <Select className="query-pick" items={SOURCES} value={b.source} onValueChange={v => {
                  if (v) set({ source: v, groupBy: 'none', filters: v === 'directories' ? b.filters.map(f => (DIR_FIELDS.has(f.field) ? f : newFilter())) : b.filters })
                }} />
              </Field>
              {b.source === 'files' && (
                <Field label="Group by" size="sm" className="query-cell">
                  <Select className="query-pick" items={GROUPINGS} value={b.groupBy} onValueChange={v => { if (v) set({ groupBy: v }) }} />
                </Field>
              )}
              <Field label="Sort by" size="sm" className="query-cell">
                <Select className="query-pick" items={sortItems} value={shownSort} onValueChange={v => { if (v) set({ sort: v }) }} />
              </Field>
              <Field label="Order" size="sm" className="query-cell">
                <Select className="query-pick" items={ORDERS} value={b.dir} onValueChange={v => { if (v) set({ dir: v }) }} />
              </Field>
              <Field label="Limit" size="sm" className="query-cell">
                <NumberEntry className="query-num" min={1} max={2000} entry={unreadable} name="Limit" value={b.limit} set={limit => set({ limit })} />
              </Field>
            </div>
            <div className="query-match">
              <span>Match</span>
              <Select aria-label="Match" className="query-pick-narrow" items={MATCHES} value={b.match} onValueChange={v => { if (v) set({ match: v }) }} />
              <span>of these conditions</span>
            </div>
            {b.filters.map((f, i) => (
              <div className="query-row filter-row" key={i}>
                <Select aria-label="Field" className="query-pick query-pick-wide" items={fields} value={f.field}
                  onValueChange={field => { if (field) setFilter(i, withField(f, field)) }} />
                <Select aria-label="Condition" className="query-pick" items={OPS[f.field] ?? OPS.name}
                  value={f.op} onValueChange={op => { if (op) setFilter(i, { ...f, op }) }} />
                <Input aria-label="Value" className="grow" value={f.value} onChange={e => setFilter(i, { ...f, value: e.target.value })}
                  onKeyDown={e => { if (e.key === 'Enter') void runQuery() }}
                  placeholder={PLACEHOLDER[f.field] ?? 'value'} />
                <IconButton variant="outline" size="md" icon={<CloseIcon />} label="Remove condition"
                  onClick={() => set({ filters: b.filters.filter((_, j) => j !== i) })} />
              </div>
            ))}
            <Button className="add-filter" onClick={() => set({ filters: [...b.filters, newFilter()] })}>
              + Add condition
            </Button>
          </div>
        )}
        {mode === 'sql' && (
          <div className="query-form">
            <Field label="Your own SELECT, run in every directory over the GUFI tables (vrpentries, vrsummary, words, gchunks). Read only." size="sm">
              <Textarea className="sql-box" mono value={sql} onChange={e => setSql(e.target.value)} rows={4} spellCheck={false} />
            </Field>
          </div>
        )}
        <Field label="Scope (subtree, empty for whole corpus)" size="sm" className="query-scope">
          <Input value={mode === 'builder' ? b.subtree : subtree}
            onChange={e => (mode === 'builder' ? set({ subtree: e.target.value }) : setSubtree(e.target.value))} placeholder="e.g. proposals" />
        </Field>
        <div className="query-actions">
          <Button variant="primary" loading={busy} onClick={() => runQuery()}>{busy ? 'Running…' : 'Run query'}</Button>
          <Button
            onClick={() => {
              running.current?.abort(); running.current = null; setBusy(false)
              setResult(null); setResultPayload(null); setResultScope(null); setError(null); setFailedGufi(undefined); setSel(new Set()); setTagMenuOpen(false); setTransferOpen(false)
              setExported(null); setExportError(null)
              setB(BLANK); setSubtree(''); unreadable.clear()
            }}
          >Reset</Button>
          {savingOpen ? (
            <span className="confirm-group">
              <Input aria-label="Query name" value={saveName} onChange={e => setSaveName(e.target.value)}
                onKeyDown={e => e.key === 'Enter' && saveQuery()} placeholder="Query name" autoFocus />
              <Button onClick={saveQuery}>Save</Button>
              <Button onClick={() => setSavingOpen(false)}>Cancel</Button>
            </span>
          ) : (
            <Button onClick={() => setSavingOpen(true)}>Save query</Button>
          )}
          {mode === 'builder' && <SavedQuerySql name="this query" payload={currentPayload()} button="Show SQL" why={limitWhy('there is no SQL to show')} />}
          {result && <span className="muted">{result.rows.length} {result.rows.length === 1 ? 'row' : 'rows'} in {result.elapsedMs} ms{result.truncated ? ' (truncated)' : ''}{!result.omitted && result.failed?.length ? `; not answered: ${result.failed.map(f => `${f.library} (${f.error})`).join(', ')}` : ''}</span>}
        </div>
        {saved.length > 0 && savingOpen === false && (
          <div className="saved-list">
            {saved.slice(0, 8).map(s => (
              <span key={s.id} className="saved-chip">
                <Button variant="ghost" size="xs" onClick={() => loadSavedQuery(s)}>{s.name}</Button>
                <SavedQuerySql name={s.name} payload={s.payload} />
                <IconButton size="xs" icon={<CloseIcon />} label="Delete saved query" onClick={() => deleteSaved(s.id)} />
              </span>
            ))}
          </div>
        )}
        {closed && !error && <Callout tone="info" className="query-closed">{closed}{libraries.length > 1 ? ' Choose your other libraries under Querying.' : ''}</Callout>}
        {error && <Callout tone="error" live className="query-error">{error}</Callout>}
        <GufiCommands commands={result?.gufi ?? failedGufi} />
      </div>
      {result && (
        <div className={`query-results card ${sel.size ? 'has-sel' : ''}`}>
          <OmittedLine omitted={result.omitted} what="query" />
          {result.nested && <p className="muted query-nested">{result.nested}</p>}
          {result.rows.length > 0 && (
            <div className="results-head results-toolbar">
              <span>{labeling ? `${result.columns[pathCol] === 'directory' ? 'Label directories' : 'Label files'} from these results` : ''}</span>
              <span className="results-actions">
                {labeling && (
                  <>
                    <Button size="sm" onClick={() => setSel(allSelected ? new Set() : new Set(rowKeys))}>
                      {allSelected ? 'Clear selection' : 'Select all'}
                    </Button>
                    <Button size="sm" disabled={!items.length} focusableWhenDisabled onClick={() => setTagMenuOpen(o => !o)}
                      title={leftOutWhy || undefined}>
                      Labels…{items.length ? ` (${items.length})` : ''}
                    </Button>
                    {transfersShown && (
                      <Button size="sm" disabled={!items.length} focusableWhenDisabled onClick={() => setTransferOpen(true)}
                        title={leftOutWhy ? leftOutWhy
                          : totalled && !sel.size ? NOT_ONE : 'Copy or move the selected items to another place'}>
                        Transfer…{items.length ? ` (${items.length})` : ''}
                      </Button>
                    )}
                  </>
                )}
                {/* The rows as returned, sizes in bytes, for a spreadsheet or a script. */}
                <CopyButton size="sm" variant="outline" showLabel label="results" text={() => toTsv(result.columns, result.rows)}
                  title="Copy the rows as tab-separated text, which a spreadsheet pastes into columns" />
                {/* Export: the rows shown, as TSV to this computer; the arrow
                    beside it has the full-query choices, kept where the query
                    runs or sent here. */}
                <span className="export-split">
                  <Button size="sm" variant="outline" loading={exporting} onClick={() => exportRows(result)}
                    title="The rows shown, at most 2,000, as tab-separated text, saved to your computer">
                    Export
                  </Button>
                  {exportFullOffered && (
                    <ActionMenu
                      label="More export choices"
                      align="end"
                      triggerClassName={buttonClasses({ variant: 'outline', size: 'sm' })}
                      items={[
                        {
                          label: 'Full query, kept on the server',
                          description: `Every matching row, written where the query runs${exportRemoteHost ? ` (on ${exportRemoteHost})` : ''}. Can be large.`,
                          disabled: exporting,
                          onClick: () => void exportAll('server'),
                        },
                        ...(exportDownloadOffered ? [{
                          label: 'Full query, downloaded',
                          description: 'Every matching row, sent to this computer. Can be large or slow.',
                          disabled: exporting,
                          onClick: () => void exportAll('download'),
                        }] : []),
                      ]}
                    >
                      <ChevronDownIcon aria-hidden="true" />
                    </ActionMenu>
                  )}
                </span>
              </span>
            </div>
          )}
          {exported && (
            <Callout tone={exported.folderWarning || exported.warning ? 'warning' : 'success'} live className="query-exported">
              <div>
                Wrote {exported.rows.toLocaleString()} {exported.rows === 1 ? 'row' : 'rows'} to <code>{exported.path}</code>.
              </div>
              {exported.download?.length > 0 && (
                <div>
                  Download: {exported.download.map((d, i) => (
                    <span key={d}>{i > 0 && ', '}<a href={d} download>{baseName(exported.files?.[i] ?? d)}</a></span>
                  ))}
                </div>
              )}
              {exported.folderWarning && <div className="query-export-warning">{exported.folderWarning}</div>}
              {exported.warning && <div className="query-export-warning">{exported.warning}</div>}
              <OmittedLine omitted={exported.omitted} what="query" />
            </Callout>
          )}
          {downloaded && (
            <Callout tone="success" live className="query-exported">
              Downloading {downloaded.rows.toLocaleString()} {downloaded.rows === 1 ? 'row' : 'rows'} as <code>{downloaded.name}</code>. It is saved as it arrives, in your Downloads folder.
            </Callout>
          )}
          {exportError && <Callout tone="error" live className="query-export-error">{exportError}</Callout>}
          <Table stickyHeader density="compact" borderless wrapperClassName="table-scroll">
            {pathCol >= 0 && <Table.Header className="sel-col" />}
            {/* Named as the server names them (a raw SELECT's AS aliases); two may share a name. */}
            {result.columns.map((c, j) => <Table.Header key={j}>{c}</Table.Header>)}
            {result.rows.map((r, i) => (
              <tr key={i} className={pathCol >= 0 && r[pathCol] && sel.has(keyOfRow(i)) ? 'multi' : ''}>
                {pathCol >= 0 && (
                  <Table.Item className="sel-col" title={rowLibrary(i) === 'all' ? NOT_ONE : isTop(i) ? 'A library\'s top folder cannot be labeled or transferred from here.' : undefined}>
                    {r[pathCol] && <RowCheck checked={sel.has(keyOfRow(i))} onToggle={() => toggleSel(keyOfRow(i))} />}
                  </Table.Item>
                )}
                {r.map((cell, j) => {
                  const isBytes = result.columns[j] === 'bytes'
                  const looksPath = result.columns[j] !== 'library' && (result.columns[j] === 'path' || result.columns[j] === 'directory' || cell.includes('/'))
                  return (
                    <Table.Item key={j} className={looksPath ? 'cell-path' : ''}
                      onClick={looksPath ? () => maybeOpen(cell, i, j) : undefined}>
                      {isBytes ? fmtBytes(cell) : cell}
                    </Table.Item>
                  )
                })}
              </tr>
            ))}
          </Table>
        </div>
      )}
      {tagMenuOpen && items.length > 0 && (
        <TagMenu
          items={items}
          onClose={() => setTagMenuOpen(false)}
        />
      )}
      {transferOpen && items.length > 0 && (
        <ResultsTransferDialog items={items} noun={result?.columns[pathCol] === 'directory' ? 'folder' : 'file'}
          labels={Object.fromEntries(libraries.map(l => [l.id, libraryLabel(l, cfg.signIn)]))}
          onClose={() => setTransferOpen(false)}
          onDone={started => { setTransferOpen(false); if (started.length) setSel(new Set()) }} />
      )}
    </div>
  )
}
