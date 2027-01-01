import { useEffect, useRef, useState } from 'react'
import { shownInterval } from '../live'
import { AUTO_REQUEST, OWN_REQUEST } from '../ownRequest'
import { Callout, Loader, RefreshButton, StatTile, StatTileGroup, Table } from '@parallelworks/ui'
import { api, type FormatReadiness } from '../api'
import { useLabelVocabulary } from '../labelVocabulary'
import { indexSummary, phaseLine, useIndexStatus } from '../indexActivity'
import { useShared } from '../statusShare'
import { IndexControls, IndexJobView, IndexRuns, IndexScanView, LastBuild, useIndexControls } from '../components/IndexActivity'
import { SemanticMap, TopologyMap } from '../components/CorpusMaps'
import { currentLibrary, onLibraryChange } from '../api'
import type { LibraryStats } from '../api'
import { LibrarySwitch } from '../components/LibrarySwitch'
import { aiOn, useAppConfig } from '../config'
import { plural } from '../plural'
import { closedSaid } from '../assistantFolders'
import { MachineLabel } from '../components/MachineLabel'

interface ExtRow { ext: string; count: number; bytes: number }
interface QueryResult { columns: string[]; rows: string[][]; rowLibraries?: string[] }

/**
 * A file list's rows read by column name. An answer across libraries leads
 * with the library's name, which shifted every position by one; rowLibraries
 * says which library each row came from, and such a file opens as
 * <library>/<path>, as the Query page opens it.
 */
export function fileRows(r: QueryResult): { key: string; path: string; bytes: number; modified: string; library: string | null; open: string }[] {
  const at = (name: string) => r.columns.indexOf(name)
  const [path, bytes, modified, library] = [at('path'), at('bytes'), at('modified'), at('library')]
  return r.rows.map((row, i) => {
    const lib = r.rowLibraries?.[i]
    const p = row[path] ?? ''
    return {
      key: `${lib ?? ''}:${p}`, path: p, bytes: Number(row[bytes]), modified: row[modified] ?? '',
      library: library >= 0 ? row[library] : null,
      open: library >= 0 && lib && lib !== 'all' ? `${lib}/${p}` : p,
    }
  })
}

export function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`
  if (n < 1024 ** 4) return `${(n / 1024 ** 3).toFixed(2)} GB`
  if (n < 1024 ** 5) return `${(n / 1024 ** 4).toFixed(2)} TB`
  return `${(n / 1024 ** 5).toFixed(2)} PB`
}

function ago(iso: string | null): string {
  // Null just means no sweep has completed since the server started.
  if (!iso) return 'pending'
  const s = Math.max(0, (Date.now() - Date.parse(iso)) / 1000)
  if (s < 90) return `${Math.round(s)}s ago`
  if (s < 5400) return `${Math.round(s / 60)}m ago`
  return `${Math.round(s / 3600)}h ago`
}

/** Hand a builder query to the Query view and switch to it. */
function jumpToQuery(filters: { field: string; op: string; value: string }[], sort = 'size') {
  window.dispatchEvent(new CustomEvent('ade-run-query', {
    detail: { builder: { source: 'files', filters, groupBy: 'none', sort, dir: 'desc', limit: 100, subtree: '' } },
  }))
  location.hash = '#view=query'
}

export function OverviewView({ active = true, onOpen }: { active?: boolean; onOpen: (path: string) => void }) {
  const [stats, setStats] = useState<{ files?: number; dirs?: number; totalBytes?: number; byExt?: ExtRow[]; libraries?: LibraryStats[]; nested?: string } | null>(null)
  const cfg = useAppConfig()
  // The index status every view shows; the page follows a running job.
  const idx = useIndexStatus()
  const controls = useIndexControls()
  const { authEnabled } = useShared()
  const [missing, setMissing] = useState<FormatReadiness[]>([])
  const [updatedAt, setUpdatedAt] = useState<number | null>(null)
  const tags = useLabelVocabulary()
  const [largest, setLargest] = useState<QueryResult | null>(null)
  const [recent, setRecent] = useState<QueryResult | null>(null)
  const [activity, setActivity] = useState<{ conversations: number; latest: string | null; transcripts: number; attachments: number } | null>(null)

  // Loaded again when the library changes or the index does (a sync, a
  // delete, an upload), so the page never shows a stale count.
  const [epoch, setEpoch] = useState(0)
  // The library the page shows, which the maps follow and which decides
  // whether the main library's index runs belong here.
  const [pageLib, setPageLib] = useState(currentLibrary)
  // Whether the next load is for Refresh pressed: only such a load may
  // sign in again to a computer that refused it. Opening the page, the
  // library set (which the Studio also does as it starts), or a change
  // elsewhere reads by itself (AUTO_REQUEST).
  const byPerson = useRef(false)
  useEffect(() => {
    const bump = () => setEpoch(e => e + 1)
    const off = onLibraryChange(() => { setPageLib(currentLibrary()); bump() })
    window.addEventListener('ade-kb-changed', bump)
    return () => { off(); window.removeEventListener('ade-kb-changed', bump) }
  }, [])
  // A library on a cluster takes seconds to count. Its figures are cleared
  // while they load, so the last library's numbers never stand in for it,
  // and an answer for a library no longer selected is dropped.
  const [loading, setLoading] = useState(true)
  // Why the library's counts and queries were refused, as the server said
  // it: a refusal of the shared library's folder permissions (on, or not
  // known). Nothing is left loading then; any other error is as before.
  const [refused, setRefused] = useState<string | null>(null)
  // The counts' own refusal: the tiles and Storage by file type follow the
  // counts alone, loading until they answer, whatever the lists were told.
  const [countsRefused, setCountsRefused] = useState(false)
  // What the page says before anything is asked for, where its lists and
  // the meaning map read the shared library and its folder permissions
  // close them: the same as a refusal would, naming both.
  const closed = pageLib === 'kb' || pageLib === 'all' ? closedSaid(cfg.libraries ?? [], 'stats') : null
  const waiters = useRef<(() => void)[]>([])
  useEffect(() => {
    let live = true
    const keep = <T,>(set: (v: T) => void) => (v: T) => { if (live) set(v) }
    setStats(null); setLargest(null); setRecent(null); setLoading(true); setRefused(null); setCountsRefused(false)
    const refusal = (status: number, said: unknown, folders: unknown) => {
      const is = live && folders === true && (status === 403 || status === 503) && typeof said === 'string' && !!said
      if (is) setRefused(said)
      return is
    }
    api.stats().then(keep(setStats)).catch((e: { status?: number; message?: string; folderPermissions?: boolean }) => {
      if (refusal(e.status ?? 0, e.message, e.folderPermissions)) setCountsRefused(true)
    }).finally(() => {
      if (!live) return
      setLoading(false)
      setUpdatedAt(Date.now())
      for (const done of waiters.current.splice(0)) done()
    })
    api.extractors().then(r => { if (live) setMissing(r.missing ?? []) }).catch(() => {})
    const asked = byPerson.current
    byPerson.current = false
    const q = (body: unknown, set: (r: QueryResult) => void) =>
      fetch('/api/query', { method: 'POST', headers: { ...(asked ? OWN_REQUEST : AUTO_REQUEST), 'Content-Type': 'application/json' }, body: JSON.stringify({ ...(body as object), ...(currentLibrary() !== 'kb' ? { library: currentLibrary() } : {}) }) })
        // An error payload parses as JSON too; only a shape with rows is a result.
        .then(async r => {
          const body = await r.json()
          if (!r.ok) refusal(r.status, body?.error, body?.folderPermissions)
          else if (live && Array.isArray(body?.rows)) set(body)
        }).catch(() => {})
    q({ canned: 'largest', n: 8 }, setLargest)
    q({ canned: 'recent', n: 8, days: 7 }, setRecent)
    return () => { live = false }
  }, [epoch])

  // Chat activity, read only while AI features are on: the card is gone
  // with them.
  const aiEnabled = aiOn(cfg)
  useEffect(() => {
    if (!cfg.loaded || !aiEnabled) return
    let live = true
    Promise.all([
      fetch('/api/chat/conversations').then(r => r.json()).catch(() => []),
      fetch('/api/kb/tree?path=chat-sessions', { headers: AUTO_REQUEST }).then(r => r.json()).catch(() => []),
      fetch('/api/chat/attachments?limit=1&offset=0').then(r => r.json()).catch(() => ({ total: 0 })),
    ]).then(([convs, transcripts, atts]) => {
      if (!live) return
      const list = Array.isArray(convs) ? convs : []
      setActivity({
        conversations: list.length,
        latest: list[0]?.title ?? null,
        transcripts: Array.isArray(transcripts) ? transcripts.length : 0,
        attachments: atts?.total ?? 0,
      })
    }).catch(() => {})
    return () => { live = false }
  }, [epoch, aiEnabled, cfg.loaded])

  // The view stays mounted while another page is open, so a change made
  // there (an upload, a delete) has to reach it.
  useEffect(() => {
    const onChange = () => setEpoch(e => e + 1)
    window.addEventListener('ade-kb-changed', onChange)
    return () => window.removeEventListener('ade-kb-changed', onChange)
  }, [])

  // While a job runs, the counts are read again every few seconds, so the
  // page grows with the index; the whole page reloads when the job ends.
  const running = !!idx?.running
  useEffect(() => {
    if (!running || !active) return
    return shownInterval(() => {
      api.stats().then(s => { setStats(s); setUpdatedAt(Date.now()) }).catch(() => {})
    }, 5000)
  }, [running, active])
  // Resolves once the counts are back, so the button spins until then.
  const refresh = () => new Promise<void>(resolve => { waiters.current.push(resolve); byPerson.current = true; setEpoch(e => e + 1) })
  const ix = indexSummary(idx, stats?.files)

  const byExt = [...(stats?.byExt ?? [])].filter(e => e.ext !== "(none)").sort((a, b) => b.bytes - a.bytes).slice(0, 12)
  const maxBytes = Math.max(...byExt.map(e => e.bytes), 1)

  return (
    <div className="overview-view">
      <div className="scope-bar">
        {(cfg.libraries?.length ?? 0) > 1 && (
          <>
            <span className="muted">Statistics for</span>
            <LibrarySwitch libraries={cfg.libraries ?? []} />
          </>
        )}
        {loading && <Loader inline size={14} label="Counting…" />}
        <span className="ov-refresh"><RefreshButton onRefresh={refresh} updatedAt={updatedAt ?? undefined} size="sm" /></span>
      </div>
      {(idx?.job || idx?.scan) && (
        <section className="card ov-index-job" aria-label="Indexing">
          {idx.job
            ? <IndexJobView job={idx.job} onStop={() => void controls.stop()} stopping={controls.busy === 'stop'} />
            : idx.scan && <IndexScanView scan={idx.scan} />}
        </section>
      )}
      <StatTileGroup className="ov-tiles">
        <StatTile value={countsRefused && !stats ? 'n/a' : stats?.files ?? 0} loading={!stats && !countsRefused} label="files indexed" />
        <StatTile value={countsRefused && !stats ? 'n/a' : stats?.dirs ?? 0} loading={!stats && !countsRefused} label="directories" />
        <StatTile value={countsRefused && !stats ? 'n/a' : stats?.totalBytes ? fmtBytes(stats.totalBytes) : 0} loading={!stats && !countsRefused} label="corpus size" />
        <StatTile
          value={<span title={ix.detail ?? undefined}>{ix.running ? (phaseLine(idx?.job) ?? 'indexing') : ix.tone === 'success' ? 'healthy' : ix.tone === 'muted' ? 'not built' : 'attention'}</span>}
          label={ix.running ? 'indexing now' : `index · sync ${ago(idx?.lastSweepAt ?? null)}`}
          lamp={ix.tone === 'muted' ? { off: true } : { variant: ix.tone, pulse: ix.pulse }}
        />
        <StatTile value={tags.length} label="labels in use" />
      </StatTileGroup>
      {/* Across libraries, one inside another's folder: its files are counted once in the totals, though each line below keeps its own count. */}
      {stats?.nested && <p className="muted ov-nested">{stats.nested}</p>}
      {stats?.libraries && (
        <Table density="compact" wrapperClassName="ov-libraries">
          <Table.Header>Library</Table.Header>
          <Table.Header>Files</Table.Header>
          <Table.Header>Directories</Table.Header>
          <Table.Header>Size</Table.Header>
          {stats.libraries.map(l => (
            <tr key={l.id}>
              <Table.Item>{l.label}{l.site ? <span className="muted"> on <MachineLabel machine={{ name: l.site }} /></span> : null}</Table.Item>
              {l.available
                ? <><Table.Item>{(l.files ?? 0).toLocaleString()}</Table.Item><Table.Item>{(l.dirs ?? 0).toLocaleString()}</Table.Item><Table.Item>{fmtBytes(l.totalBytes ?? 0)}</Table.Item></>
                : <Table.Item colSpan={3} wrap className="muted">{l.error ?? 'not available'}</Table.Item>}
            </tr>
          ))}
        </Table>
      )}

      {(closed ?? refused) && <Callout tone="info">{closed ?? refused}</Callout>}

      {idx?.lastError && !idx.running && (
        <Callout tone="error">Last index job reported: {idx.lastError.slice(0, 300)}</Callout>
      )}
      {idx?.incomplete && !idx.running && !idx.lastError && <Callout tone="warning">{ix.detail}</Callout>}

      {/* A format with no reader indexes as its filename, which is worth
          saying out loud rather than leaving to be discovered. Optional
          readers (pdftotext where downmark reads PDFs) are not listed. */}
      {missing.length > 0 && (
        <Callout tone="info" title="Some files index by name only">
          {missing.map(m => <div key={m.formats}><strong>{m.formats}</strong>: {m.note}</div>)}
        </Callout>
      )}

      <div className="ov-grid">
        <section className="card ov-chart">
          <h3>Storage by file type</h3>
          <div className="ov-bars">
            {byExt.map(e => (
              <div className="ov-bar-row ov-click" key={e.ext}
                title={`${e.ext}: ${fmtBytes(e.bytes)} across ${plural(e.count, 'file')}. Click to list them in Query.`}
                onClick={() => jumpToQuery([{ field: 'extension', op: 'eq', value: e.ext }])}>
                <span className="ov-bar-label">.{e.ext}</span>
                <div className="ov-bar-track">
                  <div className="ov-bar-fill" style={{ width: `${Math.max((e.bytes / maxBytes) * 100, 1)}%` }} />
                </div>
                <span className="ov-bar-value">{fmtBytes(e.bytes)} · {plural(e.count, 'file')}</span>
              </div>
            ))}
          </div>
          {countsRefused && !stats && <p className="muted pad">Not available.</p>}
        </section>

        <section className="card ov-list">
          <h3>Largest files</h3>
          {largest ? fileRows(largest).map(f => (
            <div className="ov-row" key={f.key} onClick={() => onOpen(f.open)} title={f.library ? `${f.library}: ${f.path}` : undefined}>
              <span className="ov-row-path">{f.path}</span>
              {f.library && <span className="ov-row-library">{f.library}</span>}
              <span className="ov-row-meta">{fmtBytes(f.bytes)}</span>
            </div>
          )) : refused ? <p className="muted pad">Not available.</p> : <Loader size={24} />}
        </section>

        <section className="card ov-list">
          <h3>Changed in the last 7 days</h3>
          {recent?.rows.length === 0 && <p className="muted pad">No changes recorded.</p>}
          {recent ? fileRows(recent).map(f => (
            <div className="ov-row" key={f.key} onClick={() => onOpen(f.open)} title={f.library ? `${f.library}: ${f.path}` : undefined}>
              <span className="ov-row-path">{f.path}</span>
              {f.library && <span className="ov-row-library">{f.library}</span>}
              <span className="ov-row-meta">{f.modified.slice(0, 10)}</span>
            </div>
          )) : refused ? <p className="muted pad">Not available.</p> : <Loader size={24} />}
        </section>

        {tags.length > 0 && (
          <section className="card ov-list">
            <h3>Labels</h3>
            <div className="tag-row ov-tags">
              {tags.map(t => (
                <button key={t.tag} className="tag-pill on" title={`List everything labeled ${t.tag}`}
                  onClick={() => jumpToQuery([{ field: 'label', op: 'eq', value: t.tag }], 'modified')}>
                  {t.tag} <span className="tag-count">{t.count}</span>
                </button>
              ))}
            </div>
          </section>
        )}

        {aiEnabled && <section className="card ov-list">
          <h3>Studio activity</h3>
          <div className="ov-row ov-click" onClick={() => { location.hash = '' }}>
            <span className="ov-row-path">Assistant conversations{activity?.latest ? `, latest: ${activity.latest.slice(0, 48)}` : ''}</span>
            <span className="ov-row-meta">{activity?.conversations ?? '…'}</span>
          </div>
          <div className="ov-row ov-click" onClick={() => jumpToQuery([{ field: 'label', op: 'eq', value: 'chat-session' }], 'modified')}>
            <span className="ov-row-path">Chats saved to the library, searchable in the corpus</span>
            <span className="ov-row-meta">{activity?.transcripts ?? '…'}</span>
          </div>
          <div className="ov-row">
            <span className="ov-row-path">Chat attachments stored under uploads/chat</span>
            <span className="ov-row-meta">{activity?.attachments ?? '…'}</span>
          </div>
        </section>}
      </div>

      {pageLib === 'kb' || pageLib === 'all'
        ? (
          <section className="card ov-list ov-runs">
            <div className="ov-runs-head">
              <h3>Index runs</h3>
              {/* Building is for a single-user install; a deployment that signs
                  users in builds its own index. The log is for everyone. */}
              <IndexControls canDelete={false} canBuild={authEnabled === false} />
            </div>
            <LastBuild status={idx} />
            <IndexRuns runs={idx?.runs ?? []} />
          </section>
        )
        : (
          // The runs listed here are the main library's jobs; another
          // library's index is built and kept apart from them.
          <section className="card ov-list ov-runs">
            <div className="ov-runs-head"><h3>Index runs</h3></div>
            <p className="muted">
              The index runs listed here are the main library&apos;s. {cfg.libraries?.find(l => l.id === pageLib)?.label ?? 'This library'} has its own index,
              whose state and last build are under <a href="#view=settings:libraries">Settings, Indexing, Libraries</a>.
            </p>
          </section>
        )}

      <div className="ov-grid ov-maps">
        <TopologyMap libraries={cfg.libraries ?? []} follow={pageLib} />
        <SemanticMap active={active} onOpen={onOpen} libraries={cfg.libraries ?? []} follow={pageLib} />
      </div>
    </div>
  )
}
