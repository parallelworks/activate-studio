import { useEffect, useMemo, useState } from 'react'
import { Autocomplete, Field, type ComboboxItems } from '@parallelworks/ui'
import { api, type ShareNames } from '../api'

/** Each cluster's names as the page last had them, by how they were asked
 *  for, so reopening the dialog does not ask again; the server keeps them
 *  briefly too. */
const known = new Map<string, Promise<ShareNames>>()

const people = (n: number) => n > 0 ? `${n} ${n === 1 ? 'member' : 'members'}` : ''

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
 * viewer's own groups only, the groups a folder can be shared with), and that
 * takes any typed name too. Groups that are the viewer's ACTIVATE groups say
 * so; their ACTIVATE groups the cluster does not have are listed after them,
 * not to be chosen, each with why. Where the cluster does not list its directory, or could not be asked, the field is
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
    // A folder is shared only with a group its owner is in.
    const mine = names.groups.filter(g => g.mine).map(g => {
      const a = g.activate
      if (!a) return { value: g.name, label: g.name }
      const of = [a.description, people(a.members)].filter(Boolean).join(' · ')
      return { value: g.name, label: g.name, badge: 'ACTIVATE', description: of, accessibleDescription: `ACTIVATE group. ${of}` }
    })
    if (!names.absent?.length) return mine
    // A value no group can have, so a typed name never picks one of these.
    const absent = names.absent.map(g => ({ value: ` ${g.name}`, label: g.name, description: g.why, accessibleDescription: g.why, disabled: true }))
    return [{ label: `On ${names.cluster}`, items: mine }, { label: 'Your ACTIVATE groups not available here', items: absent }]
  }, [names, kind])

  const listed = kind === 'user' ? names?.users.length ?? 0 : names?.groups.filter(g => g.mine).length ?? 0
  const note = why || (names?.partial ? names.why : '') || (names && !listed ? (kind === 'user' ? `${names.cluster} listed no accounts to choose from, so type a name.` : `${names.cluster} listed no groups of yours to choose from, so type a name.`) : '')
  const placeholder = !by ? (kind === 'user' ? 'their account' : 'a group') : !names && !why ? 'Loading names…' : listed ? (kind === 'user' ? 'Search or type an account' : 'Search or type a group of yours') : (kind === 'user' ? 'their account on the cluster' : 'a group on the cluster')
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
