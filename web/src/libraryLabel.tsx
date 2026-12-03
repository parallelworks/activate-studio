import { useMemo } from 'react'
import type { PublicLibrary } from './api'
import { useAppConfig } from './config'
import { libraryMachine, MachineLabel } from './components/MachineLabel'
import type { MachineRef } from './machines'

/**
 * What follows a library's name wherever the Studio shows it, so a person
 * can tell who reads it and where it is. A library carries one mark at most:
 *
 * - (shared): the main library of a Studio people sign in to, which
 *   everyone in that Studio reads. In a Studio one person uses, the main
 *   library is theirs and is marked as any other library is.
 * - (bucket): a library of a bucket's objects.
 * - (on <machine>): any other library on a machine, a cluster or a host
 *   over ssh, named as the Studio names machines (MachineLabel).
 *
 * The name itself is unchanged: mentions, links and messages to the server
 * use it as it is (MentionLinks.tsx), so only what is shown carries a mark.
 */
export type Marked = Pick<PublicLibrary, 'label'> & Partial<Pick<PublicLibrary, 'primary' | 'fromBucket' | 'site' | 'host' | 'access'>>

export type LibraryMark = { kind: 'shared' } | { kind: 'bucket' } | { kind: 'on'; machine: MachineRef }

/** The mark a library's name carries, or none. signIn: whether people sign
 *  in to this Studio (AppConfig.signIn). */
export function libraryMark(l: Marked, signIn: boolean | undefined): LibraryMark | null {
  if (l.primary && signIn) return { kind: 'shared' }
  if (l.fromBucket || l.access?.where === 'bucket') return { kind: 'bucket' }
  const machine = libraryMachine(l)
  return machine ? { kind: 'on', machine } : null
}

/** A mark as text: "(shared)", "(bucket)" or "(on <machine>)". */
export function markText(m: LibraryMark): string {
  return m.kind === 'on' ? `(on ${m.machine.name ?? 'another computer'})` : `(${m.kind})`
}

export interface LabelOptions {
  /** False leaves out "(on <machine>)", where the line already says where
   *  the library is (its access, libraryAccess). */
  machine?: boolean
}

/** Whether the mark is shown with these options. */
function shownMark(l: Marked, signIn: boolean | undefined, { machine = true }: LabelOptions): LibraryMark | null {
  const m = libraryMark(l, signIn)
  return m && (machine || m.kind !== 'on') ? m : null
}

/** A library's name as people read it: its label and its mark. */
export function libraryLabel(l: Marked, signIn: boolean | undefined, opts: LabelOptions = {}): string {
  const m = shownMark(l, signIn, opts)
  return m ? `${l.label} ${markText(m)}` : l.label
}

/** libraryLabel with this Studio's sign-in. */
export function useLibraryLabel(): (l: Marked, opts?: LabelOptions) => string {
  const signIn = useAppConfig().signIn
  return (l, opts) => libraryLabel(l, signIn, opts)
}

/** The name of the library with this id among libraries, as people read it;
 *  the id where none has it. */
export function labelOfId(id: string, libraries: readonly Marked[] | undefined, signIn: boolean | undefined, opts: LabelOptions = {}): string {
  const l = libraries?.find(x => (x as Marked & { id?: string }).id === id)
  return l ? libraryLabel(l, signIn, opts) : id
}

/** libraryLabel drawn: the machine of "(on <machine>)" as a label. */
export function LibraryLabel({ library, machine = true }: { library: Marked } & LabelOptions) {
  const signIn = useAppConfig().signIn
  const m = shownMark(library, signIn, { machine })
  if (!m) return <>{library.label}</>
  if (m.kind !== 'on') return <>{library.label} <span className="library-mark">{markText(m)}</span></>
  return <>{library.label} <span className="library-mark">(on <MachineLabel machine={m.machine} />)</span></>
}

/** The mark alone, after a name drawn by something else, such as the
 *  field that renames it, which must hold the name without the mark. */
export function LibraryMark({ library, machine = true }: { library: Marked } & LabelOptions) {
  const signIn = useAppConfig().signIn
  const m = shownMark(library, signIn, { machine })
  if (!m) return null
  return <span className="library-mark"> {m.kind === 'on' ? <>(on <MachineLabel machine={m.machine} />)</> : markText(m)}</span>
}

/** Transfers' locations with each library's name as people read it, from
 *  the library itself, so naming them twice changes nothing. Its line
 *  under the name says where it is, so "(on <machine>)" is left out. */
export function namedLocations<T extends { id: string; kind: string; label: string }>(locations: readonly T[], libraries: readonly (Marked & { id: string })[], signIn: boolean | undefined): T[] {
  return locations.map(loc => {
    if (loc.kind !== 'library') return loc
    const lib = libraries.find(l => `library:${l.id}` === loc.id)
    return lib ? { ...loc, label: libraryLabel(lib, signIn, { machine: false }) } : loc
  })
}

/** namedLocations with this Studio's libraries and sign-in. */
export function useNamedLocations<T extends { id: string; kind: string; label: string }>(locations: readonly T[]): T[] {
  const { libraries, signIn } = useAppConfig()
  return useMemo(() => namedLocations(locations, libraries ?? [], signIn), [locations, libraries, signIn])
}
