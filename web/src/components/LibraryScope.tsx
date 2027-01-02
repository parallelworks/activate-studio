import { useState } from 'react'
import { Checkbox, Popover, Radio, RadioGroup, cx, fieldBox } from '@parallelworks/ui'
import { ChevronDownIcon } from '@parallelworks/ui/icons'
import type { PublicLibrary } from '../api'
import type { Scope } from '../scope'
import { libraryMachine, MachineLabel } from './MachineLabel'
import type { MachineRef } from '../machines'
import { libraryLabel, LibraryLabel } from '../libraryLabel'
import { useAppConfig } from '../config'

/** A library's name as the pickers show it, with where it is or that it is
 *  read only. */
/** A library as the switcher names it: where it is, a remote system's or the
 *  cluster the Studio runs beside, else whether it is read only. */
type Named = Pick<PublicLibrary, 'label' | 'site' | 'host' | 'writable'> & Partial<Pick<PublicLibrary, 'access' | 'sharedFrom' | 'primary' | 'fromBucket' | 'missing' | 'heldWhy'>>

/** What the viewer may do in a library and where it is: Read and write,
 *  Read only or Shared, then "(on <system>)" for one on a cluster or host.
 *  One whose folder is held says what it is in place of Read only: Folder
 *  not found, or Folder empty (PublicLibrary.heldWhy). */
export const libraryAccess = (l: Named) => {
  const a = l.access
  const held = l.missing ? 'Folder not found' : l.heldWhy ? 'Folder empty' : ''
  const kind = (a?.sharedFrom ?? l.sharedFrom) ? 'Shared' : (a?.write ?? l.writable) ? 'Read and write' : held || 'Read only'
  const on = a?.where === 'system' ? (a.system || l.site) : a?.where === 'bucket' ? null : (l.site || l.host)
  return `${kind}${on ? ` (on ${on})` : ''}`
}

/** What the card, Details, Status and the switcher say of a library whose
 *  folder on this computer is not there any more (PublicLibrary.missing). */
export const missingFolderText = (folder: string, other = 'remove the library') =>
  `Its folder, ${folder}, is not there now: it was moved, renamed or deleted, or its drive is not connected. Put it back or connect the drive, or ${other}.`

/** missingFolderText's way out for the main library, whose folder is changed, not removed. */
export const MAIN_FOLDER_OTHER = 'choose another with Change folder'


/** What the card and Status say of a library whose folder the last sync
 *  found with nothing at all in it (PublicLibrary.empty); rebuild names the
 *  button that empties the index. */
export const emptyFolderText = (folder: string, rebuild = 'Rebuild', signIn = false) =>
  signIn ? `Its folder, ${folder}, is empty now. If it is on a drive that is not connected, connect it, or ${ASK_ADMIN}. The index is kept as it was.`
    : `Its folder, ${folder}, is empty now. If it is on a drive that is not connected, connect it. The index is kept as it was; ${rebuild} empties it.`

/** The way out where people sign in, and only an administrator rebuilds an
 *  index (libraries.NotTheFolderIndexed says the same). */
export const ASK_ADMIN = 'ask an administrator to rebuild its index to use the folder as it is'

/** What the card says of the folders in a library that the last sync kept
 *  as the last pass indexed them (PublicLibrary.heldFolders): the first by
 *  its path, and how many more. rebuild names the button that builds the
 *  index of the folder as it is. */
export const heldFoldersText = (folders: string[], rebuild = 'Rebuild', signIn = false) => {
  const more = folders.length - 1
  const way = signIn ? ASK_ADMIN : `press ${rebuild} to use the folder as it is`
  return more > 0
    ? `Folders in it, ${folders[0]} and ${more} more, are empty now. If they are on drives that are not connected, connect them, or ${way}. Their part of the index is kept as it was.`
    : `A folder in it, ${folders[0]}, is empty now. If it is on a drive that is not connected, connect it, or ${way}. Its part of the index is kept as it was.`
}

/** Why a library of a folder on this computer is read only, where it could
 *  be written (PublicLibrary.writeChoice): that its folder is not there, the
 *  folder's reason, or where to make it Read and write. '' for any other
 *  library. */
export const readOnlyHint = (l: Pick<PublicLibrary, 'writable' | 'writeChoice' | 'missing'> & Partial<Pick<PublicLibrary, 'primary' | 'heldWhy'>> | undefined): string =>
  heldHint(l) || (l?.writeChoice && !l.writable ? l.writeChoice.why ?? 'Its card in Settings, Libraries can make it Read and write.' : '')

/** Why nothing is written in a library whose folder a sync holds: that its
 *  folder is not there, with what to do, or the hold's sentence
 *  (PublicLibrary.heldWhy). '' for any other library. */
export const heldHint = (l: Partial<Pick<PublicLibrary, 'missing' | 'primary' | 'heldWhy'>> | undefined): string =>
  l?.missing ? missingFolderText(l.missing, l.primary ? MAIN_FOLDER_OTHER : undefined) : l?.heldWhy ?? ''

/** What libraryAccess says of a library, with its machine as a label. */
export function LibraryAccessText({ library }: { library: Named }) {
  return <AccessText text={libraryAccess(library)} machine={libraryMachine(library)} />
}

/** An access with the machine it says it is on, as a label. */
export function AccessText({ text, machine }: { text: string; machine: MachineRef | null }) {
  const at = text.indexOf(' (on ')
  if (!machine || at < 0) return <>{text}</>
  return <>{text.slice(0, at)} (on <MachineLabel machine={machine} />)</>
}

/** A library as pickers name it: its name with its mark, and its access,
 *  which says where it is. */
export const libraryName = (l: Named, signIn?: boolean) => `${libraryLabel(l, signIn, { machine: false })} · ${libraryAccess(l)}`

/** A library's name in a picker's list, pointed at: who can open it too. */
const libraryHint = (l: Named, signIn?: boolean) => [libraryName(l, signIn), l.access?.who].filter(Boolean).join('. ')

/** What the picker's button says: all, the one, or how many. */
export function scopeLabel(libraries: PublicLibrary[], s: Scope, signIn?: boolean): string {
  if (s === 'all') return 'All libraries'
  if (s.length === 1) {
    const l = libraries.find(x => x.id === s[0])
    return l ? libraryLabel(l, signIn) : s[0]
  }
  return `${s.length} libraries`
}

/**
 * Which libraries Search or Query look in: tick any of them, or All
 * libraries for every one. At least one stays ticked. Only rendered when
 * there is more than one library. With `single`, as the Stats page's maps
 * use it, it picks one library: no All, and ticking one leaves the other.
 */
export function LibraryScope({ libraries, value, onChange, hint, single = false }: {
  libraries: PublicLibrary[]
  value: Scope
  onChange: (s: Scope) => void
  /** The button's tooltip: which page it scopes. */
  hint: string
  single?: boolean
}) {
  const signIn = useAppConfig().signIn
  if (libraries.length < 2) return null
  if (single) return <OneLibrary libraries={libraries} value={value === 'all' ? libraries[0].id : value[0]} onChange={id => onChange([id])} hint={hint} />
  const names = value === 'all' ? 'every library' : libraries.filter(l => value.includes(l.id)).map(l => libraryLabel(l, signIn)).join(', ')
  return (
    <Popover
      title="Libraries"
      align="start"
      className="library-scope-panel"
      trigger={
        <button type="button" title={`${hint}: ${names}`} aria-label={`Libraries: ${scopeLabel(libraries, value, signIn)}`}
          className={cx(fieldBox({ size: 'sm' }), 'flex cursor-pointer items-center justify-between gap-2 pr-1.5 text-left', 'library-switch library-scope')}>
          <span className="truncate">{scopeLabel(libraries, value, signIn)}</span>
          <ChevronDownIcon aria-hidden="true" className="shrink-0 text-(--theme-muted-text-color)" />
        </button>
      }
    >
      <LibraryTicks libraries={libraries} value={value} onChange={onChange} />
    </Popover>
  )
}

/**
 * The picker's list: All libraries, then a tick for each library. Ticking
 * every one is All; the last one ticked cannot be unticked. The chat's Scope
 * menu shows the same list.
 */
export function LibraryTicks({ libraries, value, onChange, className, apart = false }: {
  libraries: PublicLibrary[]
  value: Scope
  onChange: (s: Scope) => void
  className?: string
  /** Libraries whose rows would read the same say what tells them apart (apartOf). */
  apart?: boolean
}) {
  const signIn = useAppConfig().signIn
  const where = apart ? apartOf(libraries, signIn) : new Map<string, string>()
  const ticked = (id: string) => value === 'all' || value.includes(id)
  const count = value === 'all' ? libraries.length : value.length
  const toggle = (id: string, on: boolean) => {
    const now = value === 'all' ? libraries.map(l => l.id) : value
    const next = on ? [...now, id] : now.filter(x => x !== id)
    if (!next.length) return
    onChange(next.length === libraries.length ? 'all' : libraries.map(l => l.id).filter(x => next.includes(x)))
  }
  return (
    <div className={cx('library-scope-list', className)} role="group" aria-label="Libraries to include">
      <label className="library-scope-row library-scope-all">
        <Checkbox
          aria-label="All libraries"
          checked={value === 'all'}
          indeterminate={value !== 'all' && count > 0}
          onCheckedChange={on => { if (on) onChange('all') }}
        />
        <span>All libraries</span>
      </label>
      {libraries.map(l => {
        const on = ticked(l.id)
        const last = on && count === 1
        return (
          <label key={l.id} className="library-scope-row" title={last ? 'At least one library stays ticked' : undefined}>
            <Checkbox aria-label={withWhere(libraryName(l, signIn), l, where.get(l.id))} checked={on} disabled={last} onCheckedChange={v => toggle(l.id, !!v)} />
            <span className="truncate" title={[libraryHint(l, signIn), where.has(l.id) ? l.folder || l.id : ''].filter(Boolean).join('. ')}><LibraryLabel library={l} machine={false} />{where.has(l.id) && <> · <span className="library-scope-where">{where.get(l.id)}</span></>} · <LibraryAccessText library={l} /></span>
          </label>
        )
      })}
    </div>
  )
}

/** A library's words with what tells it from another of its name (apartOf)
 *  right after the name, where a narrow row or button still shows it. */
export function withWhere(words: string, l: PublicLibrary, where: string | undefined): string {
  if (!where) return words
  return words.startsWith(l.label) ? `${l.label} · ${where}${words.slice(l.label.length)}` : `${words} · ${where}`
}

/** What tells each library whose row would read as another's (the same
 *  name and access, which says the system it is on) from the other, by id:
 *  the end of its folder's path, as far back as the paths differ, or its id
 *  where a folder is not known or is the same. Others have none. */
export function apartOf(libraries: readonly PublicLibrary[], signIn?: boolean): Map<string, string> {
  const rows = new Map<string, PublicLibrary[]>()
  for (const l of libraries) rows.set(libraryName(l, signIn), [...(rows.get(libraryName(l, signIn)) ?? []), l])
  const out = new Map<string, string>()
  for (const alike of rows.values()) {
    if (alike.length < 2) continue
    const ends = folderEnds(alike.map(l => l.folder ?? ''))
    alike.forEach((l, i) => out.set(l.id, ends?.[i] ?? l.id))
  }
  return out
}

/** The last parts of each path, as many as tell them all apart, with "…"
 *  for what is left out; undefined where one is missing or two are the same. */
function folderEnds(folders: readonly string[]): string[] | undefined {
  const parts = folders.map(f => f.split(/[\\/]/).filter(Boolean))
  if (parts.some(p => !p.length) || new Set(folders).size < folders.length) return undefined
  const most = Math.max(...parts.map(p => p.length))
  for (let n = 1; n <= most; n++) {
    const ends = folders.map((f, i) => (parts[i].length > n ? `…/${parts[i].slice(-n).join('/')}` : f))
    if (new Set(ends).size === ends.length) return ends
  }
  return undefined
}

/** The picker's one-library form: the same button and list, one choice
 *  of them, which closes it. */
function OneLibrary({ libraries, value, onChange, hint }: {
  libraries: PublicLibrary[]
  value: string
  onChange: (id: string) => void
  hint: string
}) {
  const signIn = useAppConfig().signIn
  const current = libraries.find(l => l.id === value) ?? libraries[0]
  const named = libraryLabel(current, signIn)
  // One pick is the whole choice, so it closes the list.
  const [open, setOpen] = useState(false)
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      title="Library"
      align="start"
      className="library-scope-panel"
      trigger={
        <button type="button" title={`${hint}: ${named}`} aria-label={`Library: ${named}`}
          className={cx(fieldBox({ size: 'sm' }), 'flex cursor-pointer items-center justify-between gap-2 pr-1.5 text-left', 'library-switch library-scope')}>
          <span className="truncate">{named}</span>
          <ChevronDownIcon aria-hidden="true" className="shrink-0 text-(--theme-muted-text-color)" />
        </button>
      }
    >
      <RadioGroup className="library-scope-list" aria-label="Library to show" value={current.id} onValueChange={v => { setOpen(false); onChange(String(v)) }}>
        {libraries.map(l => (
          <label key={l.id} className="library-scope-row">
            <Radio value={l.id} aria-label={libraryName(l, signIn)} />
            <span className="truncate" title={libraryHint(l, signIn)}><LibraryLabel library={l} machine={false} /> · <LibraryAccessText library={l} /></span>
          </label>
        ))}
      </RadioGroup>
    </Popover>
  )
}
