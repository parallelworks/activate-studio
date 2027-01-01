import { useEffect, useState, type ReactNode } from 'react'
import { Button, Callout, Input, Loader, Modal, Textarea, toast } from '@parallelworks/ui'
import { api, type AllSkipLists, type SkipLists } from '../api'
import { IndexGroup } from './IndexGroup'

/**
 * What is left out of an index the Studio builds: folders, by name, which
 * are not indexed at all (gufi_dir2index's skip file), and file types,
 * whose files keep their names but are not read for text or meaning. The
 * lists for all libraries (the main folder's, in Settings, Indexing) and
 * each library's own, on its card; the Add a library forms add to them.
 * Each edits the plain text files a person can also edit by hand
 * (skip-dirs.txt and skip-types.txt), and applies at the next sync.
 */

const errText = (e: unknown) => String((e as Error)?.message ?? e)

/** Names typed one a line or with commas between, as a list. */
export function listOf(text: string): string[] {
  return text.split(/[\n,]/).map(s => s.trim()).filter(Boolean)
}

export const DIRS_HELP = 'Folder names, one a line. A folder with one of these names is not indexed, wherever it is.'
export const TYPES_HELP = 'File endings such as .iso, one a line. Their files keep their names in the index; their text and meaning are not read.'
const WHERE_NOT = 'They do not apply to an index connected as it is, or to one built on another system.'

/** A list in a sentence: its names, or none. */
function Names({ names }: { names: string[] }) {
  if (!names.length) return <span className="muted">none</span>
  return <span className="leave-out-names">{names.map((n, i) => <span key={n}>{i > 0 && ', '}<code>{n}</code></span>)}</span>
}

/** The two lists, to read. */
function ListsView({ dirs, types }: { dirs: string[]; types: string[] }) {
  return (
    <dl className="leave-out-lists">
      <dt>Folders</dt><dd><Names names={dirs} /></dd>
      <dt>File types</dt><dd><Names names={types} /></dd>
    </dl>
  )
}

/** Edits two lists, one name a line. */
function ListsDialog({ open, title, description, dirs, types, onSave, onClose, extra }: {
  open: boolean
  title: string
  description: ReactNode
  dirs: string[]
  types: string[]
  onSave: (dirs: string[], types: string[]) => Promise<void>
  onClose: () => void
  /** Beside Save, such as Use the lists for all libraries. */
  extra?: ReactNode
}) {
  const [d, setD] = useState('')
  const [t, setT] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    if (open) { setD(dirs.join('\n')); setT(types.join('\n')); setError('') }
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps
  const save = async () => {
    setSaving(true); setError('')
    try { await onSave(listOf(d), listOf(t)) } catch (e) { setError(errText(e)) } finally { setSaving(false) }
  }
  return (
    <Modal open={open} onClose={onClose} size="md" title={title} description={description}
      footer={(
        <>
          {extra}
          <Button variant="secondary" onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={saving} onClick={() => void save()}>Save</Button>
        </>
      )}>
      <div className="leave-out-edit">
        <Textarea label="Folders left out" mono rows={8} spellCheck={false} value={d} onChange={e => setD(e.target.value)} description={DIRS_HELP} />
        <Textarea label="File types left out" mono rows={4} spellCheck={false} value={t} onChange={e => setT(e.target.value)}
          placeholder={'.iso\n.vmdk\n.tmp'} description={TYPES_HELP} />
        {error && <Callout tone="error" live>{error}</Callout>}
      </div>
    </Modal>
  )
}

/** Settings, Indexing, Building: the lists for all libraries. */
export function AllLeaveOut({ main, locked }: {
  /** The main library's name, as every page calls it. */
  main: string
  locked?: string | null
}) {
  const [lists, setLists] = useState<AllSkipLists | null>(null)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState(false)
  useEffect(() => {
    api.indexSkip().then(l => {
      // A server without these routes answers something else.
      if (!Array.isArray(l?.dirs)) throw new Error('This server does not offer the lists of what is left out.')
      setLists(l); setError('')
    }).catch(e => setError(errText(e)))
  }, [])
  const save = async (dirs: string[], types: string[]) => {
    setLists(await api.saveIndexSkip({ dirs, types }))
    setEditing(false)
    toast.success('Saved. It applies at the next sync of each library that follows the lists.')
  }
  return (
    <IndexGroup title="What is left out" help={`Folders and file types left out of ${main} and of each library the Studio builds here.`}
      actions={lists && <Button variant="secondary" size="sm" disabled={!!locked || !!lists.unread} onClick={() => setEditing(true)}>Change…</Button>}>
      {error && <Callout tone="error">{error}</Callout>}
      {lists?.unread && <Callout tone="warning">{lists.unread}</Callout>}
      {!lists ? !error && <Loader inline size={16} label="Loading…" /> : (
        <>
          <ListsView dirs={lists.dirs} types={lists.types} />
          <p className="ix-note">
            A library with lists of its own keeps them; the others follow these. {WHERE_NOT} A change applies at the next sync.
          </p>
          <ListsDialog open={editing} onClose={() => setEditing(false)} title="What is left out of every library"
            description={`${main} and each library that follows these lists. A change applies at the next sync.`}
            dirs={lists.dirs} types={lists.types} onSave={save} />
        </>
      )}
    </IndexGroup>
  )
}

/** On a library's card: what it leaves out, and Change. */
export function LibraryLeaveOut({ id, label, disabled }: { id: string; label: string; disabled?: boolean }) {
  const [lists, setLists] = useState<SkipLists | null>(null)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState(false)
  const [resetting, setResetting] = useState(false)
  useEffect(() => {
    api.librarySkip(id).then(l => {
      if (!Array.isArray(l?.dirs)) throw new Error('could not be read')
      setLists(l); setError('')
    }).catch(e => setError(errText(e)))
  }, [id])
  if (error) return <span className="muted">{error}</span>
  if (!lists) return <span className="muted">…</span>
  const own = lists.ownDirs || lists.ownTypes
  // Whose lists: one of them may be its own while the other follows.
  const whose = lists.ownDirs && lists.ownTypes ? 'its own lists'
    : lists.ownDirs ? 'its own folder names' : lists.ownTypes ? 'its own file types' : 'the lists for all libraries'
  const ownNote = lists.ownDirs && lists.ownTypes ? 'Its own lists: a change to the lists for all libraries does not reach them.'
    : lists.ownDirs ? 'Its own folder names: a change to the lists for all libraries does not reach them. Its file types follow them.'
      : 'Its own file types: a change to the lists for all libraries does not reach them. Its folder names follow them.'
  const save = async (dirs: string[], types: string[]) => {
    setLists(await api.saveLibrarySkip(id, { dirs, types }))
    setEditing(false)
    toast.success(`Saved. It applies at the next sync of ${label}.`)
  }
  const follow = async () => {
    setResetting(true)
    try {
      setLists(await api.saveLibrarySkip(id, { follow: true }))
      setEditing(false)
      toast.success(`${label} follows the lists for all libraries again, from its next sync.`)
    } catch (e) { toast.error(errText(e)) } finally { setResetting(false) }
  }
  const count = (n: number, one: string, many: string) => (n === 0 ? `no ${many}` : n === 1 ? `1 ${one}` : `${n} ${many}`)
  return (
    <span className="leave-out-row">
      <span>
        {count(lists.dirs.length, 'folder name', 'folder names')}, {count(lists.types.length, 'file type', 'file types')}
        <span className="muted">, {whose}</span>
        {lists.unread && <span className="muted" role="note"> {lists.unread}</span>}
      </span>
      <Button variant="ghost" size="xs" disabled={disabled || !!lists.unread} aria-label={`Change what ${label} leaves out`} onClick={() => setEditing(true)}>Change…</Button>
      <ListsDialog open={editing} onClose={() => setEditing(false)} title={`What ${label} leaves out`}
        description={own
          ? `${ownNote} A change applies at its next sync.`
          : 'It follows the lists for all libraries, under Settings, Indexing. A change here gives it lists of its own. A change applies at its next sync.'}
        dirs={lists.dirs} types={lists.types} onSave={save}
        extra={own && <Button variant="ghost" loading={resetting} onClick={() => void follow()}>Use the lists for all libraries</Button>} />
    </span>
  )
}

/** In an Add a library form: what to leave out besides the lists for all. */
export interface LeaveOutAsked { dirs: string; types: string }
export const NO_LEAVE_OUT: LeaveOutAsked = { dirs: '', types: '' }

/** The body's leaveOut, or nothing where none was typed. */
export function leaveOutBody(v: LeaveOutAsked): { leaveOut?: { dirs: string[]; types: string[] } } {
  const dirs = listOf(v.dirs)
  const types = listOf(v.types)
  return dirs.length || types.length ? { leaveOut: { dirs, types } } : {}
}

export function LeaveOutFields({ value, onChange, disabled, size }: { value: LeaveOutAsked; onChange: (v: LeaveOutAsked) => void; disabled?: boolean; size?: 'sm' }) {
  return (
    <>
      <Input label="Also leave out folders named" hint="optional" size={size} mono spellCheck={false} placeholder="Archive, scratch" value={value.dirs} disabled={disabled}
        description="Besides those every library leaves out, such as .git and .snapshot, under Settings, Indexing."
        onChange={e => onChange({ ...value, dirs: e.target.value })} />
      <Input label="Leave out files of these types" hint="optional" size={size} mono spellCheck={false} placeholder=".iso, .vmdk, .tmp" value={value.types} disabled={disabled}
        description="Their files keep their names in the index; their text is not read."
        onChange={e => onChange({ ...value, types: e.target.value })} />
    </>
  )
}
