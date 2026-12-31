import { useEffect, useState } from 'react'
import { Button, Field, Select, type SelectItem, toast } from '@parallelworks/ui'
import { api, type FolderShare } from '../api'
import type { MainLibraryAccess } from '../mainLibraryAccess'
import { errText } from './PrimaryFolder'
import { ShareDialog, shareWhom } from './ShareDialog'
import { LibraryOpens } from './LibraryOpens'

/** Who may change files in the main library, and saving another choice. */
export interface MainFiles { value: MainLibraryAccess; save: (v: MainLibraryAccess) => Promise<void> }

const CHOICES: SelectItem<MainLibraryAccess>[] = [
  { value: 'write', label: 'Everyone who signs in' },
  { value: 'add', label: 'Everyone adds; administrators change' },
  { value: 'admins', label: 'Administrators only' },
]

/**
 * A library's card, Access, on a Studio people sign in to: who can open the
 * library and who changes its files, as the server says (Access.who). For
 * the main library its administrators choose who changes files; for a
 * library of the viewer's own, the folders shared from it, each with Stop
 * sharing, and Share….
 */
export function LibraryAccessSection({ id, name, who, files, opens, shares, onChanged }: {
  id: string
  name: string
  who: string
  /** The main library, for its administrators. */
  files?: MainFiles
  /** The main library, for its administrators: who can open it, with
   *  whether indexing runs. */
  opens?: { running: boolean }
  /** The library is the viewer's to share folders of. */
  shares?: boolean
  onChanged: () => void
}) {
  const [saving, setSaving] = useState(false)
  // While the library follows its folders' permissions, or that is not
  // known, only administrators change files, whatever is chosen here: the
  // choice is kept, and back once it is off.
  const [gated, setGated] = useState(false)
  const save = async (v: MainLibraryAccess) => {
    setSaving(true)
    try {
      await files!.save(v)
      toast.success(`Who may change files: ${CHOICES.find(c => c.value === v)!.label}.`)
      onChanged()
    } catch (e) { toast.error(errText(e)) } finally { setSaving(false) }
  }
  return (
    <div className="lib-who">
      <p>{who}</p>
      {opens && <LibraryOpens main={name} running={opens.running} onGate={setGated} onChanged={onChanged} />}
      {files && (
        <Field label="Who may change files" description={gated
          ? `While ${name} follows its folders’ permissions, only administrators change files. The choice here, ${CHOICES.find(c => c.value === files.value)?.label ?? files.value}, is back once that is off.`
          : 'Administrators always may. Each change is in the app log with the account that made it.'}>
          <Select items={CHOICES} value={gated ? 'admins' : files.value} disabled={saving || gated} size="sm" width="content" aria-label={`Who may change files in ${name}`}
            onValueChange={v => { if (v && v !== files.value) void save(v) }} />
        </Field>
      )}
      {shares && <Shares id={id} name={name} onChanged={onChanged} />}
    </div>
  )
}

/** The folders of a library of the viewer's own shared with others. */
function Shares({ id, name, onChanged }: { id: string; name: string; onChanged: () => void }) {
  const [list, setList] = useState<FolderShare[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [sharing, setSharing] = useState(false)
  const [trying, setTrying] = useState(false)
  // Asked by the page itself as the card opens; Try again asks as the
  // person, which tries a computer that refused the sign-in once.
  const load = (auto = true) => api.spaceShares(id, auto).then(r => { setList(r.shares); setError('') }, e => setError(errText(e)))
  useEffect(() => { void load() }, [id]) // eslint-disable-line react-hooks/exhaustive-deps
  const stop = async (s: FolderShare) => {
    setBusy(s.id)
    try {
      await api.removeShare(id, s.id)
      toast.success(`Stopped sharing ${s.path || name} with ${shareWhom(s)}.`)
      await load()
      onChanged()
    } catch (e) { toast.error(errText(e)) } finally { setBusy('') }
  }
  return (
    <>
      {list.length > 0 && (
        <ul className="lib-shares" aria-label={`Shared from ${name}`}>
          {list.map(s => (
            <li key={s.id}>
              <span>{s.path ? <code>{s.path}</code> : 'All of it'} · {shareWhom(s)} · {s.access === 'write' ? 'Read and write' : 'Read'}</span>
              <Button variant="ghost" size="sm" loading={busy === s.id} disabled={!!busy}
                aria-label={`Stop sharing ${s.path || name} with ${shareWhom(s)}`} onClick={() => void stop(s)}>Stop sharing</Button>
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p className="muted">What is shared from it could not be read: {error}{' '}
          <Button variant="ghost" size="sm" loading={trying} disabled={trying} onClick={() => { setTrying(true); void load(false).finally(() => setTrying(false)) }}>Try again</Button>
        </p>
      )}
      <div><Button variant="secondary" size="sm" aria-label={`Share ${name}…`} onClick={() => setSharing(true)}>Share…</Button></div>
      {sharing && <ShareDialog open library={id} path="" onClose={() => { setSharing(false); void load(); onChanged() }} />}
    </>
  )
}
