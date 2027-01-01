import { useEffect, useRef, useState } from 'react'
import { Button, CopyButton, EmptyState, Field, Input, SearchInput, StatusBadge, Switch, ToggleGroup, type BadgeVariant } from '@parallelworks/ui'
import { api, type PublicLibrary, SearchHit } from '../api'
import { TagMenu } from '../components/TagMenu'
import { useLabelVocabulary } from '../labelVocabulary'
import { RowCheck } from '../components/Explorer'
import { LibraryScope } from '../components/LibraryScope'
import { warmRemoteHosts } from '../api'
import { useAppConfig } from '../config'
import { libraryLabel, labelOfId } from '../libraryLabel'
import { SEARCH_PLACEHOLDER, librariesInScope, meaningOn, searchReach, useSearchScope } from '../searchReach'
import { openInLibrary, readScope, saveScope, scopeIsSeveral, scopeParam, useScope, type Scope } from '../scope'
import { GufiCommands, type GufiCommand } from '../components/GufiCommands'
import { MODE_LABEL, findFor, foundBy } from '../foundBy'
import { OmittedLine, type Omission } from '../components/OmittedLine'
import { exportName, saveText, toCsv, toTsv } from '../tableExport'
import { ResultsTransferDialog, itemKey, keyItem, useTransfersShown } from '../components/ResultsTransfer'
import { PathText } from '../components/breakable'
import { libraryRelative } from '../transferApi'

/** A search as the address carries it, after #view=search?: the single
 *  box's q, or a refined search's name, text and match, and the libraries
 *  when not all of them (in=). */
export interface SearchState { q: string; name: string; text: string; match: 'any' | 'all'; scope: Scope | null }

export function searchFromHash(hash: string): SearchState | null {
  const at = hash.indexOf('?')
  if (!hash.startsWith('#view=search') || at < 0) return null
  const p = new URLSearchParams(hash.slice(at + 1))
  const ids = (p.get('in') ?? '').split(',').map(s => s.trim()).filter(Boolean)
  const st: SearchState = {
    q: p.get('q') ?? '', name: p.get('name') ?? '', text: p.get('text') ?? '',
    match: p.get('match') === 'all' ? 'all' : 'any',
    scope: ids.length ? ids : null,
  }
  return st.q || st.name || st.text ? st : null
}

export function searchHash(st: SearchState): string {
  const p = new URLSearchParams()
  if (st.name || st.text) {
    if (st.name) p.set('name', st.name)
    if (st.text) p.set('text', st.text)
    if (st.match === 'all') p.set('match', 'all')
  } else if (st.q) p.set('q', st.q)
  if (st.scope && st.scope !== 'all') p.set('in', st.scope.join(','))
  return `#view=search?${p}`
}

// The badge tones have no purple; matches by meaning keep theirs from .pill-vector.
const MODE_TONE: Record<SearchHit['mode'], BadgeVariant> = {
  fts: 'info',
  vector: 'default',
  name: 'muted',
  path: 'muted',
}


/** Search results as a table for export: one row per result, in the order
 *  shown, with how it was found, its size in bytes and its modified time in
 *  UTC. The library comes first when several were searched. */
export function hitTable(hits: SearchHit[], several: boolean): { columns: string[]; rows: string[][] } {
  const columns = [...(several ? ['library'] : []), 'path', 'name', 'found by', 'size', 'modified', 'labels', 'snippet']
  const rows = hits.map(h => [
    ...(several ? [h.library?.label ?? ''] : []),
    h.path, h.name,
    (h.kinds?.length ? h.kinds : [h.mode]).map(k => MODE_LABEL[k]).join(' '),
    String(h.size ?? ''),
    h.mtime ? new Date(h.mtime * 1000).toISOString().replace('.000Z', 'Z') : '',
    (h.tags ?? []).join(' '),
    h.snippet ?? '',
  ])
  return { columns, rows }
}

export function SearchView({ active = true, onOpen }: { active?: boolean; onOpen: (path: string, q?: string) => void }) {
  // Libraries on other hosts: their ssh login happens now, not on the first search.
  useEffect(() => { warmRemoteHosts() }, [])
  const cfg = useAppConfig()
  const libraries = cfg.libraries ?? []
  const [scope, setScope] = useScope('search', libraries)
  const initial = useRef(searchFromHash(location.hash))
  const [q, setQ] = useState(initial.current?.q ?? '')
  // The refined form: names and paths in one field, text and meaning in the other.
  const [refineOpen, setRefineOpen] = useState(!!(initial.current?.name || initial.current?.text))
  const [name, setName] = useState(initial.current?.name ?? '')
  const [text, setText] = useState(initial.current?.text ?? '')
  const [match, setMatch] = useState<'any' | 'all'>(initial.current?.match ?? 'any')
  const [hits, setHits] = useState<SearchHit[] | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [omitted, setOmitted] = useState<Omission[] | null>(null)
  // What the search says besides its hits, in search_kb's words: files
  // listed by meaning where none holds the words, an excluded number.
  const [notes, setNotes] = useState<string[]>([])
  // When the search answered, and whether the page was left since: it keeps
  // its results, and what they left out then need not be so now.
  const [answered, setAnswered] = useState<Date | null>(null)
  const [left, setLeft] = useState(false)
  const here = useRef(active)
  useEffect(() => { here.current = active; if (!active) setLeft(true) }, [active])
  const [busy, setBusy] = useState(false)
  // The search running, so Stop, a new search or leaving the page stops it:
  // the server then stops every library's query, here or on its host.
  const running = useRef<AbortController | null>(null)
  useEffect(() => () => running.current?.abort(), [])
  const stop = () => running.current?.abort()
  const vocab = useLabelVocabulary()
  const [activeTags, setActiveTags] = useState<Set<string>>(new Set())
  const [hitsScope, setHitsScope] = useState<Scope | null>(null)
  const [sel, setSel] = useState<Set<string>>(new Set())
  const [tagMenuOpen, setTagMenuOpen] = useState(false)
  const [transferOpen, setTransferOpen] = useState(false)
  const transfersShown = useTransfersShown()
  const [lastLimit, setLastLimit] = useState(50)
  const [gufi, setGufi] = useState<GufiCommand[] | undefined>(undefined)

  const refined = refineOpen && !!(name.trim() || text.trim())
  const run = async (limit = 50, query = q, over: Scope = scope) => {
    if (refineOpen ? !(name.trim() || text.trim()) : !query.trim()) return
    // The address carries the search, so it can be shared or kept.
    history.replaceState(null, '', location.pathname + location.search + searchHash({ q: refineOpen ? '' : query, name: refineOpen ? name : '', text: refineOpen ? text : '', match, scope: over }))
    running.current?.abort()
    const ctl = new AbortController()
    running.current = ctl
    setBusy(true)
    setNote(null)
    setOmitted(null)
    setNotes([])
    setSel(new Set())
    setTagMenuOpen(false)
    setTransferOpen(false)
    try {
      const r = refineOpen
        ? await api.search('', [...activeTags], limit, { library: scopeParam(over), name: name.trim(), text: text.trim(), match, signal: ctl.signal })
        : await api.search(query, [...activeTags], limit, { library: scopeParam(over), signal: ctl.signal })
      setHits(r.hits)
      setHitsScope(over)
      setGufi(r.gufi)
      setLastLimit(limit)
      // Every library left out, or searched in part, with the reason; one
      // stopped at the search time limit is among them, with a way to the
      // setting.
      setOmitted(r.omitted ?? null)
      setNotes(r.notes ?? [])
      setAnswered(new Date())
      setLeft(!here.current)
      if (r.error) setNote(r.error)
    } catch (e) {
      // A newer search took its place: that one shows its own answer.
      if (running.current !== ctl) return
      setHits(null)
      setNote(ctl.signal.aborted ? 'Search stopped.' : String((e as Error).message ?? e))
    } finally {
      if (running.current === ctl) {
        running.current = null
        setBusy(false)
      }
    }
  }

  // The sidebar's search box hands its query here and opens this view.
  useEffect(() => {
    const on = (e: Event) => {
      const query = String((e as CustomEvent).detail?.q ?? '').trim()
      if (!query) return
      setRefineOpen(false)
      setQ(query)
      void run(50, query)
    }
    window.addEventListener('ade:search', on)
    return () => window.removeEventListener('ade:search', on)
  })

  // A search in the address runs on arrival, in the libraries it names.
  useEffect(() => {
    const st = initial.current
    if (!st) return
    if (st.scope) saveScope('search', st.scope)
    // The libraries the address names, else this page's own choice: the
    // configuration may not have arrived to settle it yet.
    void run(50, st.q, st.scope ?? readScope('search'))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // The selection is keyed by library and path: the same path in two
  // libraries is two results. A hit names its library in a search over
  // several; in one library's search it is that library.
  // The libraries the results are of, which another pick may have left.
  const of = hitsScope ?? scope
  const oneLibrary = of !== 'all' && of.length === 1 ? of[0] : libraries[0]?.id ?? 'kb'
  const keyOf = (h: SearchHit) => itemKey(h.library?.id ?? oneLibrary, h.path)
  const toggleSel = (key: string) => {
    setSel(s => {
      const next = new Set(s)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }
  const selItems = [...sel].map(keyItem)
  // Each with its library, for its labels as for a transfer.
  const items = selItems.flatMap(it => { const p = libraryRelative(it.path); return p ? [{ library: it.library, path: p }] : [] })

  const allSelected = hits !== null && hits.length > 0 && sel.size === hits.length

  // Other libraries chosen mean other results: run the search again there.
  const pick = (next: Scope) => {
    setScope(next)
    if (refined || (!refineOpen && q.trim())) void run(lastLimit, q, next)
  }
  const several = scopeIsSeveral(scope, libraries)
  const enter = (e: { key: string }) => { if (e.key === 'Enter') void run() }
  return (
    <div className="search-view">
      <div className="search-hero card">
        {libraries.length > 1 && <div className="scope-bar"><span className="muted">Searching</span><LibraryScope libraries={libraries} value={scope} onChange={pick} hint="Which libraries to search" /></div>}
        <div className="search-bar">
          {!refineOpen && (
            <SearchInput
              className="search-box"
              value={q}
              onValueChange={setQ}
              onKeyDown={enter}
              placeholder={SEARCH_PLACEHOLDER[searchReach(libraries, scope)]}
              autoFocus
            />
          )}
          {refineOpen && <span className="search-refine-title">Refined search</span>}
          <Button variant="primary" loading={busy} onClick={() => run()}>{busy ? 'Searching…' : 'Search'}</Button>
          {busy && <Button variant="secondary" onClick={stop} title="Stop this search and every library's query">Stop</Button>}
          <Button variant="ghost" size="sm" aria-expanded={refineOpen} onClick={() => setRefineOpen(o => !o)}
            title={refineOpen ? 'Back to one search box' : 'Search names and paths apart from the text and meaning of files'}>
            {refineOpen ? 'One box' : 'Refine'}
          </Button>
        </div>
        {refineOpen && (
          <div className="search-refine">
            <Input
              label="Name or path"
              size="sm"
              value={name}
              onChange={e => setName(e.target.value)}
              onKeyDown={enter}
              placeholder="Words or patterns, such as budget *.xlsx"
              autoFocus
            />
            <Input
              label="Text or meaning"
              size="sm"
              value={text}
              onChange={e => setText(e.target.value)}
              onKeyDown={enter}
              placeholder={'Words, "exact phrase", AND, OR, NOT, prefix*'}
            />
            <Field label="Search text and meaning only in files whose name or path matches" controlFirst size="sm" className="search-refine-match"
              description={match === 'all' ? 'Lists the files that match both.' : 'Shows matches of either kind, each to its own limit.'}>
              <Switch checked={match === 'all'} onCheckedChange={v => setMatch(v ? 'all' : 'any')} aria-label="Only in files whose name or path matches" />
            </Field>
          </div>
        )}
        {vocab.length > 0 && (
          <div className="search-label-filter">
            <span className="lbl">Labels</span>
            <ToggleGroup
              label="Labels"
              options={vocab.map(v => ({ value: v.tag, label: v.tag, count: v.count }))}
              value={[...activeTags]}
              onValueChange={next => setActiveTags(new Set(next))}
            />
          </div>
        )}
        <SearchHelp libraries={libraries} omitted={omitted} />
        {note && <p className="muted">{note}</p>}
        {hits && <GufiCommands commands={gufi} />}
      </div>
      {hits && (
        <div className={`search-results card ${sel.size ? 'has-sel' : ''}`}>
          <div className="results-head results-toolbar">
            {/* An empty earlier answer is not this search's: it says it is searching. */}
            <span>{busy && hits.length === 0 ? 'Searching…' : `${hits.length} result${hits.length === 1 ? '' : 's'}`}</span>
            {hits.length > 0 && (
              <span className="results-actions">
                <Button size="sm" onClick={() => setSel(allSelected ? new Set() : new Set(hits.map(keyOf)))}>
                  {allSelected ? 'Clear selection' : 'Select all'}
                </Button>
                <Button size="sm" disabled={!items.length} onClick={() => setTagMenuOpen(o => !o)}>
                  Labels…{items.length ? ` (${items.length})` : ''}
                </Button>
                {transfersShown && (
                  <Button size="sm" disabled={!items.length} onClick={() => setTransferOpen(true)}
                    title="Copy or move the selected files to another place">
                    Transfer…{items.length ? ` (${items.length})` : ''}
                  </Button>
                )}
                <CopyButton size="sm" variant="outline" showLabel label="results" text={() => { const t = hitTable(hits, several); return toTsv(t.columns, t.rows) }}
                  title="Copy the results as tab-separated text, which a spreadsheet pastes into columns" />
                <Button size="sm" variant="outline" title="Save the results as a CSV file"
                  onClick={() => { const t = hitTable(hits, several); saveText(exportName('search', refineOpen ? `${name} ${text}` : q), toCsv(t.columns, t.rows)) }}>
                  Export CSV
                </Button>
              </span>
            )}
          </div>
          <OmittedLine omitted={omitted} at={left ? answered : null} />
          {notes.map(n => <p key={n} className="muted search-note" role="status">{n}</p>)}
          {hits.length === 0 && (busy ? <p className="muted pad">Searching…</p> : <EmptyState variant="bare" title="No matches." />)}
          {hits.map(h => (
            <div key={`${h.library?.id ?? ''}/${h.path}`} className={`result-row ${sel.has(keyOf(h)) ? 'multi' : ''}`}
              onClick={() => openInLibrary(p => onOpen(p, findFor(h, refineOpen ? text : q)), h.library?.id, h.path)}>
              <div className="result-top">
                <RowCheck checked={sel.has(keyOf(h))} onToggle={() => toggleSel(keyOf(h))} />
                <div className="result-found">
                  <span className="result-path"><PathText path={h.path} /></span>
                  <span className="result-pills">
                    {several && h.library && (
                      <span title="The library this match is in"><StatusBadge>{labelOfId(h.library.id, libraries, cfg.signIn)}</StatusBadge></span>
                    )}
                    {(h.tags ?? []).map(t => <span key={t} className="tag-pill on small">{t}</span>)}
                    <span title={foundBy(h)}><StatusBadge variant={MODE_TONE[h.mode]} className={h.mode === 'vector' ? 'pill-vector' : undefined}>{MODE_LABEL[h.mode]}</StatusBadge></span>
                  </span>
                </div>
              </div>
              {h.snippet && <div className="result-snippet">{h.snippet}</div>}
            </div>
          ))}
          {hits.length >= lastLimit && lastLimit < 1000 && (
            <div className="results-more">
              <Button loading={busy} onClick={() => run(1000)}>
                {busy ? 'Loading…' : 'Load more matches (up to 1,000)'}
              </Button>
            </div>
          )}
        </div>
      )}
      {tagMenuOpen && items.length > 0 && (
        <TagMenu
          items={items}
          onClose={() => setTagMenuOpen(false)}
          onApplied={updated => {
            setHits(hs => hs?.map(h => {
              const tags = updated[`${h.library?.id ?? oneLibrary}/${h.path}`]
              return tags ? { ...h, tags } : h
            }) ?? hs)
          }}
        />
      )}
      {transferOpen && items.length > 0 && (
        <ResultsTransferDialog items={items}
          labels={Object.fromEntries(libraries.map(l => [l.id, libraryLabel(l, cfg.signIn)]))}
          onClose={() => setTransferOpen(false)}
          onDone={started => { setTransferOpen(false); if (started.length) setSel(new Set()) }} />
      )}
    </div>
  )
}

/**
 * What a search here matches: names and the words in files always, and
 * meaning in the libraries that have it, said in one line under the box,
 * with how each kind works a click away. Search by meaning is a choice per
 * library, so the line names where it is on, less the ones the search shown
 * left out or did not search by meaning.
 */
export function SearchHelp({ libraries, omitted }: { libraries: PublicLibrary[]; omitted?: Omission[] | null }) {
  const [open, setOpen] = useState(false)
  const scope = useSearchScope()
  const inScope = librariesInScope(libraries, scope)
  const missed = new Set((omitted ?? []).filter(o => !o.partial || /not searched by meaning|meaning was left out/i.test(o.reason)).map(o => o.id))
  const has = inScope.filter(meaningOn)
  const on = has.filter(l => !missed.has(l.id))
  const names = (ls: PublicLibrary[]) => ls.map(l => l.label).join(', ')
  const summary = inScope.length && searchReach(libraries, scope) === 'names'
    ? 'Matches file and folder names: nothing inside the files is indexed here.'
    : has.length && !on.length
    ? 'Matches file names and the words inside files. The libraries that have search by meaning were left out of this search.'
    : !has.length
    ? 'Matches file names and the words inside files. Search by meaning is off here, so use words the files contain.'
    : on.length === inScope.length
      ? 'Matches file names, the words inside files, and their meaning: a plain question also finds passages that say it in other words.'
      : `Matches file names and the words inside files, and also meaning in ${names(on)}.`
  return (
    <div className="search-help">
      <p className="muted search-help-line">
        {summary}{' '}
        <Button variant="ghost" size="sm" aria-expanded={open} onClick={() => setOpen(o => !o)}>{open ? 'Hide' : 'How search works'}</Button>
      </p>
      {open && (
        <div className="search-help-detail muted">
          <p><i>By name:</i> any part of a file&apos;s name.</p>
          <p><i>By folder:</i> a folder the file is in has the search in its name.</p>
          <p>
            <i>By words:</i> whole words in the text of documents, notes and code. <code>"exact phrase"</code>, <code>OR</code>,{' '}
            <code>-exclude</code> and <code>prefix*</code> narrow it.
          </p>
          <p>
            <i>By meaning:</i> passages that say the same thing in other words, so a question such as "why did the blades
            crack" finds a report on fatigue failure that never uses those words. It runs for a few plain words; quotes,
            operators, one short word, or a code such as ABC-12 match words only. Each library&apos;s depth sets it, under{' '}
            <a href="#view=settings:libraries">Settings, Indexing, Libraries</a>: Meaning on documents covers documents and images,
            Meaning on all files up to twelve passages of every file with text, Meaning on whole files every passage, and the stops before them leave it off. Here it is {inScope.map((l, i) => (
              <span key={l.id}>{i ? ', ' : ''}{l.label}: {meaningOn(l) ? (l.meaning === 'whole' ? 'whole files' : l.meaning === 'full' ? 'all files' : l.meaning === 'documents' ? 'documents' : 'its own vectors') : 'off'}</span>
            ))}.
          </p>
          <p>
            Each result says how it matched: name, folder, words, or meaning; hover it for every way it did. Files found more than one way
            come first.
          </p>
          <p>
            <i>Refine:</i> searches names and paths apart from the text. Name or path takes words, which match any part of a name or a
            folder, and patterns such as <code>*.docx</code>. Text or meaning takes the words in files, with <code>AND</code>,{' '}
            <code>OR</code>, <code>NOT</code>, <code>"phrases"</code> and <code>prefix*</code>, and is searched by meaning without them.
            With its switch on, words and meaning are looked for only in the files whose name or path matches.
          </p>
        </div>
      )}
    </div>
  )
}

