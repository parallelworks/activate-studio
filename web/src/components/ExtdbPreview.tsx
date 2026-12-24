import { useEffect, useState } from 'react'
import { Button, Callout, CopyButton, ExternalLink, StatusLabel, Switch, useConfirm } from '@parallelworks/ui'
import { okJSON } from '../api'
import { OWN_REQUEST } from '../ownRequest'
import { onLibrariesChanged } from '../libraryWatch'

/** The preview's page in the repository, and its issue. */
export const EXTDB_DOC_URL = 'https://github.com/parallelworks/activate-studio/blob/main/docs/EXTDB-PREVIEW.md'
export const EXTDB_ISSUE_URL = 'https://github.com/parallelworks/activate-studio/issues/1048'

/** A library as GET /api/extdb gives it (libapi/extdbpreview.go). */
export interface ExtdbLibrary {
  id: string
  label: string
  /** remote: built on another system (host), and written there. */
  kind: 'folder' | 'bucket' | 'remote'
  host?: string
  /** Its GUFI index (the tree gufi_query and gufi_vt are pointed at). */
  index: string
  /** Its spread tree's top, and the ext tree under it. */
  spread: string
  extTree: string
  artifact: string
  /** "ext" once written in GUFI's format, "studio" until then. */
  format: 'ext' | 'studio'
  fsid?: string
  writtenAt?: string
  files?: number
  shards?: number
  /** Its text, and its vectors where they were moved, are in its shards
   *  alone: the Studio's own tables are dropped from its index. */
  extOnly?: boolean
  /** Files whose text stays in its index's own tables: GUFI's format
   *  cannot key them (an inode above 2^63-1, as a Samba share gives). */
  kept?: number
  /** Shards given ext_vectors. */
  vectors?: number
  writing: boolean
  /** A library on another system being built: its build writes the format. */
  building?: boolean
  error?: string
  /** A write stopped partway: what its row says. */
  stopped?: string
  /** A write that may still be running elsewhere: by whom ("process N on
   *  HOST since T"). Write now waits for it; Write anyway does not. */
  running?: string
}

export interface ExtdbStatus {
  preview: boolean
  gufiBin: string
  issue: string
  vectorsOn: boolean
  libraries: ExtdbLibrary[]
}

export const extdbStatus = () => fetch('/api/extdb', { headers: OWN_REQUEST }).then(r => okJSON<ExtdbStatus>(r))
export const extdbWrite = (id: string, anyway = false) =>
  fetch(`/api/extdb/${encodeURIComponent(id)}/write`, anyway
    ? { method: 'POST', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ anyway: true }) }
    : { method: 'POST', headers: OWN_REQUEST }).then(r => okJSON<{ ok: boolean }>(r))

/** A path and a button that copies it. */
function PathRow({ label, path }: { label: string; path: string }) {
  return (
    <div className="extdb-path">
      <span className="muted">{label}</span>
      <code>{path}</code>
      <CopyButton text={path} label={`${label} path`} />
    </div>
  )
}

/**
 * Feature previews, GUFI common external database schema: the switch (its
 * value is the Settings form's extdbPreview, saved with the section) and,
 * while the saved setting is on, each library's paths for GUFI's tools,
 * its format, and Write now. Off, the libraries already converted are
 * named, since they stay in GUFI's format.
 */
export function ExtdbPreview({ checked, saved, disabled, onChange }: { checked: boolean; saved: boolean; disabled?: boolean; onChange: (on: boolean) => void }) {
  const [st, setSt] = useState<ExtdbStatus | null>(null)
  const [error, setError] = useState('')
  const [asked, setAsked] = useState<Record<string, boolean>>({})
  const { confirm, dialog } = useConfirm()

  const load = () => extdbStatus().then(s => { setSt({ ...s, libraries: s.libraries ?? [] }); setError('') }, e => setError(String((e as Error).message ?? e)))
  useEffect(() => { void load() }, [saved])
  // A library added while Settings stays mounted, hidden.
  useEffect(() => onLibrariesChanged(() => void load()), [])
  // While a write waits or runs, or a build there writes, look again
  // every two seconds.
  const busy = !!st?.libraries.some(l => l.writing || l.building)
  useEffect(() => {
    if (!busy) return
    const t = setInterval(() => void load(), 2000)
    return () => clearInterval(t)
  }, [busy])

  const write = async (id: string, anyway = false) => {
    setAsked(a => ({ ...a, [id]: true }))
    try {
      await extdbWrite(id, anyway)
      await load()
    } catch (e) {
      setError(String((e as Error).message ?? e))
    } finally {
      setAsked(a => ({ ...a, [id]: false }))
    }
  }

  // A write that may still be running elsewhere is not started again by a
  // plain press: Write anyway asks first.
  const writeAnyway = (l: ExtdbLibrary) => void confirm({
    title: `Write ${l.label} anyway?`,
    description: `A write of this library may still be running: ${l.running}. Two writes at once can damage the index, until the Studio locks each index against a second write.`,
    confirmLabel: 'Write anyway', destructive: true, onConfirm: () => write(l.id, true),
  })

  const converted = st?.libraries.filter(l => l.format === 'ext') ?? []
  return (
    <div className="extdb-preview" data-testid="extdb-preview">
      <div className="access-switch">
        <Switch disabled={disabled} checked={checked} onCheckedChange={onChange} onLabel="On" offLabel="Off" aria-label="GUFI common external database schema" />
        <span>GUFI common external database schema</span>
      </div>
      <p className="muted view-sub">
        Writes each library's text into external databases in the common schema GUFI is adopting, so GUFI's own
        tools (<code>gufi_query</code> and <code>gufi_vt</code> with <code>--external-copy ext</code>) can search it. A
        library is converted after its next index update, or with Write now, from what its index already holds: no
        file is read again, and its older <code>studio_*</code> databases are removed. Once converted, a library keeps
        its text and vectors in GUFI's format alone: the Studio's own copies in its index are dropped, and each later
        update writes only the folders it changed. A library built on another system is written there, as you. Turning
        this off stops converting libraries, and those already converted stay in the new format and stay searchable. Vectors for
        search by meaning are written with the text, so Write now on a large bucket library takes a while. The schema
        is not released yet, so a later Studio may rewrite these files.{' '}
        <ExternalLink href={EXTDB_DOC_URL}>How it works and its risks</ExternalLink>
        {' · '}
        <ExternalLink href={EXTDB_ISSUE_URL}>The preview's issue</ExternalLink>
      </p>
      {saved && st && !st.vectorsOn && (
        <p className="muted" data-testid="extdb-no-vectors">
          This server sets <code>EXTDB_VECTORS=0</code>, so libraries are written with their text alone.
        </p>
      )}
      {error && <Callout tone="error">{error}</Callout>}
      {saved && st && (
        <div className="extdb-libraries">
          {st.libraries.length === 0 && <p className="muted">No library is indexed here yet.</p>}
          {st.libraries.map(l => {
            const on = l.kind === 'remote' && l.host ? ` on ${l.host}` : ''
            // A library on another system in GUFI's format is written again
            // by its next build there, not by Write now.
            const done = l.kind === 'remote' && l.format === 'ext'
            return (
            <div key={l.id} className="extdb-library" data-testid={`extdb-${l.id}`}>
              <div className="extdb-head">
                <strong>{l.label}</strong>
                {on && <span className="muted">{on.trim()}</span>}
                <StatusLabel variant={l.error || l.stopped || l.running ? 'warning' : l.format === 'ext' ? 'success' : 'muted'}>
                  {l.writing ? 'Writing…' : l.building ? 'Building…' : l.format === 'ext' ? 'GUFI format' : "Studio's own format"}
                </StatusLabel>
                {l.running && !l.writing
                  ? <Button size="sm" variant="secondary" onClick={() => writeAnyway(l)} loading={asked[l.id]} disabled={l.building || asked[l.id]}>Write anyway</Button>
                  : <Button size="sm" variant="secondary" onClick={() => void write(l.id)} loading={asked[l.id]} disabled={l.writing || l.building || asked[l.id] || done}>Write now</Button>}
              </div>
              <PathRow label="GUFI index" path={l.index} />
              <PathRow label="ext spread tree" path={l.extTree} />
              {l.format === 'ext' && (
                <p className="muted extdb-facts">
                  {l.files ?? 0} files in {l.shards ?? 0} shards{l.vectors ? `, ${l.vectors} with vectors` : ''}
                  {l.kept ? `; ${l.kept} ${l.kept === 1 ? 'file keeps its' : 'files keep their'} text in its index's own tables`
                    : l.extOnly ? ", and no copy in its index's own tables" : ''}
                  {l.fsid ? <>; file system id <code>{l.fsid}</code></> : null}
                  {l.writtenAt ? `; written ${new Date(l.writtenAt).toLocaleString()}` : ''}
                </p>
              )}
              {l.stopped && <p className="extdb-facts">{l.stopped}</p>}
              {l.running && <p className="extdb-facts">Writing may still be running: {l.running}.</p>}
              {l.error && <p className="muted extdb-facts">{l.error}</p>}
            </div>
            )
          })}
        </div>
      )}
      {!saved && converted.length > 0 && (
        <p className="muted" data-testid="extdb-kept">
          Kept in the GUFI format: {converted.map(l => l.label).join(', ')}.
        </p>
      )}
      {dialog}
    </div>
  )
}
