// Shortcuts in a new pw code chat's folder picker: the folders of the
// person's libraries on the machine chosen (server-go chat,
// pwcodeshortcuts.go), named as the Library names them. They are asked for
// beside the folder listing and never hold it up.
import { useEffect, useMemo, useState } from 'react'
import type { FolderShortcut, FolderShortcuts } from '../code/DirectoryPicker'
import { useAppConfig } from '../config'
import { libraryLabel, type Marked } from '../libraryLabel'
import { VIEWER_CACHES_CLEARED } from '../viewerCache'
import { AUTO_REQUEST } from '../ownRequest'

/** One shortcut as the Studio answers it. */
export interface ShortcutAnswer { library: string; label: string; path: string }

export const shortcutsUrl = (machine: string) => `/api/chat/pwcode/start/machines/${encodeURIComponent(machine)}/shortcuts`

/** Each shortcut by its library's name as the person reads it, with its
 *  mark ("(shared)" on the main library of a Studio people sign in to),
 *  from the library the Studio lists, else the name the answer gives. Where
 *  the library is needs no "(on <machine>)": the machine is the one chosen. */
export function namedShortcuts(answer: readonly ShortcutAnswer[], libraries: readonly (Marked & { id: string })[] | undefined, signIn: boolean | undefined): FolderShortcut[] {
  return answer.map(s => {
    const lib = libraries?.find(l => l.id === s.library)
    return { library: s.library, path: s.path, name: lib ? libraryLabel(lib, signIn, { machine: false }) : s.label }
  })
}

/** What the picker says where the Studio left out the folders over ssh, as
 *  piko on this computer is not answering. */
export const SHORTCUTS_QUIET = 'Your libraries reached over ssh show once piko on this computer answers.'

/** The shortcuts on machine, '' for none chosen: loading until the Studio
 *  answers, and none where it cannot say. */
export function useLibraryShortcuts(machine: string): FolderShortcuts {
  const { libraries, signIn } = useAppConfig()
  const [read, setRead] = useState<{ machine: string; answer: ShortcutAnswer[]; quiet?: boolean } | null>(null)
  const [tries, setTries] = useState(0)
  useEffect(() => {
    if (!machine) return
    let gone = false
    // The page's own read (AUTO_REQUEST), as the picker opens and as the
    // first message goes: it tries no library computer that refused the
    // sign-in, which only a Check or a search may try again.
    fetch(shortcutsUrl(machine), { cache: 'no-store', credentials: 'same-origin', headers: AUTO_REQUEST })
      .then(r => (r.ok ? r.json() as Promise<{ shortcuts?: ShortcutAnswer[]; notAnswering?: boolean }> : null))
      .then(d => { if (!gone) setRead({ machine, answer: Array.isArray(d?.shortcuts) ? d.shortcuts : [], quiet: d?.notAnswering === true }) })
      .catch(() => { if (!gone) setRead({ machine, answer: [] }) })
    const changed = () => { setRead(null); setTries(n => n + 1) }
    window.addEventListener(VIEWER_CACHES_CLEARED, changed)
    return () => { gone = true; window.removeEventListener(VIEWER_CACHES_CLEARED, changed) }
  }, [machine, tries])
  const answer = read?.machine === machine ? read.answer : null
  const quiet = read?.machine === machine && !!read.quiet
  return useMemo(() => ({ loading: !!machine && answer === null, items: answer ? namedShortcuts(answer, libraries, signIn) : [], ...(quiet ? { note: SHORTCUTS_QUIET } : {}) }),
    [machine, answer, quiet, libraries, signIn])
}
