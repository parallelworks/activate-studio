import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from 'react'
import {
  Breadcrumbs, Button, Callout, Checkbox, Combobox, EmptyState, IconButton, Input, Loader, RefreshButton,
  SearchInput, StatusBadge, type ComboboxGroup,
} from '@parallelworks/ui'
import {
  KIND_ORDER, NOT_ASKED, TransferError, bytesText, heardOf, isRemoteLocation, joinPath, rangeSelect, sortEntries, transferApi,
  type BrowseEntry, type BrowseResult, type Heard, type TransferLocation,
} from '../transferApi'
import type { PublicLibrary } from '../api'
import { useNamedLocations } from '../libraryLabel'
import { useAppConfig } from '../config'
import { locationMachine, MachineGlyph, TransferEnd } from './MachineLabel'
import { nameTip } from './NameTip'

/** One side of the transfer page: where it is, and what in it is selected. */
export interface PaneState {
  locationId: string | null
  path: string
  selected: string[]
  /** The page picked this location by itself (a new transfer's first and
   *  second location, a dialog's destination), until the person does
   *  something in the pane: its listing there is the page's own read. */
  picked?: boolean
}

export interface PaneHandle {
  location: TransferLocation | null
  entries: BrowseEntry[]
}

const FolderGlyph = () => (
  <svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.3" aria-hidden="true"><path d="M1.5 3.5A1 1 0 0 1 2.5 2.5h3l1.5 2h6a1 1 0 0 1 1 1v7a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1v-9z"/></svg>
)
const FileGlyph = () => (
  <svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.3" aria-hidden="true"><path d="M4 1.5h5.5L13 5v9.5H4z"/><path d="M9.5 1.5V5H13"/></svg>
)
const LinkGlyph = () => (
  <svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.3" aria-hidden="true"><path d="M6.5 9.5 9.5 6.5"/><path d="M7 4.5 8.5 3a2.5 2.5 0 0 1 3.5 3.5L10.5 8"/><path d="M9 11.5 7.5 13A2.5 2.5 0 0 1 4 9.5L5.5 8"/></svg>
)
/** rclone remotes: a cloud, since most are cloud storage. */
const CloudGlyph = () => (
  <svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.3" aria-hidden="true"><path d="M4.5 12.5h7.25a2.75 2.75 0 0 0 .4-5.47A4 4 0 0 0 4.4 6.6 3 3 0 0 0 4.5 12.5z"/></svg>
)
const UpGlyph = () => (
  <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true"><path d="M8 13V3.5M4 7l4-4 4 4"/></svg>
)

function modifiedText(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  // The year only when it is not this one, so the column stays narrow.
  const year = d.getFullYear() === new Date().getFullYear() ? undefined : 'numeric'
  return d.toLocaleString(undefined, { year, month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
}

/** The chooser's value for "Save a location…", which opens the dialog
 *  and picks nothing itself. No location id has a NUL in it. */
export const SAVE_LOCATION = '\u0000save-location'

/** Whether l may be written is not known: a library host's home folder,
 *  writable once found, whose computer has not answered. (A saved
 *  location's is its own setting.) */
function unknownWrite(l: TransferLocation): boolean {
  return l.kind === 'host' && !l.available
}

/** What a location or a listing was told, and what to do about it where
 *  the server says (a saved location's computer refused or did not answer). */
function Said({ text, todo }: { text: string; todo?: string }) {
  if (!todo) return <>{text}</>
  return <><p className="xfer-said">{text}</p><p className="xfer-said">{todo}</p></>
}

/** A location's lines in the chooser: where it is, and beside it whether it
 *  is indexed and read only. Where it says why it is read only or cannot be
 *  used, that takes the whole width, with those before it. */
export function locationLines(l: TransferLocation): { description: string; hint?: string } {
  const is = [l.indexed ? 'Indexed' : '', l.writable || unknownWrite(l) ? '' : l.indexed ? 'read only' : 'Read only'].filter(Boolean).join(', ')
  const description = l.available ? l.detail
    : l.unasked ? `${l.detail ? `${l.detail}. ` : ''}${NOT_ASKED}`
    : `${l.detail ? `${l.detail}. ` : ''}Unavailable: ${l.why ?? 'not reachable now'}`
  if (!is) return { description }
  return l.available && !l.readOnly ? { description, hint: is } : { description: `${is}. ${description}` }
}

/** The location chooser's groups, in the page's order, each location with
 *  its detail line, and unavailable ones disabled with their reason. With
 *  `canSave`, a last group offers to save a new location. */
function locationItems(locations: TransferLocation[], canSave: boolean, libraries: readonly PublicLibrary[]): ComboboxGroup<string>[] {
  const icon = (id: string) => {
    const machine = locationMachine(id, libraries)
    return machine ? <MachineGlyph machine={machine} /> : undefined
  }
  const groups: ComboboxGroup<string>[] = KIND_ORDER.map(({ kind, label }) => ({
    label,
    icon: kind === 'rclone' ? <CloudGlyph /> : undefined,
    items: locations.filter(l => l.kind === kind).map(l => ({
      value: l.id,
      label: l.label,
      icon: icon(l.id),
      ...locationLines(l),
      // A library Studio cannot reach can still be chosen when the pane
      // has something to offer for it: saving a location for its files,
      // or what can be written instead.
      // One on another computer can always be chosen: choosing it asks
      // its computer once.
      disabled: !l.available && !l.unasked && !isRemoteLocation(l) && !(l.kind === 'library' && (l.suggest || l.hint)),
    })),
  })).filter(g => g.items.length)
  if (canSave) {
    groups.push({ label: 'New', items: [{ value: SAVE_LOCATION, label: 'Save a location…', description: 'A folder on another computer that Studio reaches over ssh' }] })
  }
  return groups
}

/** A library a transfer cannot write: why, and what can be done. With
 *  `onSave` and a suggestion from the server (sign-in off), it offers to
 *  save a location for the library's files; with sign-in on it says what
 *  can be written instead. */
function LibraryLimit({ location, onSave }: { location: TransferLocation; onSave?: (l: TransferLocation) => void }) {
  const unreachable = !location.available
  const why = unreachable ? location.why ?? 'Try again later.' : location.readOnly ?? 'Studio cannot write there.'
  const save = onSave && location.suggest
    ? <Button size="sm" variant="secondary" onClick={() => onSave(location)}>Save a location for its files…</Button>
    : undefined
  return (
    <Callout tone={unreachable ? 'warning' : 'muted'} size="sm" className="xfer-limit"
      title={unreachable ? `${location.label} is not reachable` : `${location.label} is read only for transfers`} action={save}>
      <span className="xfer-limit-why">{why}{/[.!?]$/.test(why) ? '' : '.'}</span>
      {save && <span className="xfer-limit-hint"> If you can reach its folder over ssh, save a location for it and transfer there.</span>}
      {location.hint && <span className="xfer-limit-hint"> {location.hint}</span>}
    </Callout>
  )
}

export function TransferPane({
  name, locations: listed, state, onChange, onLoaded, refreshKey, role, onSaveLocation, selectable = true, onAsked,
}: {
  /** Names the pane for assistive technology, such as "First location". */
  name: string
  locations: TransferLocation[]
  state: PaneState
  onChange: (next: PaneState) => void
  /** Reports the entries listed, which the page needs to tell files from folders. */
  onLoaded: (h: PaneHandle) => void
  /** Bumped by the page to list the folder again, as after a transfer lands here. */
  refreshKey: number
  /** Which way this pane faces on a narrow screen, shown as a tag. */
  role?: 'source' | 'destination'
  /** Opens the dialog that saves a location: with no argument, an empty
   *  one; with a library, prefilled for its files. Given only with sign-in
   *  off, where saved locations are offered. */
  onSaveLocation?: (from?: TransferLocation) => void
  /** False for a pane that only chooses a folder, as the destination of a
   *  transfer started from Search or Query: no boxes, nothing selected. */
  selectable?: boolean
  /** Told what a listing of a location on another computer found of its
   *  computer, so the page's list shows it (heardAt). */
  onAsked?: (id: string, heard: Heard) => void
}) {
  // A library's name with its mark (libraryLabel.tsx).
  const locations = useNamedLocations(listed)
  const location = locations.find(l => l.id === state.locationId) ?? null
  // A location on another computer is listed whatever the list last heard
  // of it: one not checked yet, or one that refused or did not answer
  // (away), is listed on a press, which asks its computer once and says
  // what it found (onAsked). Away, nothing the page does by itself asks it.
  const remoteKind = isRemoteLocation(location)
  const away = !!location && remoteKind && !location.available && !location.unasked
  const asks = !!location && (!!location.unasked || away)
  const listable = !!location && (location.available || asks)
  const canList = !!location && (location.browsable || remoteKind)
  // Read by load when it runs: a change of these is the answer coming in,
  // which lists nothing again.
  const asking = useRef({ away, asks })
  asking.current = { away, asks }
  const libraries = useAppConfig().libraries ?? []
  const [held, setHeld] = useState<{ of: string; r: BrowseResult } | null>(null)
  // A listing shows under the location it was asked for only: files of the
  // location chosen before are not left to be picked under the next one's
  // name.
  const listing = held && held.of === location?.id ? held.r : null
  const heldFor = useRef<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<{ status: number; text: string; away?: boolean; todo?: string } | null>(null)
  const [filter, setFilter] = useState('')
  const [typedPath, setTypedPath] = useState(state.path)
  const anchor = useRef<string | null>(null)
  const seq = useRef(0)

  useEffect(() => { setTypedPath(state.path) }, [state.path])

  // `auto`: listed again by the page (refreshKey, as after a transfer
  // lands), or at a location the page picked (state.picked), which tries
  // no library computer that refused the sign-in (AUTO_REQUEST). A folder
  // or a location the person goes to, and Refresh, are theirs: one press
  // (New transfer) tries such a computer once, with the locations.
  const load = useCallback(async (auto = false) => {
    const { away: isAway, asks: isAsking } = asking.current
    if (!location || !listable || !canList || (isAway && auto)) {
      // A listing still under way is dropped: its late answer is of the
      // location chosen before.
      ++seq.current
      setLoading(false); setHeld(null); setError(null); onLoaded({ location, entries: [] })
      return
    }
    const mine = ++seq.current
    setLoading(true)
    // Asking its computer can take a while: what another location listed,
    // or said, is not left showing meanwhile, nor its files to the page.
    if (isAsking || heldFor.current !== location.id) {
      setHeld(null); setError(null)
      if (heldFor.current !== location.id) onLoaded({ location, entries: [] })
    }
    heldFor.current = location.id
    try {
      const r = await transferApi.browse(location.id, state.path, auto)
      if (mine !== seq.current) return
      setHeld({ of: location.id, r }); setError(null)
      onLoaded({ location, entries: r.entries })
      if (isAsking) onAsked?.(location.id, { available: true })
    } catch (e) {
      if (mine !== seq.current) return
      const err = e as TransferError
      setHeld(null); setError({ status: err.status ?? 0, text: err.message, away: err.away, todo: err.todo })
      onLoaded({ location, entries: [] })
      // A location that was asked takes the answer; one that is available
      // is marked away only by its computer (the server's away), never by
      // what one folder of it said.
      const heard = heardOf(err)
      if (heard && (isAsking || (remoteKind && !heard.available))) onAsked?.(location.id, heard)
    } finally {
      if (mine === seq.current) setLoading(false)
    }
    // onLoaded is the page's setter for this pane; it does not change what is listed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location?.id, listable, canList, state.path])

  const lastLoad = useRef({ load, refreshKey })
  useEffect(() => {
    const auto = !!state.picked || (lastLoad.current.load === load && lastLoad.current.refreshKey !== refreshKey)
    lastLoad.current = { load, refreshKey }
    void load(auto)
    // picked says whose this listing is; it does not change what is listed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [load, refreshKey])
  useEffect(() => { setFilter(''); anchor.current = null }, [state.locationId, state.path])

  const go = (path: string) => onChange({ ...state, path, selected: [], picked: false })
  // One try for each press, at a location on another computer that
  // refused or did not answer.
  // Its computer was not reached: the server says so (away) for a location
  // on another computer; a 502 from one of those is the folder's.
  const unreached = (e: { status: number; away?: boolean }) => !!e.away || (e.status === 502 && !remoteKind)
  const toTop = <Button size="sm" variant="secondary" onClick={() => go('')}>Go to the top</Button>
  const tryAgain = (
    <>
      <Button size="sm" variant="secondary" disabled={loading} onClick={() => void load(false)}>Try again</Button>
      {state.path ? toTop : null}
    </>
  )
  const entries = useMemo(() => sortEntries(listing?.entries ?? []), [listing])
  const q = filter.trim().toLowerCase()
  const visible = useMemo(() => (q ? entries.filter(e => e.name.toLowerCase().includes(q)) : entries), [entries, q])
  const visibleNames = visible.map(e => e.name)
  const selectedSet = new Set(state.selected)
  const selectedVisible = visibleNames.filter(n => selectedSet.has(n)).length
  const allState = selectedVisible === 0 ? false : selectedVisible === visible.length ? true : 'some'

  const setSelected = (selected: string[]) => onChange({ ...state, selected, picked: false })
  const toggle = (name: string, shift: boolean) => {
    if (shift && anchor.current) setSelected(rangeSelect(visibleNames, state.selected, anchor.current, name))
    else setSelected(selectedSet.has(name) ? state.selected.filter(n => n !== name) : [...state.selected, name])
    anchor.current = name
  }
  const rowClick = (e: ReactMouseEvent, name: string) => {
    if (!selectable) return
    if ((e.target as HTMLElement).closest('button, a, input, [role="checkbox"]')) return
    if (e.shiftKey && anchor.current) { setSelected(rangeSelect(visibleNames, e.metaKey || e.ctrlKey ? state.selected : [], anchor.current, name)); return }
    if (e.metaKey || e.ctrlKey) toggle(name, false)
    else { setSelected([name]); anchor.current = name }
  }

  const crumbs = useMemo(() => {
    const parts = state.path.split('/').filter(Boolean)
    return [
      { label: location?.label ?? 'Location' },
      ...parts.map(p => ({ label: p })),
    ]
  }, [state.path, location?.label])
  const parent = listing ? listing.parent : state.path ? state.path.split('/').slice(0, -1).join('/') : null

  return (
    <section className="xfer-pane" aria-label={name}>
      <div className="xfer-pane-head">
        <div className="xfer-pane-picker">
          <Combobox<string>
            aria-label={`${name}: location`}
            placeholder="Choose a location"
            items={locationItems(locations, !!onSaveLocation, libraries)}
            value={state.locationId}
            onValueChange={v => {
              if (v === SAVE_LOCATION) onSaveLocation?.()
              else if (v) onChange({ locationId: v, path: '', selected: [] })
            }}
            itemToStringLabel={v => locations.find(l => l.id === v)?.label ?? v}
            size="sm"
          />
          {role && <StatusBadge size="sm" variant={role === 'source' ? 'accent' : 'muted'}>{role === 'source' ? 'From' : 'To'}</StatusBadge>}
        </div>
        <a className="xfer-add-location" href="#view=settings:transfers">Add a location</a>
        {location && (
          <div className="xfer-pane-facts">
            <span className="xfer-pane-detail" title={location.detail}><TransferEnd location={location.id}>{location.detail}</TransferEnd></span>
            {location.indexed && <StatusBadge size="sm" variant="muted">Indexed</StatusBadge>}
            {!location.writable && !unknownWrite(location) && <StatusBadge size="sm" variant="muted">Read only</StatusBadge>}
          </div>
        )}
        {location?.kind === 'library' && location.available && !location.writable && (
          <LibraryLimit location={location} onSave={onSaveLocation} />
        )}
      </div>

      {location && (
        <div className="xfer-pane-nav">
          <IconButton label="Up one folder" icon={<UpGlyph />} size="sm" disabled={parent === null || !listable || away} onClick={() => { if (parent !== null) go(parent) }} />
          {location.browsable
            ? <Breadcrumbs className="xfer-crumbs" crumbs={crumbs} current="location" label={`${name}: path`}
                onSelect={(_c, i) => go(state.path.split('/').filter(Boolean).slice(0, i).join('/'))} />
            : <span className="xfer-crumbs muted">{location.label}</span>}
          {listable && !away && location.browsable && <RefreshButton size="sm" iconOnly onRefresh={() => load()} refreshing={loading} />}
        </div>
      )}
      {location && (
        <div className="xfer-pane-path">
          {/* Enter goes to the path typed; a form would not submit on Enter
              with the filter box beside it and no submit button. */}
          <Input size="sm" aria-label={`${name}: path`} value={typedPath} placeholder="/" onChange={e => setTypedPath(e.target.value)}
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); go(typedPath.trim().replace(/^\/+|\/+$/g, '')) } }}
            onBlur={() => { if (!location.browsable && typedPath.trim() !== state.path) go(typedPath.trim().replace(/^\/+|\/+$/g, '')) }}
            disabled={!listable || away} />
          {location.browsable && (
            <SearchInput size="sm" value={filter} onValueChange={setFilter} label={`Filter ${name}`} placeholder="Filter" className="xfer-filter" />
          )}
        </div>
      )}

      <div className="xfer-list" role="region" aria-label={`${name}: files`}>
        {!locations.length && (
          <EmptyState variant="bare" title="No locations" description="Libraries, folders on this computer, clusters and saved locations appear here when Studio can reach them." />
        )}
        {locations.length > 0 && !location && (
          <EmptyState variant="bare" title="Choose a location" description="Pick a library, a folder on this computer, a cluster or a saved location." />
        )}
        {location && !listable && (location.kind === 'library'
          ? <LibraryLimit location={location} onSave={onSaveLocation} />
          : <Callout tone="warning" size="sm" title={`${location.label} is not reachable`}>{location.why ?? 'Try again later.'}</Callout>)}
        {location?.available && !location.browsable && (
          <EmptyState variant="bare" title="This location cannot be listed" description="Type a path above. As a source, the path typed is what is sent; as a destination, files land in it." />
        )}
        {away && !error && !loading && (
          <Callout tone="warning" size="sm" title={`${location.label} is not reachable`} action={tryAgain}><Said text={location.why ?? 'Try again later.'} todo={location.todo} /></Callout>
        )}
        {listable && canList && error && (
          <Callout tone={unreached(error) ? 'warning' : 'error'} size="sm"
            title={error.status === 404 ? 'This folder no longer exists' : unreached(error) ? `Cannot reach ${location!.label}` : 'Cannot list this folder'}
            action={away ? tryAgain : state.path ? toTop : undefined}>
            <Said text={error.text} todo={error.todo} />
          </Callout>
        )}
        {listable && canList && !error && !listing && loading && (
          <div className="muted xfer-pad"><Loader inline size={16} label={asks || remoteKind ? 'Asking its computer…' : 'Listing…'} /></div>
        )}
        {listing && !error && (
          entries.length === 0
            ? <EmptyState variant="bare" title="This folder is empty" />
            : (
              <table className="xfer-table">
                <thead>
                  <tr>
                    {selectable && <th className="xfer-col-check">
                      <Checkbox aria-label={`Select all in ${name}`} checked={allState === true} indeterminate={allState === 'some'}
                        disabled={!visible.length}
                        onCheckedChange={() => setSelected(allState === true
                          ? state.selected.filter(n => !visibleNames.includes(n))
                          : [...new Set([...state.selected, ...visibleNames])])} />
                    </th>}
                    <th className="xfer-col-name">Name</th>
                    <th className="xfer-col-size">Size</th>
                    <th className="xfer-col-mtime">Modified</th>
                  </tr>
                </thead>
                <tbody>
                  {visible.map(e => {
                    const on = selectable && selectedSet.has(e.name)
                    return (
                      <tr key={e.name} {...nameTip(e.name, e.type === 'dir' ? '' : e.type === 'link' ? 'Link' : bytesText(e.size))} className={on ? 'on' : undefined} aria-selected={selectable ? on : undefined}
                        onClick={ev => rowClick(ev, e.name)}
                        onDoubleClick={() => { if (e.type === 'dir') go(joinPath(state.path, e.name)) }}>
                        {selectable && <td className="xfer-col-check">
                          <Checkbox aria-label={`Select ${e.name}`} checked={on}
                            onClick={ev => { ev.stopPropagation(); toggle(e.name, ev.shiftKey); ev.preventDefault() }} />
                        </td>}
                        <td className="xfer-col-name"><span className="xfer-name">
                          <span className={`xfer-glyph ${e.type}`}>{e.type === 'dir' ? <FolderGlyph /> : e.type === 'link' ? <LinkGlyph /> : <FileGlyph />}</span>
                          {e.type === 'dir'
                            ? <button type="button" className="xfer-dir" data-tip-text="" onClick={() => go(joinPath(state.path, e.name))}>{e.name}</button>
                            : <span className="xfer-file" data-tip-text="">{e.name}</span>}
                        </span></td>
                        <td className="xfer-col-size">{e.type === 'dir' ? '' : bytesText(e.size)}</td>
                        <td className="xfer-col-mtime">{modifiedText(e.mtime)}</td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            )
        )}
        {listing && !error && entries.length > 0 && !visible.length && <p className="muted xfer-pad">Nothing here matches “{filter}”.</p>}
      </div>
      {listing && !error && (
        <div className="xfer-pane-foot muted">
          {selectable && state.selected.length ? `${state.selected.length.toLocaleString()} of ${entries.length.toLocaleString()} selected` : `${entries.length.toLocaleString()} ${entries.length === 1 ? 'item' : 'items'}`}
          {listing.truncated && ' · showing the first 2,000 by name'}
          {selectable && state.selected.length > 0 && <Button size="xs" variant="ghost" onClick={() => setSelected([])}>Clear</Button>}
        </div>
      )}
    </section>
  )
}
