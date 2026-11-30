import { useEffect, useMemo, useState } from 'react'
import { Autocomplete, Field, type ComboboxItems } from '@parallelworks/ui'
import { api, type ShareNames } from '../api'

/** Each cluster's names as the page last had them, by how they were asked
 *  for, so reopening the dialog does not ask again; the server keeps them
 *  briefly too. */
const known = new Map<string, Promise<ShareNames>>()

/** Forgets the names the page has, for a test. */
export function forgetShareNames(): void { known.clear() }

function namesFor(by: { library: string } | { cluster: string }): Promise<ShareNames> {
  const key = 'library' in by ? `library:${by.library}` : `cluster:${by.cluster}`
  let p = known.get(key)
  if (!p) {
    p = api.shareNames(by).then(n => ({ ...n, users: n.users ?? [], groups: n.groups ?? [] }))
    known.set(key, p)
    p.catch(() => known.delete(key))
  }
  return p
}

/**
 * The account or group a share names: a field that suggests the people and
 * groups of the cluster the share is on, listed there as the viewer (the
 * viewer's own groups first), and that takes any typed name too. Where the
 * cluster does not list its directory, or could not be asked, the field is
 * for typing, and says so.
 */
export function ShareNameField({ by, kind, value, onChange, label, size, description, bare }: {
  /** The space being shared, or the cluster a new one is on. */
  by: { library: string } | { cluster: string } | null
  kind: 'user' | 'group'
  value: string
  onChange: (name: string) => void
  label: string
  size?: 'sm'
  description?: string
  /** Without the field's own label, in a row that has one; label then
   *  names the control, and a note goes under it. */
  bare?: boolean
}) {
  const [names, setNames] = useState<ShareNames | null>(null)
  const [why, setWhy] = useState('')
  const key = by ? ('library' in by ? `library:${by.library}` : `cluster:${by.cluster}`) : ''
  useEffect(() => {
    // A name from one cluster is never offered for another.
    setNames(null); setWhy('')
    if (!by) return
    let live = true
    namesFor(by).then(n => { if (live) setNames(n) }, e => { if (live) setWhy(`The names on this cluster could not be listed (${String((e as Error).message ?? e)}), so type a name.`) })
    return () => { live = false }
  }, [key])

  const items: ComboboxItems<string> = useMemo(() => {
    if (!names) return []
    if (kind === 'user') return names.users.map(u => ({ value: u.name, label: u.name, ...(u.full && u.full !== u.name ? { description: u.full } : {}) }))
    const mine = names.groups.filter(g => g.mine).map(g => g.name)
    const rest = names.groups.filter(g => !g.mine).map(g => g.name)
    return [
      ...(mine.length ? [{ label: 'Your groups', items: mine }] : []),
      ...(rest.length ? [{ label: mine.length ? 'Other groups' : 'Groups', items: rest }] : []),
    ]
  }, [names, kind])

  const listed = kind === 'user' ? names?.users.length ?? 0 : names?.groups.length ?? 0
  const note = why || (names?.partial ? names.why : '') || (names && !listed ? `${names.cluster} listed no ${kind === 'user' ? 'accounts' : 'groups'} to choose from, so type a name.` : '')
  const placeholder = !by ? (kind === 'user' ? 'their account' : 'a group') : !names && !why ? 'Loading names…' : listed ? (kind === 'user' ? 'Search or type an account' : 'Search or type a group') : (kind === 'user' ? 'their account on the cluster' : 'a group on the cluster')
  const control = (
    <Autocomplete items={items} value={value} size={size} placeholder={placeholder} aria-label={label}
      onValueChange={v => onChange(v)} />
  )
  if (bare) {
    return (
      <span className="share-name-field">
        {control}
        {note && <span className="muted share-name-note" role="note">{note}</span>}
      </span>
    )
  }
  return (
    <Field label={label} size={size} description={[description, note].filter(Boolean).join(' ') || undefined}>
      {control}
    </Field>
  )
}
