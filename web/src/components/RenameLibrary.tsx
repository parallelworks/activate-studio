import { useEffect, useRef, useState } from 'react'
import { Button, Callout, IconButton, Input, Modal, toast } from '@parallelworks/ui'
import { EditIcon } from '@parallelworks/ui/icons'
import { api, type PublicLibrary } from '../api'
import { reloadAppConfig } from '../config'

/**
 * Renaming a library (docs/LIBRARIES.md, Names). A name is a label only:
 * the library's id, its index, and what is kept under them (labels,
 * settings, saved queries, links, chats that name it) stay. The menu in
 * the Library's tree opens the dialog; Settings, Libraries renames in
 * place, with the pencil by the name.
 */

/** The longest name, as the server keeps it (libraries.MaxNameLen). */
export const MAX_LIBRARY_NAME = 60

export type NamedLibrary = Pick<PublicLibrary, 'id' | 'label' | 'defaultLabel' | 'ownerLabel' | 'nameSeenBy' | 'nameBase'>

/** The name a library goes back to when the person's name is cleared: its
 *  own, or, for someone else's, the one everyone else sees. */
export function baseName(l: NamedLibrary): string {
  return l.nameBase || l.defaultLabel || l.label
}

/** Who sees the name, in words, on a Studio where people sign in. */
export function nameSeenNote(l: NamedLibrary, signIn: boolean): string | null {
  if (!signIn) return null
  if (l.nameSeenBy === 'everyone') return 'Everyone who uses this Studio sees this name.'
  if (l.nameSeenBy === 'shared') return 'The people you shared it with see this name too.'
  return l.ownerLabel ? `Only you see this name. Others see it as ${l.ownerLabel}.` : 'Only you see this name.'
}

async function save(l: NamedLibrary, value: string): Promise<PublicLibrary> {
  const name = value.trim()
  const { library } = await api.renameLibrary(l.id, name && name !== baseName(l) ? name : null)
  reloadAppConfig()
  return library
}

/** The rename dialog, opened from a library's menu. */
export function RenameLibraryDialog({ library, signIn, onClose, onRenamed }: {
  library: NamedLibrary
  signIn: boolean
  onClose: () => void
  onRenamed?: (l: PublicLibrary) => void
}) {
  const [value, setValue] = useState(library.label)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const base = baseName(library)
  const note = nameSeenNote(library, signIn)
  const submit = async (to = value) => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const l = await save(library, to)
      toast.success(l.label === library.label ? `${l.label} keeps its name.` : `Renamed ${library.label} to ${l.label}.`)
      onRenamed?.(l)
      onClose()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setBusy(false)
    }
  }
  return (
    <Modal open onClose={onClose} size="sm" title="Rename library"
      description="The library keeps its files, its index, its settings and its links; only the name it is shown by changes."
      footer={
        <>
          {library.label !== base && (
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => void submit('')} className="rename-reset">
              Use {base}
            </Button>
          )}
          <Button variant="ghost" size="sm" onClick={onClose}>Cancel</Button>
          <Button variant="primary" size="sm" loading={busy} disabled={!value.trim()} onClick={() => void submit()}>
            {busy ? 'Renaming…' : 'Rename'}
          </Button>
        </>
      }>
      <Input aria-label="Library name" value={value} maxLength={MAX_LIBRARY_NAME} placeholder={base} autoFocus
        onChange={e => setValue(e.target.value)}
        onFocus={e => e.target.select()}
        onKeyDown={e => { if (e.key === 'Enter' && value.trim()) void submit() }} />
      {note && <p className="rename-note muted">{note}</p>}
      {error && <Callout tone="error" size="sm" className="name-dialog-error">{error}</Callout>}
    </Modal>
  )
}

/** A library's name that renames in place: the name and a pencil, which
 *  turn into a field; Enter or leaving it saves, Escape puts it back. */
export function InlineLibraryName({ library, signIn, disabled, onRenamed }: { library: NamedLibrary; signIn: boolean; disabled?: boolean; onRenamed?: (l: PublicLibrary) => void }) {
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(library.label)
  const [busy, setBusy] = useState(false)
  const field = useRef<HTMLInputElement | null>(null)
  const done = useRef(false)
  useEffect(() => { if (!editing) setValue(library.label) }, [library.label, editing])
  useEffect(() => { if (editing) { done.current = false; field.current?.focus(); field.current?.select() } }, [editing])
  const finish = async (keep: boolean) => {
    if (done.current) return
    done.current = true
    const to = value.trim()
    if (!keep || !to || to === library.label) { setEditing(false); setValue(library.label); return }
    setBusy(true)
    try {
      const l = await save(library, to)
      toast.success(`Renamed ${library.label} to ${l.label}.`)
      onRenamed?.(l)
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false); setEditing(false)
    }
  }
  if (editing) {
    const note = nameSeenNote(library, signIn)
    return (
      <span className="lib-name-edit">
        <Input ref={field} size="sm" aria-label={`New name for ${library.label}`} value={value} maxLength={MAX_LIBRARY_NAME}
          placeholder={baseName(library)} disabled={busy}
          onChange={e => setValue(e.target.value)}
          onBlur={() => void finish(true)}
          onKeyDown={e => {
            if (e.key === 'Enter') { e.preventDefault(); void finish(true) }
            if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); void finish(false) }
          }} />
        {note && <span className="lib-name-note muted">{note}</span>}
      </span>
    )
  }
  // The name stays a text node of the heading it is in, which is how the
  // page and its tests find a library's card.
  return (
    <>
      {library.label}
      {!disabled && (
        <IconButton size="xs" variant="ghost" className="lib-name-pencil" icon={<EditIcon />} label={`Rename ${library.label}`}
          onClick={() => setEditing(true)} />
      )}
    </>
  )
}
