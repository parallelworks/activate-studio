import { useSyncExternalStore } from 'react'
import { useMediaQuery } from './phoneLayout'
import { makeSlot } from './slot'

/**
 * The one-column layout: the menu, the chats and the person's name in one
 * column on every page (components/Column.tsx), in place of the sidebar and
 * the chat page's own list. A feature preview each person switches on for
 * themselves, in this browser. The rest here is kept in the browser too:
 * whether More is open, the pages kept out of it, and the column folded away.
 */

/** Under this width the column opens over the page, and the Library shows
 *  its tree and a file in turn. */
export const NARROW_QUERY = '(max-width: 899px)'

const KEYS = { on: 'ade-one-column', more: 'ade-column-more', kept: 'ade-column-kept', folded: 'ade-column-folded' }

interface State {
  on: boolean
  more: boolean
  kept: readonly string[]
  folded: boolean
  /** Open over the page, on a narrow window. */
  drawer: boolean
  /** The Search box is open. */
  search: boolean
}

const flag = (key: string) => { try { return localStorage.getItem(key) === '1' } catch { return false } }
function readKept(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEYS.kept) ?? '[]') as unknown
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []
  } catch { return [] }
}
const read = (): State => ({ on: flag(KEYS.on), more: flag(KEYS.more), kept: readKept(), folded: flag(KEYS.folded), drawer: false, search: false })

let state = read()
const listeners = new Set<() => void>()
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }
function set(patch: Partial<State>) {
  state = { ...state, ...patch }
  for (const l of [...listeners]) l()
}
const keep = (key: string, value: string) => { try { localStorage.setItem(key, value) } catch { /* for this page only */ } }

export const setOneColumn = (on: boolean) => { keep(KEYS.on, on ? '1' : '0'); set({ on, drawer: false, search: false }) }
export const setMoreOpen = (more: boolean) => { keep(KEYS.more, more ? '1' : '0'); set({ more }) }
export const setFolded = (folded: boolean) => { keep(KEYS.folded, folded ? '1' : '0'); set({ folded }) }
export const setKept = (page: string, kept: boolean) => {
  const next = [...state.kept.filter(p => p !== page), ...(kept ? [page] : [])]
  keep(KEYS.kept, JSON.stringify(next))
  set({ kept: next })
}
export const setDrawer = (drawer: boolean) => { if (state.drawer !== drawer) set({ drawer }) }
export const setSearchOpen = (search: boolean) => set({ search, ...(search ? { drawer: false } : {}) })

/** What storage says now, read again; tests use it after changing storage. */
export const reloadOneColumn = () => set(read())

export function useColumn(): State { return useSyncExternalStore(subscribe, () => state, () => state) }
/** Whether the one-column layout is on in this browser. */
export function useOneColumn(): boolean { return useSyncExternalStore(subscribe, () => state.on, () => false) }
/** On, and too narrow to have the column beside the page. */
export function useNarrowColumn(): boolean {
  const narrow = useMediaQuery(NARROW_QUERY)
  return useOneColumn() && narrow
}

/** Where the column takes the chats, and the sections of Settings or Help. */
export const chatsSlot = makeSlot()
export const sectionsSlot = makeSlot()

/** The chats for the Search box, as the list has them, and how one opens:
 *  the chat page says both, so nothing is read for it. */
export interface ColumnChats { chats: readonly { id: string; title: string }[]; open: (id: string) => void }
let chats: ColumnChats | null = null
export const shareChats = (c: ColumnChats | null) => { chats = c }
export const sharedChats = () => chats

/** Asks the chat page for a new chat from the column. */
export const NEW_CHAT_EVENT = 'ade:column-new-chat'
