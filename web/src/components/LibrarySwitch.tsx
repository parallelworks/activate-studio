import { useEffect, useState } from 'react'
import { Select, cx, fieldBox } from '@parallelworks/ui'
import { ChevronDownIcon } from '@parallelworks/ui/icons'
import { currentLibrary, onLibraryChange, setLibrary, type PublicLibrary } from '../api'
import { heldHint, libraryAccess, LibraryAccessText, readOnlyHint } from './LibraryScope'
import { LibraryGlyph, libraryMachine } from './MachineLabel'
import { leaveUnsaved } from '../unsaved'
import { useLibraryLabel } from '../libraryLabel'

/**
 * The library picker in the Library rail header. Only rendered when more
 * than one library is mounted; a read-only library says so beside its
 * name, since that is the one fact a user needs before trying to drop a
 * file into it.
 */
export function LibrarySwitch({ libraries }: { libraries: PublicLibrary[] }) {
  const named = useLibraryLabel()
  const [id, setId] = useState(currentLibrary())
  useEffect(() => onLibraryChange(setId), [])
  const known = id === ALL_LIBRARIES || libraries.some(l => l.id === id) ? id : (libraries[0]?.id ?? 'kb')
  if (libraries.length < 2) return null
  // The access (Read and write, Read only, Shared, and the system a library is
  // on) is a line of its own under the name, in the list and on the button,
  // so neither is cut off in a narrow tree pane. The list also says who can
  // open each library; on the button that is its hint.
  const marked = libraries.some(l => libraryMachine(l))
  const items = [
    ...libraries.map(l => ({ value: l.id, label: named(l, { machine: false }), description: [libraryAccess(l), readOnlyHint(l).replace(/\.$/, ''), l.access?.who].filter(Boolean).join('. ') as string | undefined, icon: marked ? <LibraryGlyph library={l} /> : undefined })),
    { value: ALL_LIBRARIES, label: 'All libraries', description: undefined, icon: marked ? <LibraryGlyph /> : undefined },
  ]
  const shown = items.find(i => i.value === known)
  const library = libraries.find(l => l.id === known)
  // A trigger of its own, drawn as the default one is, so the picker can
  // carry its hint: the default trigger takes no tooltip.
  return (
    <Select
      items={items}
      value={known}
      onValueChange={v => { if (v != null && v !== known) leaveUnsaved(() => setLibrary(v)) }}
      aria-label="Library"
      size="sm"
      triggerTooltip={library?.access?.who ?? 'Which library to browse and search'}
      trigger={
        <button type="button" className={cx(fieldBox({ size: 'sm' }), 'flex cursor-pointer items-center justify-between gap-2 pr-1.5 text-left', 'library-switch', shown?.description && 'library-switch-two')}
          title={shown?.description ? `${shown.label} · ${shown.description}` : undefined}>
          <span className="library-switch-text">
            <span className="truncate">{shown?.label ?? known}</span>
            {shown?.description && <span className="library-switch-access truncate"><span className="sr-only"> · </span>{library ? <LibraryAccessText library={library} /> : shown.description}</span>}
          </span>
          <ChevronDownIcon aria-hidden="true" className="shrink-0 text-(--theme-muted-text-color)" />
        </button>
      }
    />
  )
}

/** The switcher's entry for every library at once: one tree with a folder
 *  per library, and search, queries, and statistics over all of them. */
export const ALL_LIBRARIES = 'all'

/** Why the viewer may not change library id, labels included, when that is
 *  them and not the library (the main library on a shared Studio). */
export function libraryReadOnlyWhy(libraries: PublicLibrary[] | undefined, id: string): string | null {
  return libraries?.find(l => l.id === id)?.readOnlyWhy || null
}

/** What the Library page says on the actions that would change library id
 *  where it may not be changed: that its folder is held, with the hold's
 *  sentence (heldHint), else why the viewer may not, else that it is read
 *  only. */
export function libraryReadOnlyText(libraries: PublicLibrary[] | undefined, id: string): string {
  const l = libraries?.find(x => x.id === id)
  return heldHint(l) || libraryReadOnlyWhy(libraries, id) || `${l?.label ?? 'This library'} is read only`
}

/** Whether the viewer may only add new files and folders to a library
 *  (the main library on a shared Studio, where everyone may add). */
export function libraryAddOnly(libraries: PublicLibrary[] | undefined, id: string): boolean {
  return !!libraries?.find(l => l.id === id)?.addOnly
}

/** Whether the library currently selected may be written to. */
export function libraryWritable(libraries: PublicLibrary[] | undefined, id: string): boolean {
  if (id === ALL_LIBRARIES) return false
  if (!libraries?.length) return true
  return libraries.find(l => l.id === id)?.writable ?? false
}
