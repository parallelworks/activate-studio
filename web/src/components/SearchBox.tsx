import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactElement, type ReactNode } from 'react'
import { Modal } from '@parallelworks/ui'
import { FileIcon, SearchIcon } from '@parallelworks/ui/icons'
import { useAppConfig } from '../config'
import { tellLastSearch, type LastSearches } from '../lastSearch'
import { setSearchOpen, sharedChats } from '../oneColumn'
import { openLibraryRow, type Omission } from './OmittedLine'
import { AUTO_REQUEST } from '../ownRequest'

interface Hit { path: string; name?: string; library?: { id: string } }
interface Row { key: string; label: string; note?: string; icon?: ReactNode; go: () => void }
interface Group { label: string; rows: Row[]; /** How many there are, where not all are shown. */ of?: number }

const SHOWN = 6
/** Chats a typed name finds: the list has no filter of its own here. */
const CHATS_SHOWN = 30

/** Names that start with what was typed first, then those that have it, each
 *  in the order given. */
export function named<T>(items: readonly T[], name: (t: T) => string, q: string): T[] {
  const want = q.trim().toLowerCase()
  if (!want) return [...items]
  const at = (t: T) => name(t).toLowerCase().indexOf(want)
  return items.filter(t => at(t) >= 0).sort((a, b) => Number(at(a) > 0) - Number(at(b) > 0))
}

/** Files by name, as the index has them, and the libraries left out or
 *  searched in part; nothing while the box is empty. Each pause in typing
 *  looks again: the page's own look (AUTO_REQUEST), which tries no
 *  computer that refused the sign-in. Enter on the last row searches the
 *  contents on the Search page, which is the person's. */
function useFiles(q: string, on: boolean, library: string): { hits: Hit[]; omitted: Omission[] } {
  const [found, setFound] = useState<{ q: string; hits: Hit[]; omitted: Omission[] }>({ q: '', hits: [], omitted: [] })
  useEffect(() => {
    if (!on || !q) return
    const ctl = new AbortController()
    const t = setTimeout(() => {
      fetch(`/api/search?name=${encodeURIComponent(q)}&limit=${SHOWN}&library=${library}`, { signal: ctl.signal, headers: AUTO_REQUEST })
        .then(async r => (r.ok ? (await r.json()) as { hits?: Hit[]; omitted?: Omission[]; lastSearch?: LastSearches } : {}))
        .then(a => { tellLastSearch(a.lastSearch); if (!ctl.signal.aborted) setFound({ q, hits: (a.hits ?? []).slice(0, SHOWN), omitted: a.omitted ?? [] }) }, () => {})
    }, 150)
    return () => { clearTimeout(t); ctl.abort() }
  }, [q, on, library])
  // The last answer stays while the next is on its way, as far as it fits.
  if (!q || !on) return NOTHING
  return found.q === q ? found : { ...found, hits: found.hits.filter(h => (h.name ?? h.path).toLowerCase().includes(q.toLowerCase())) }
}
const NOTHING: { hits: Hit[]; omitted: Omission[] } = { hits: [], omitted: [] }

/** "Left out: Lab index (why). Searched in part: Archive (why)." */
function omittedText(omitted: Omission[]): string {
  const said = (head: string, os: Omission[]) => (os.length ? [`${head}: ${os.map(o => `${o.label} (${o.reason})`).join('; ')}.`] : [])
  return [...said('Left out', omitted.filter(o => !o.partial)), ...said('Searched in part', omitted.filter(o => o.partial))].join(' ')
}

/**
 * Search over the page (Ctrl+K): chats by title, pages and files by name,
 * and last the way on to the Search page with the same words, for what is
 * inside the files. Up and Down choose, Enter opens, Escape closes.
 */
export function SearchBox({ pages, files, contents, onPage, onFile, onContents }: {
  pages: { id: string; label: string; icon: ReactElement }[]
  /** Files can be looked up here: the Library is one of its pages. */
  files: boolean
  /** The Search page is one of its pages. */
  contents: boolean
  onPage: (id: string) => void
  onFile: (path: string, library?: string) => void
  onContents: (q: string) => void
}) {
  const id = useId()
  // Closed with nothing picked, the focus goes back where it was. The dialog
  // does that but for the terminal, whose input it takes for one out of sight.
  const [from] = useState(() => document.activeElement as HTMLElement | null)
  const dismissed = useRef(false)
  useEffect(() => () => {
    if (dismissed.current) setTimeout(() => { if (from?.isConnected && (!document.activeElement || document.activeElement === document.body)) from.focus({ preventScroll: true }) }, 0)
  }, [from])
  const [text, setText] = useState('')
  const q = text.trim()
  const libs = useAppConfig().libraries ?? []
  const [chats] = useState(sharedChats)
  const { hits, omitted } = useFiles(q, files, libs.length > 1 ? 'all' : 'kb')
  const list = useRef<HTMLDivElement>(null)
  const groups = useMemo((): Group[] => {
    // The chats come newest first, and stay so within the two ranks.
    const found = named(chats?.chats ?? [], c => c.title, q)
    const chatRows = found.slice(0, q ? CHATS_SHOWN : SHOWN).map(c => ({ key: `chat-${c.id}`, label: c.title, go: () => chats?.open(c.id) }))
    const pageRows = q ? named(pages, p => p.label, q).slice(0, SHOWN).map(p => ({ key: `page-${p.id}`, label: p.label, icon: p.icon, go: () => onPage(p.id) })) : []
    const fileRows = hits.map(h => {
      const lib = h.library?.id
      return {
        key: `file-${lib ?? ''}-${h.path}`, label: h.name ?? h.path.split('/').pop() ?? h.path, icon: <FileIcon />,
        note: [libs.length > 1 && libs.find(l => l.id === lib)?.label, h.path.split('/').slice(0, -1).join('/')].filter(Boolean).join(': '),
        go: () => onFile(h.path, lib),
      }
    })
    return [
      { label: q ? 'Chats' : 'Latest chats', rows: chatRows, ...(q && found.length > chatRows.length ? { of: found.length } : {}) },
      { label: 'Pages', rows: pageRows },
      { label: 'Files', rows: fileRows },
      { label: 'In your files', rows: q && contents ? [{ key: 'contents', label: `Search the contents of your files for “${q}”`, icon: <SearchIcon />, go: () => onContents(q) }] : [] },
    ].filter(g => g.rows.length)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q, hits, chats, contents])
  const rows = groups.flatMap(g => g.rows)
  // The row chosen, by what it is: the list changes under it as files come.
  const [chosen, setChosen] = useState<string | null>(null)
  const at = Math.max(0, rows.findIndex(r => r.key === chosen))
  useEffect(() => setChosen(null), [q])
  useEffect(() => { list.current?.querySelector('[aria-selected=true]')?.scrollIntoView?.({ block: 'nearest' }) }, [at])
  const go = (r: Row | undefined) => { if (!r) return; setSearchOpen(false); r.go() }
  const onKey = (e: KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0
    if (step && rows.length) { e.preventDefault(); setChosen(rows[(at + step + rows.length) % rows.length].key) }
    else if (e.key === 'Enter') { e.preventDefault(); go(rows[at]) }
  }
  return (
    <Modal open onClose={() => { dismissed.current = true; setSearchOpen(false) }} size="lg" align="top" className="find-box" aria-label="Search">
      <div className="find-box-field">
        <SearchIcon />
        <input autoFocus value={text} onChange={e => setText(e.target.value)} onKeyDown={onKey} type="text" enterKeyHint="go"
          role="combobox" aria-expanded={rows.length > 0} aria-controls={`${id}-list`} aria-autocomplete="list" aria-label="Search chats, files and pages"
          aria-activedescendant={rows.length ? `${id}-${at}` : undefined}
          placeholder={files ? 'Search chats, files and pages' : 'Search chats and pages'} autoComplete="off" spellCheck={false} />
      </div>
      <div className="find-box-list" id={`${id}-list`} role="listbox" aria-label="Results" ref={list}>
        {groups.map(g => {
          const head = g.of ? `${g.label}, ${g.rows.length} of ${g.of}` : g.label
          return <div key={g.label} role="group" aria-label={head}>
            <div className="find-box-head" aria-hidden="true">{head}</div>
            {g.rows.map(r => {
              const n = rows.indexOf(r)
              return (
                <div key={r.key} id={`${id}-${n}`} role="option" aria-selected={n === at} className="find-box-row"
                  onPointerMove={() => { if (n !== at) setChosen(r.key) }} onClick={() => go(r)}>
                  {r.icon}<span className="find-box-label">{r.label}</span>{r.note && <span className="find-box-note" title={r.note}>{r.note}</span>}
                </div>
              )
            })}
          </div>
        })}
        {!rows.length && <p className="muted find-box-none">{q ? 'Nothing by that name' : 'Type a name'}</p>}
      </div>
      {/* One line, cut where it is long: the Search page says the whole for
          the same words, or, without that page, the library's card. */}
      <div role="status">
        {omitted.length > 0 && (
          <button type="button" className="find-box-omitted" title={omittedText(omitted)}
            onClick={() => { setSearchOpen(false); if (contents) onContents(q); else openLibraryRow(omitted[0].id) }}>{omittedText(omitted)}</button>
        )}
      </div>
    </Modal>
  )
}
