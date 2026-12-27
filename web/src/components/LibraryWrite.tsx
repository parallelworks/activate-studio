import { useState } from 'react'
import { SegmentedControl, toast } from '@parallelworks/ui'
import { api, type SettingsLibrary } from '../api'
import { errText } from './PrimaryFolder'
import { READ_ONLY_FOLDER } from '../libraryWords'

/**
 * A library card's Access, for a library built here of a folder on this
 * computer on a Studio nobody signs in to (SettingsLibrary.writeChoice):
 * Read only or Read and write, saved as soon as it is chosen. Where the
 * folder cannot be written, the reason, and no choice.
 */
export function LibraryWriteChoice({ library, onSaved }: { library: SettingsLibrary; onSaved: (l: SettingsLibrary) => void }) {
  const [saving, setSaving] = useState(false)
  const choice = library.writeChoice
  if (!choice) return null
  // Its folder not there: the card's own line says why, once.
  if (library.missing) {
    return <div className="lib-write" data-testid="library-write-why"><span>Read only</span><div className="muted">Until its folder is back.</div></div>
  }
  // Another folder than the one indexed, found empty: the card's line says why.
  if (library.emptyOther) {
    return <div className="lib-write" data-testid="library-write-why"><span>Read only</span><div className="muted">Until its drive is connected, or Rebuild uses the folder as it is.</div></div>
  }
  if (choice.why) {
    return <div className="lib-write" data-testid="library-write-why"><span>Read only</span><div className="muted">{choice.why}</div></div>
  }
  const save = async (write: boolean) => {
    setSaving(true)
    try {
      const r = await api.setLibraryWrite(library.id, write)
      toast.success(`${library.label}: ${write ? 'Read and write' : 'Read only'}.`)
      onSaved(r.library)
    } catch (e) { toast.error(errText(e)) } finally { setSaving(false) }
  }
  return (
    <div className="lib-write">
      <SegmentedControl size="sm" label={`Access to ${library.label}`} value={choice.on ? 'write' : 'read'} disabled={saving}
        onValueChange={v => { if ((v === 'write') !== choice.on) void save(v === 'write') }}
        options={[{ value: 'read', label: 'Read only' }, { value: 'write', label: 'Read and write' }]} />
      <div className="muted">{choice.on
        ? 'Files in the folder can be added, changed and deleted here, as the account the Studio runs as.'
        : READ_ONLY_FOLDER}</div>
    </div>
  )
}
