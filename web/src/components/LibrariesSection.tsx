import { type ReactNode, useEffect, useRef, useState } from 'react'
import { shownInterval } from '../live'
import {
  ActionMenu, Button, Callout, Card, CopyButton, IconButton, Input, Loader, type MenuEntry, Modal, ProgressBar, Select, StatusBadge, toast, useConfirm,
} from '@parallelworks/ui'
import { AddIcon, CloseIcon, MoreIcon } from '@parallelworks/ui/icons'
import { BUCKET_EVERY, COPY_EVERY, api, userMachineRef, userShown, bucketWhere, copyFrom, copyWhere, endpointItems, listingCost, textCost, type BucketTextEstimate, type BucketTextPass, type BuildProgress, type IndexDepth, type ReadThrough, type SettingsLibrary, type UserLibrary } from '../api'
import { IndexDepthSelect, UNSTORED_LIBRARY_DEPTH, deeper, depthLabel } from './IndexDepth'
import { knownLibraries, reloadAppConfig, useAppConfig } from '../config'
import { onIndexSynced } from '../indexSynced'
import { LibraryMark } from '../libraryLabel'
import { onLastSearch } from '../lastSearch'
import { builtNow, librariesChanged, onLibrariesChanged, reloadWhenLibrariesBuilt } from '../libraryWatch'
import { builtWrong, LAST_SEARCH_FAILED, lastSearchFailed, lostText } from '../libraryState'
import { AccessText, emptyFolderText, heldFoldersText, libraryAccess, MAIN_FOLDER_OTHER, missingFolderText } from './LibraryScope'
import { LibraryAccessSection, type MainFiles } from './LibraryAccess'
import { LibraryWriteChoice } from './LibraryWrite'
import { REMOTE_INDEX } from '../libraryWords'
import { AddLibrary } from './AddLibrary'
import { buildNotes, PagesNotReadNote } from './BuildNotes'
import { LibraryExport } from './LibraryExport'
import { LibraryImport } from './LibraryImport'
import { CLUSTER_STARTED, IMPORT_ABOUT, addOptions, addedMessage } from './LibraryAddDialogs'
import { FolderPicker, errText, json, type SetupStatus } from './PrimaryFolder'
import { DeleteIndexDialog, IndexControls, IndexJobView, IndexLogButton, IndexScanView, LastBuild, LibraryLogButton, useIndexControls } from './IndexActivity'
import { LibraryLeaveOut } from './LeaveOut'
import { useIndexStatus } from '../indexActivity'
import { FOCUS_LIBRARY_EVENT, FOCUS_LIBRARY_KEY } from './OmittedLine'
import { ComputerThreads } from './ComputerThreads'
import { ReadThroughControl } from './ReadThroughControl'
import { InlineLibraryName } from './RenameLibrary'
import { bytesText } from '../transferApi'
import { plural } from '../plural'
import type { MachineRef } from '../machines'
import { libraryMachine, MachineGlyph } from './MachineLabel'
import { attachedStorage, cloudHomeFate, underCloudHome, useCloudHomes, useMovePlans, useLibrariesGone } from '../cloudHome'

/** A user library as listed, with how it is reached. */
type UserLib = UserLibrary
interface UserList { libraries: UserLib[]; available: boolean; ssh: boolean; pw: boolean; pwOffered: boolean; workflow: boolean; space?: boolean; home?: string }

/** The kinds of library, in the words the setup wizard's Other libraries
 *  step uses for the forms it shares with this page. */
export type LibraryKind = 'local' | 'ssh' | 'pw' | 'cluster'
export const KINDS: Record<LibraryKind, { label: string; description: string }> = {
  local: { label: 'A GUFI index on this machine', description: 'An index already built here. The Studio does not change it or its files.' },
  ssh: { label: 'A GUFI index on a remote computer over ssh', description: `Read with your own ssh keys. ${REMOTE_INDEX}` },
  pw: { label: 'A GUFI index on a remote computer, over pw ssh', description: `An index already on one of the remote computers the pw CLI reaches, read over pw ssh. ${REMOTE_INDEX}` },
  cluster: { label: 'An index built on a cluster', description: 'Built on one of your clusters with your own key. Only you see it.' },
}

const isBuilding = (state: string | undefined) => state === 'building' || state === 'updating'

/** The note on the row of a library built on a remote system whose depth its
 *  index does not have yet. A library with no recorded depth has none: what
 *  its index holds is not known. */
function depthNote(l: UserLib): string | null {
  if (!l.depth || !l.builtDepth) return null
  if (isBuilding(l.state)) {
    if ((l.buildingDepth ?? l.builtDepth) !== l.depth) return 'Depth changed, applies at the next Rebuild'
    return l.builtDepth !== l.depth ? 'Depth changed, applies when this build finishes' : null
  }
  return l.builtDepth !== l.depth ? 'Depth changed, Rebuild to apply' : null
}

/** What a rebuild at a deeper depth costs. */
const DEPTH_TIME: Record<IndexDepth, string> = {
  names: '',
  text: 'Reading the files takes longer than indexing their names.',
  ocr: 'Reading images and scanned pages adds to the time.',
  'meaning-documents': 'Search by meaning is the slowest part of indexing, so it takes much longer than a build without it.',
  'meaning-full': 'Search by meaning is the slowest part of indexing, and on all files it takes about three times as long as on documents.',
  'meaning-whole': 'Indexing can take much longer. If you have many long files, use Meaning on all files unless you need to search beyond the first twelve passages.',
}

/**
 * Under the row of a library built on a remote system, after its depth
 * changed: the choice to rebuild now or later, or, with a build running,
 * that the change waits for the next one. `from` is the depth its index has,
 * as far as is known.
 */
function DepthRebuild({ l, host, from, busy, onRebuild, onClose }: {
  l: UserLib; host: string; from: IndexDepth; busy: boolean; onRebuild: () => void; onClose: () => void
}) {
  const to = l.depth!
  const name = depthLabel(to)
  if (isBuilding(l.state)) {
    if (l.buildingDepth === to) return null
    return (
      <Callout tone="info" size="sm" live title={`${name} applies to the next build`} onDismiss={onClose}>
        A build is running on {host} and finishes at the depth it started with. Rebuild once it is done.
      </Callout>
    )
  }
  return (
    <Callout tone="info" size="sm" live title={`Rebuild at ${name}?`}>
      {deeper(to, from) || !l.indexRoot
        ? <>The index on {host} is built again at this depth. {l.indexRoot && 'The current index keeps answering searches until the new one replaces it. '}{DEPTH_TIME[to]}</>
        : <>Search keeps working without a rebuild. A rebuild drops what the index holds past {name}, which makes it smaller.</>}
      <div style={{ display: 'flex', gap: 6, marginTop: 8 }}>
        <Button variant="primary" size="sm" loading={busy} onClick={onRebuild}>Rebuild now</Button>
        <Button variant="secondary" size="sm" disabled={busy} onClick={onClose}>Later</Button>
      </div>
    </Callout>
  )
}

/** A build's progress under its row: the phase, how far through it where that
 *  is `known` (done of total), and folders so far. */
function BuildLine({ progress, known = false }: { progress: BuildProgress | null | undefined; known?: boolean }) {
  const share = known && !!progress?.total
  return (
    <div className="lib-build">
      <ProgressBar label={progress?.phase ?? 'Starting'} value={share ? progress.done : null} max={share ? progress.total : 1} detail={progress?.current ?? undefined} />
    </div>
  )
}

type Tone = 'success' | 'warning' | 'error' | 'info'
/** One of a library's details: a label and its value. A path shows on one
 *  line, cut in the middle where it is too long, whole on hover, with Copy. */
interface Detail { label: string; value?: ReactNode; path?: string; host?: string; mono?: boolean
  /** What its Copy copies, where "the <label> path of <library>" reads badly. */
  what?: string
  /** Its path wraps, as cut short it would lose what tells its place from another. */
  whole?: boolean }
interface Row {
  key: string
  name: string
  /** What it is, in a few words. Its access and where it is stand beside its name. */
  kind: string
  /** Its access as the Library switcher names it, for a library the app's
   *  list does not carry yet. */
  access: string
  /** The machine it is on, for one the app's list does not carry yet. */
  machine?: MachineRef | null
  /** Its state, with its counts and when it was last indexed (`facts`, on
   *  the state's line) and anything else to know (`notes`, under it). */
  state: { tone: Tone; text: string; pulse?: boolean; facts: ReactNode[]; notes: ReactNode[] }
  details: (Detail | null | false | undefined)[]
  /** What the index has: its full-text tables, and vectors for search by meaning. */
  fullText: boolean
  meaning: boolean
  /** It is still being counted, so what it has is not known yet. */
  counting?: boolean
  /** For a library the Studio builds: its depth, which can be changed here,
   *  and when a change applies: at the sync, in the background, for one
   *  built here; at the next Rebuild for one built on a remote system. */
  depth?: { value: IndexDepth; reload: () => Promise<unknown>; applies: 'sync' | 'rebuild'; built?: IndexDepth | null; building?: boolean
    /** Why this viewer may not set it: one of the deployment's libraries on
     *  a shared Studio, set by its administrators. */
    locked?: string }
  /** The everyday actions, at the card's right: the one that keeps its
   *  index current first in every kind (Update index, Rebuild, List again,
   *  Check, Refresh). */
  actions: ReactNode
  /** What takes it away (Delete index, Remove), behind More; each asks first. */
  more: MenuEntry[]
  /** Under the details: a build's progress, a question about its depth. */
  detail?: ReactNode
  /** The card's quiet last line: how the last run went, and the index log. */
  footer?: ReactNode
}

const when = (iso: string | null) => (iso ? new Date(iso).toLocaleString() : '')


/** Whether a bucket library's objects' text is read, as offered. */
const TEXT_CHOICES: { value: 'off' | 'on'; label: string }[] = [
  { value: 'off', label: 'Off' }, { value: 'on', label: 'After each listing' },
]

/** What reading a bucket library's text would read and cost, for the
 *  question before it is turned on. */
function TextEstimate({ e }: { e: BucketTextEstimate }) {
  const { money, time } = textCost(e)
  const left = [
    e.over > 0 && `${plural(e.over, 'object')} over ${bytesText(e.maxBytes)} (${bytesText(e.overBytes)})`,
    e.other > 0 && `${plural(e.other, 'object')} of kinds no reader reads, such as images and data files`,
  ].filter(Boolean)
  return (
    <>
      <p>
        {e.objects > 0 ? <>Reads {plural(e.objects, 'object')}, {bytesText(e.bytes)}: text files and documents.</> : <>There is nothing new to read.</>}
        {e.done > 0 && <> {plural(e.done, 'object')} read before ({bytesText(e.doneBytes)}) are not read again.</>}
        {left.length > 0 && <> Left out: {left.join('; ')}.</>}
      </p>
      <p>{money}{time && <> {time}</>}</p>
      <p>After this, each listing reads only the objects that are new or changed. Turning it off stops reading; the text read so far stays searchable.</p>
    </>
  )
}

/** What a bucket library's last text pass did, in the row's notes. */
function textNotes(on: boolean, p: BucketTextPass | null | undefined): string[] {
  if (!p) return []
  const read = Object.values(p.read ?? {}).reduce((a, b) => a + b, 0)
  const out = [on
    ? `${plural(p.files, 'object')} with text; the last pass ${read ? `read ${plural(read, 'object')}, ${bytesText(p.bytes)} in ${plural(p.requests, 'request')}` : 'had nothing new to read'}, ${when(p.at)}`
    : `${plural(p.files, 'object')} keep the text read before; reading text is off`]
  const unread = (p.read?.failed ?? 0) + (p.read?.missing ?? 0) + (p.read?.changed ?? 0)
  if (unread > 0) out.push(`${plural(unread, 'object')} could not be read (gone, changed since the listing, or unreadable); see the index log`)
  if (p.stopped) out.push('the last pass was stopped; the next goes on from there')
  for (const m of p.missing ?? []) out.push(m)
  if (p.error) out.push(`the last pass failed: ${p.error}`)
  return out
}
/** A transfer's details on the Transfers page (TransfersView's transferHash). */
const transferHash = (id: string) => `#view=transfers?transfer=${encodeURIComponent(id)}`
/** Why a library the deployment set has no Remove, and where it is removed. */
const PINNED_NOTE = 'Named in the server\'s STUDIO_LIBRARIES setting; remove it there and restart the Studio.'
const many = (n: number, one: string, more: string) => `${n.toLocaleString()} ${n === 1 ? one : more}`
/** An index connected as it is that is still being counted (its connection
 *  test ran past its minute): searched both ways until the count is in. */
const COUNTING = 'counting the whole index'
const HOLDS_COUNTING = 'Being counted; searched by words and meaning meanwhile'
const counts = (dirs: number | null, files: number | null) =>
  dirs != null ? `${many(dirs, 'folder', 'folders')}, ${many(files ?? 0, 'file', 'files')}` : null

/**
 * Settings > Indexing > Libraries: one list of every library the Studio searches, and
 * one control to add another (AddLibrary). The main folder is the one the
 * Studio indexes itself and writes to; on a single-user install it can be
 * changed and its index rebuilt here. An index the Studio builds of a folder
 * on this machine is read only unless its card says Read and write (sign-in
 * off); piko, started in its folder and allowed, can change its files all
 * the same. The Studio changes no files of every other library: a GUFI
 * index already there (/api/libraries); an index it builds on a remote
 * system over ssh or pw ssh, one already there, or one built on a cluster
 * through the platform (/api/user-libraries), where Transfers can copy
 * files the person's account can write. Builds show their progress under
 * their row.
 */
export function LibrariesSection({ pollMs = 1000, heading = true, mainFiles, active = true }: {
  pollMs?: number
  /** Whether the page it is on is shown: it stays mounted while hidden, and
   *  what is gone or cannot be read is looked at again as it is shown. */
  active?: boolean
  /** Who may change files in the main library, for those who may set it. */
  mainFiles?: MainFiles
  /** Off where the page around it already names it, as a tab of Settings, Indexing does. */
  heading?: boolean
}) {
  const cfg = useAppConfig()
  const [libs, setLibs] = useState<SettingsLibrary[] | null>(null)
  const [loadError, setLoadError] = useState('')
  const [user, setUser] = useState<UserList>({ libraries: [], available: false, ssh: false, pw: false, pwOffered: false, workflow: false })
  const [canBuild, setCanBuild] = useState(false)
  const [endpoints, setEndpoints] = useState<string[]>([])
  // The viewer's ACTIVATE buckets can be added.
  const [buckets, setBuckets] = useState(false)
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  // Opened by its address with the form already showing
  // (#view=settings:libraries?add=1, ADD_LIBRARY_HASH).
  const [adding, setAdding] = useState(() => /^#view=settings:libraries\?(?:.*&)?add=1(?:&|$)/.test(location.hash))
  const openedByLink = useRef(adding)
  const addForm = useRef<HTMLElement | null>(null)
  // Brought into view as the lists above it load, for the first moments
  // after the page opens: scrolled once at once, it was pushed down again by
  // the libraries arriving.
  const openedAt = useRef(Date.now())
  const [linked, setLinked] = useState(0)
  // That address while this page is already open (Settings visited
  // earlier, the section kept): the address changes, the page does not load.
  useEffect(() => {
    const onHash = () => {
      if (!/^#view=settings:libraries\?(?:.*&)?add=1(?:&|$)/.test(location.hash)) return
      openedByLink.current = true
      openedAt.current = Date.now()
      setAdding(true)
      setLinked(n => n + 1)
    }
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])
  // Add a library opens its form under the list, below the fold on a
  // smaller window, so the form is brought into view as a link brings it.
  const openAdd = () => {
    openedByLink.current = true
    openedAt.current = Date.now()
    setAdding(true)
    setLinked(n => n + 1)
  }
  useEffect(() => {
    if (!openedByLink.current || libs === null || !addForm.current) return
    if (Date.now() - openedAt.current > 3000) { openedByLink.current = false; return }
    addForm.current.scrollIntoView?.({ block: 'start' })
  }, [libs, user, status, adding, linked])
  const [changing, setChanging] = useState(false)
  const [restarting, setRestarting] = useState(false)
  // Library lists: a file of libraries to import, and one to export.
  const [importing, setImporting] = useState(false)
  const [exporting, setExporting] = useState(false)
  // The library just given a depth its index does not have, and the depth
  // that index has: what the choice under its row is about.
  const [asked, setAsked] = useState<{ id: string; from: IndexDepth } | null>(null)
  const ready = useRef(new Set<string>())
  const readyHere = useRef<Set<string> | null>(null)
  // The main folder as the listing last said it: gone, not made yet, empty
  // or none of these.
  const mainWas = useRef<string | null>(null)

  const loadLibs = () => api.libraries().then(r => {
    setLibs(r.libraries); setCanBuild(!!r.canBuild); setBuckets(!!r.buckets); setEndpoints(r.bucketEndpoints ?? []); setLoadError('')
    // A library built here that just finished joins the switcher.
    const now = new Set(r.libraries.filter(l => l.build && !isBuilding(l.build.state) && l.caps.index).map(l => l.id))
    if (readyHere.current && [...now].some(id => !readyHere.current!.has(id))) reloadAppConfig()
    readyHere.current = now
    // A folder gone, put back or held since the page loaded: the switcher,
    // Details and Status read the app's config, so it is read again. As the
    // page last read it, not as this list's first render had it.
    const known = knownLibraries() ?? cfg.libraries
    if (r.libraries.some(l => { const c = known?.find(x => x.id === l.id); return c && (c.writable !== l.writable || c.missing !== l.missing || c.empty !== l.empty || c.heldWhy !== l.heldWhy || `${c.heldFolders ?? ''}` !== `${l.heldFolders ?? ''}`) })) reloadAppConfig()
    // The main card reads its folder's details from the setup status, read
    // as the page opens: read again when the listing says the folder went
    // or came back, or one never indexed is there now, so the card and
    // Update index follow it.
    const main = r.libraries.find(l => l.primary)
    const mainNow = main ? `${main.missing ?? ''}\n${main.notMade ?? ''}\n${main.empty ?? ''}` : ''
    if (mainWas.current !== null && mainWas.current !== mainNow) void loadStatus()
    mainWas.current = mainNow
  }).catch(e => setLoadError(errText(e)))
  // The list reloads while a build runs; one toast stands for a failure
  // that repeats rather than stacking another each time.
  const loadUser = () => Promise.all([api.userLibraries(), api.spaceStatus(true).then(s => ({ space: !!(s?.available || s?.cluster), home: s?.cluster ?? '' }), () => ({ space: false, home: '' }))]).then(([r, { space, home }]) => {
    const list = r as Partial<UserList>
    const libraries = list.libraries ?? []
    setUser({ libraries, available: !!list.available, ssh: !!list.ssh, pw: !!list.pw, pwOffered: !!(list.pwOffered ?? list.pw), workflow: !!list.workflow, space, home })
    // A library that just finished building joins the switcher.
    const now = new Set(libraries.filter(l => l.state === 'ready').map(l => l.id))
    if ([...now].some(id => !ready.current.has(id)) && ready.current.size + now.size > 0) reloadAppConfig()
    ready.current = now
  }).catch(e => toast.error(errText(e), { id: 'user-libraries-load' }))
  // The main folder's details on a single-user install; the file count walks
  // the index, so it follows in a second request.
  const loadStatus = async (): Promise<SetupStatus | null> => {
    const s = await json<SetupStatus>('/api/setup/status').catch(() => null)
    setStatus(s)
    if (s?.standalone && s.primary?.indexed) void json<SetupStatus>('/api/setup/status?files=1').then(setStatus).catch(() => {})
    return s
  }
  // The main folder's indexing, as every other view shows it.
  const ix = useIndexStatus()
  const indexing = !!ix?.running
  const wasIndexing = useRef(false)
  useEffect(() => {
    // A job just ended: the counts and what the index supports changed.
    if (wasIndexing.current && !indexing) { void Promise.all([loadLibs(), loadStatus()]).then(() => reloadAppConfig()) }
    wasIndexing.current = indexing
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [indexing])

  useEffect(() => {
    void loadLibs()
    void loadUser()
    void loadStatus()
    // A library added elsewhere, such as the Library page's dialog, while
    // this list stays mounted in hidden Settings.
    const changed = onLibrariesChanged(() => { void loadLibs(); void loadUser() })
    // A sync of the main library ended (Sync now, or a timed one the index
    // status shows): a folder in it it held, or found back, is on its card.
    // Such a sync is no index job, so the job's end below does not see it.
    const synced = onIndexSynced(() => { void loadLibs() })
    // A search made on another page, while this one stays mounted.
    const searched = onLastSearch(last => setUser(u => u.libraries.some(l => l.id in last)
      ? { ...u, libraries: u.libraries.map(l => (l.id in last ? { ...l, lastSearch: last[l.id] } : l)) } : u))
    return () => { changed(); synced(); searched() }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  // A library named in a search's or a query's "left out" line: its row is
  // brought into view and marked for a few seconds.
  const [focused, setFocused] = useState<string | null>(null)
  const loaded = !!libs
  useEffect(() => {
    if (!loaded) return
    let timer = 0
    const focus = (id: string | null) => {
      try { sessionStorage.removeItem(FOCUS_LIBRARY_KEY) } catch { /* none */ }
      if (!id) return
      setFocused(id)
      window.setTimeout(() => document.querySelector(`[data-library="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'center' }), 50)
      window.clearTimeout(timer)
      timer = window.setTimeout(() => setFocused(null), 4000)
    }
    let stored: string | null = null
    try { stored = sessionStorage.getItem(FOCUS_LIBRARY_KEY) } catch { /* none */ }
    focus(stored)
    const on = (e: Event) => focus(String((e as CustomEvent).detail ?? '') || null)
    window.addEventListener(FOCUS_LIBRARY_EVENT, on)
    return () => { window.removeEventListener(FOCUS_LIBRARY_EVENT, on); window.clearTimeout(timer) }
  }, [loaded])
  // A build that ended with a new index: Status, the footer and what else
  // shows its counts read them now, not at their next timed reading.
  const built = useRef(new Map<string, string>())
  useEffect(() => {
    let ended = false
    for (const [id, at] of [...(libs ?? []).map(l => [l.id, l.build?.builtAt] as const), ...user.libraries.map(l => [l.id, l.builtAt] as const)]) {
      const was = built.current.get(id)
      built.current.set(id, at ?? '')
      if (was !== undefined && at && at !== was) ended = true
    }
    if (ended) builtNow()
  }, [libs, user.libraries])
  // A pass that failed, or went through again, says so in Status too.
  const wrong = useRef<string | null>(null)
  useEffect(() => {
    if (!libs) return
    const now = JSON.stringify(libs.map(l => [l.id, builtWrong(l)?.text]))
    const was = wrong.current
    wrong.current = now
    if (was !== null && was !== now) librariesChanged()
  }, [libs])
  // Follow running builds: every few seconds for those the Studio runs
  // itself (here, or on a remote system over the session), every 15 s for
  // the platform's workflow runs.
  const followHere = (libs ?? []).some(l => isBuilding(l.build?.state) || l.copyOf?.looking || l.bucket?.reading)
  const followRemote = user.libraries.some(l => l.built && isBuilding(l.state))
  const followRuns = user.libraries.some(l => !l.built && isBuilding(l.state))
  useEffect(() => {
    if (!followHere && !followRemote && !followRuns) return
    const fast = followHere || followRemote
    return shownInterval(() => {
      if (followHere) void loadLibs()
      if (followRemote || followRuns) void loadUser()
    }, fast ? Math.max(pollMs * 2, 2000) : 15_000)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [followHere, followRemote, followRuns])

  // Removing asks first, and says what goes and what stays. It is red, and
  // the dialog an alert, only where it deletes something: the index the
  // Studio built in a folder of its own.
  const { confirm, dialog } = useConfirm()
  // The main folder's Delete index, from its More menu.
  const mainControls = useIndexControls()
  const askRemove = (label: string, what: ReactNode, deletes: boolean, run: () => Promise<unknown>) => void confirm({
    title: `Remove ${label}?`, description: what, confirmLabel: 'Remove', destructive: deletes, onConfirm: run,
  })
  // Rebuild (Update index for the main folder) on a card whose folder, or a
  // folder in it, a sync holds would empty what it keeps, where the drive may
  // only be unplugged: it asks first, with how much the index holds.
  const askRebuild = (label: string, button: string, folder: string | null, files: number | null, run: () => Promise<unknown>) => void confirm({
    title: `${button} ${label}?`, confirmLabel: button, destructive: true, onConfirm: run,
    description: folder
      ? `A folder in it, ${folder}, is empty now, so ${button} empties its part of the index of ${label}; if it is on a drive that is not connected, connect the drive instead.`
      : `Its folder is empty now, so ${button} empties the index of ${label}${files !== null ? `, which holds ${plural(files, 'file')}` : ''}; if the folder is on a drive that is not connected, connect the drive instead.`,
  })
  const act = async (key: string, fn: () => Promise<unknown>, done?: string) => {
    setBusy(key)
    try { await fn(); if (done) toast.success(done) } catch (e) { toast.error(errText(e)) } finally { setBusy(null) }
  }
  // Rebuild of a library the Studio builds says it started, and then how it
  // ended: a rebuild that fails at once (a copy whose computer refused the
  // sign-in) says so, where a check mark at the press would say it went.
  const shownHere = useRef(true)
  useEffect(() => { shownHere.current = true; return () => { shownHere.current = false } }, [])
  const rebuildBuilt = (id: string, label: string) => act(id, async () => {
    const r = await api.rebuildLibrary(id)
    toast.info(`Rebuilding ${label}.`)
    await loadLibs()
    const job = r.job?.id
    if (!job) return
    void (async () => {
      for (let i = 0; i < 3600 && shownHere.current; i++) {
        await new Promise(res => setTimeout(res, 1000))
        const j = await api.indexJob(job).catch(() => null)
        if (!j || j.state === 'queued' || j.state === 'running') continue
        if (!shownHere.current) return
        await loadLibs()
        if (j.state === 'error') toast.error(`The rebuild of ${label} failed: ${(j.error ?? 'see its log').slice(0, 300)}`)
        else if (j.state === 'done') toast.success(`Rebuilt ${label}.`)
        return
      }
    })()
  })
  // A copy library's Update now looks first, without emptying anything,
  // and only where the look this press started (named in its answer) ends
  // with the location's folder empty does the page ask, with the count; a
  // yes looks again, allowed to empty the copy. A timed look, or another
  // page's press, names no look of this page's, so nothing is asked here.
  const pressed = useRef(new Map<string, { look: string; from: string }>())
  const updateCopy = (id: string, from: string, empty = false) => act(id, async () => {
    const r = await api.updateCopy(id, empty)
    if (r.look && !empty) pressed.current.set(id, { look: r.look, from })
    await loadLibs()
  }, `Looking for changes at ${from}.`)
  useEffect(() => {
    for (const [id, p] of pressed.current) {
      const l = libs?.find(x => x.id === id)
      const c = l?.copyOf
      if (!l || !c) { pressed.current.delete(id); continue }
      if (c.looking || c.running) continue
      pressed.current.delete(id)
      if (c.look !== p.look || !c.sourceEmpty) continue
      void confirm({
        title: `Update ${l.label}?`, confirmLabel: 'Update now', destructive: true, onConfirm: () => updateCopy(id, p.from, true),
        description: `The folder at ${p.from} has no files now, so Update now deletes the copy's ${plural(c.kept ?? l.build?.files ?? 0, 'file')} and empties the index of ${l.label}; if it is on a drive that is not connected, connect the drive instead.`,
      })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [libs])
  // Reading a bucket's text asks first, with what it would read and cost.
  const askText = (id: string, label: string) => void act(id, async () => {
    const e = await api.bucketTextEstimate(id)
    confirm({
      title: `Read the text of ${label}?`, description: <TextEstimate e={e} />,
      confirmLabel: e.objects > 0 ? `Read ${plural(e.objects, 'object')}` : 'Turn on',
      onConfirm: () => act(id, async () => { await api.setBucketText(id, true); await loadLibs() }, `Listing ${label}, then reading its text.`),
    })
  })
  const added = (message: string) => {
    toast.success(message)
    setAdding(false)
    void loadLibs()
    void loadUser()
    reloadAppConfig()
    reloadWhenLibrariesBuilt()
  }
  // After an import the dialog stays open with each entry's result.
  const imported = (count: number) => {
    if (!count) return
    void loadLibs()
    void loadUser()
    reloadAppConfig()
    reloadWhenLibrariesBuilt()
  }
  const capsOf = (id: string) => cfg.libraries?.find(l => l.id === id)?.caps
  // The clusters of the viewer's libraries reached over pw ssh: a cloud
  // cluster's home is deleted with it, which their cards say.
  const clouds = useCloudHomes(user.libraries.filter(l => l.transport !== 'ssh' && l.site).map(l => l.site))
  // The viewer's libraries whose folder or index is gone from their system
  // (a cloud cluster destroyed and started again, say), or there and not
  // readable now, asked again as useLibrariesGone says.
  const { gone, checking, again: lookAgain } = useLibrariesGone(user.libraries, active, k => setUser(u => (u.libraries.some(l => k.lastSearch && l.id in k.lastSearch && JSON.stringify(k.lastSearch[l.id]) !== JSON.stringify(l.lastSearch ?? null))
    ? { ...u, libraries: u.libraries.map(l => (l.id in k.lastSearch! ? { ...l, lastSearch: k.lastSearch![l.id] } : l)) } : u)),
    () => { void loadUser() })
  // A built library whose index or folder can be lost with home can be moved.
  const plans = useMovePlans(user.libraries.filter(l => l.built && l.transport !== 'ssh' && !isBuilding(l.state)
    && (underCloudHome(clouds[l.site], l.indexFolder) || (!l.shared && underCloudHome(clouds[l.site], l.sourceRoot)))).map(l => l.id))
  // Another host that has a library's files, where its originals are also
  // read (the assistant's read_original, and the viewer). Shown where it is
  // set, and where it can be set: the ssh keys it uses are this account's,
  // which only a Studio with sign-in off lends.
  const throughRow = (id: string, label: string, current: ReadThrough | null | undefined, canEdit: boolean, reload: () => Promise<unknown>): Detail | null =>
    current || canEdit
      ? { label: 'Originals via', value: <ReadThroughControl id={id} label={label} current={current} canEdit={canEdit} onChanged={async () => { await reload() }} /> }
      : null
  // The threads a query or a build on a library's computer runs with, and
  // why; Change for those who may set it for the computer.
  const threadsRow = (l: UserLib): Detail => ({ label: 'Threads', value: <ComputerThreads id={l.id} label={l.label} /> })
  // Remove, behind More: it asks first, and says what goes and what stays.
  // `why` is why the viewer may not: one of the deployment's libraries, on a
  // Studio with sign-in, for someone who does not administer it.
  const removeEntry = (label: string, disabled: boolean, deletes: boolean, onClick: () => void, why?: string): MenuEntry => ({
    label: 'Remove', description: deletes ? 'Deletes its index; the files are not touched' : 'Stops searching it; its index stays',
    destructive: deletes, disabled: disabled || !!why,
    disabledReason: why || (disabled ? 'Wait for the build or the action running now to finish.' : undefined), onClick,
    keywords: label,
  })
  // A library the Studio built on a remote system: Remove keeps its index
  // there; this deletes it too, as the viewer, and never the folder indexed.
  const removeWithIndex = (l: UserLib, where: string): MenuEntry => ({
    label: 'Remove and delete index', description: 'Deletes the index it built there; the files are not touched',
    destructive: true, disabled: busy !== null || isBuilding(l.state),
    disabledReason: isBuilding(l.state) ? 'Wait for the build to finish.' : busy !== null ? 'Wait for the action running now to finish.' : undefined,
    keywords: l.label,
    onClick: () => void confirm({
      title: `Remove ${l.label} and delete its index?`,
      description: <>{cfg.appName} stops searching it, and deletes the index it built in <code>{l.indexFolder}</code> on {where}.
        The files in <code>{l.sourceRoot ?? l.sourceDir}</code> are not touched.</>,
      confirmLabel: 'Remove and delete', destructive: true,
      onConfirm: () => act(l.id, async () => {
        const r = await api.removeUserLibrary(l.id, true)
        await loadUser(); reloadAppConfig()
        toast.success(r.index === 'gone' ? `Removed ${l.label}. Its index was already gone.`
          : r.index === 'kept' ? `Removed ${l.label} and deleted its index. ${l.indexFolder} holds other files, so it stays.`
          : `Removed ${l.label} and deleted its index.`)
      }),
    }),
  })

  if (loadError && !libs) {
    return (
      <>
        {heading && <h1>Libraries</h1>}
        <Callout tone="error" title="The libraries could not be listed" action={<Button size="sm" variant="secondary" onClick={() => void loadLibs()}>Try again</Button>}>
          {loadError}
        </Callout>
      </>
    )
  }

  const standalone = status?.standalone ? status : null
  const rows: Row[] = []
  // On a shared Studio the main library is read only for everyone but its
  // administrators, and so is how the deployment's libraries are indexed.
  const deploymentLocked = libs?.find(l => l.primary)?.readOnlyWhy
    ? 'On a Studio with sign-in, the deployment\'s libraries are indexed as its administrators set them.'
    : undefined
  for (const l of libs ?? []) {
    if (l.primary) {
      const p = standalone?.primary
      const facts: ReactNode[] = []
      const notes: ReactNode[] = []
      const job = ix?.job ?? null
      const indexed = ix?.indexed ?? (p ? p.indexed : l.caps.index)
      let state: Row['state']
      if (job) state = { tone: 'info', text: job.kind === 'delete' ? 'Deleting' : job.kind === 'move' ? 'Moving' : job.kind === 'build' ? 'Indexing' : 'Syncing', pulse: true, facts, notes }
      else if ((p && !p.exists) || l.missing) {
        state = { tone: 'error', text: 'Folder not found', facts, notes }
        if (p?.files !== undefined) facts.push(plural(p.files, 'file'))
        if (l.missing) notes.push(<span data-testid="library-missing">{missingFolderText(l.missing, MAIN_FOLDER_OTHER)} Until then it is not synced, nothing is written in it, and search finds its files as they were.</span>)
      }
      else if (indexed && l.empty) {
        state = { tone: 'warning', text: 'Folder empty', facts, notes }
        if (p?.files !== undefined) facts.push(plural(p.files, 'file'))
        notes.push(<span data-testid="library-empty">{emptyFolderText(l.empty, standalone ? 'Update index' : 'a new build of the index', !!cfg.signIn)}</span>)
      } else if (indexed) {
        // Ready, as every other library that can be searched says.
        state = ix?.incomplete ? { tone: 'warning', text: 'Incomplete', facts, notes } : { tone: 'success', text: 'Ready', facts, notes }
        if (p?.files !== undefined) facts.push(plural(p.files, 'file'))
        if (l.heldFolders?.length) notes.push(<span data-testid="library-held">{heldFoldersText(l.heldFolders, 'Update index', !!cfg.signIn)}</span>)
      } else {
        state = { tone: 'warning', text: 'Not indexed yet', facts, notes }
        if (p?.earlierIndex) notes.push(`An index of this folder from ${p.earlierIndex.builtAt ? new Date(p.earlierIndex.builtAt).toLocaleDateString() : 'before'} is kept; building updates it.`)
      }
      const gufi = standalone?.gufi
      if (gufi && !gufi.found) notes.push(`GUFI was not found in ${gufi.bin}, so the index cannot be built.`)
      // A Studio that signs people in is shared: its deployment builds this
      // index, and removing it here would take search away from everyone.
      if (!standalone) notes.push('On a Studio that signs people in, the deployment builds and deletes this index.')
      if (l.readOnlyWhy) notes.push(l.readOnlyWhy)
      if (l.unreadable) notes.push(searchedInPart(l.unreadable))
      if (ix?.pagesNotRead?.documents) notes.push(<PagesNotReadNote key="pages-not-read" count={ix.pagesNotRead} />)
      const canDelete = !!standalone && !!indexed && !ix?.running
      rows.push({
        key: l.id, name: l.label, kind: l.readOnlyWhy ? 'Main folder, read only for you' : 'Main folder', access: libraryAccess(l),
        details: [
          { label: 'Folder', path: l.sourceRoot ?? undefined },
          { label: 'Index', path: l.indexRoot },
        ],
        state, fullText: l.caps.fullText, meaning: meaningIn(l.caps),
        depth: { value: l.depth ?? 'meaning-documents', reload: loadLibs, applies: 'sync', locked: deploymentLocked },
        actions: (
          <>
            {standalone && <Button variant="secondary" size="sm" disabled={indexing} onClick={() => setChanging(true)}>Change folder</Button>}
            {/* A hosted Studio's deployment builds its index; this page shows it and its log. */}
            <IndexControls part="primary" canDelete={!!standalone} canBuild={!!standalone && !!gufi?.found && !!p?.exists} folder={l.sourceRoot}
              ask={indexed && (l.empty || l.heldFolders?.length) ? build => askRebuild(l.label, 'Update index', l.empty ? null : l.heldFolders?.[0] ?? null, p?.files ?? null, build) : undefined} />
          </>
        ),
        // Delete index, on a computer of its own: never the folder's files.
        more: standalone
          ? [{ label: 'Delete index', description: 'The files in the folder are not touched', destructive: true, disabled: !canDelete,
            disabledReason: !indexed ? 'There is no index to delete.' : 'Wait for indexing to finish, or stop it.', onClick: () => mainControls.setConfirming(true) }]
          : [],
        // The build as it runs; how the last one went, with the log, at the foot.
        detail: job ? <IndexJobView job={job} /> : ix?.scan ? <IndexScanView scan={ix.scan} /> : undefined,
        footer: <><LastBuild status={ix} /><IndexLogButton /></>,
      })
      continue
    }
    if (l.build && l.bucket) {
      const b = l.build
      const k = l.bucket
      const from = bucketWhere(k)
      const facts: ReactNode[] = [k.listedAt && `${k.objects.toLocaleString()} ${k.objects === 1 ? 'object' : 'objects'}, ${bytesText(k.bytes)}, listed ${when(k.listedAt)}`].filter(Boolean)
      const pw = k.location.startsWith('pw://')
      const notes: ReactNode[] = [
        k.listedAt && listingCost(k),
        k.waits && `waits for you: it is listed when you open the Studio signed in to ACTIVATE, as the Studio keeps no sign-in of yours to list it with while you are away`,
        pw && k.route === 'pw' && k.routeWhy && `read through the pw CLI, a run for each folder: ${k.routeWhy}`,
        k.skipped > 0 && `${k.skipped.toLocaleString()} ${k.skipped === 1 ? 'entry' : 'entries'} could not be indexed (a path longer than GUFI holds, a name that is empty, "." or "..", or one with a control character other than a tab)`,
        k.error && !k.waits && `the last listing failed: ${k.error}`,
        b.error && b.error !== k.error && b.error,
        ...textNotes(k.text, k.textPass),
      ].filter(Boolean)
      const busyHere = busy !== null || isBuilding(b.state)
      rows.push({
        key: l.id, name: l.label, kind: pw ? `Index of the ACTIVATE bucket ${from}, from its listing` : `Index of ${from}, from its listing`, access: libraryAccess(l),
        details: [
          { label: 'Listed from', value: pw ? `${k.location}${k.path ? `/${k.path}` : ''}` : from, mono: true },
          { label: 'Index', path: l.indexRoot },
          { label: 'List again', value: (
            <Select<number> aria-label={`How often ${l.label} is listed again`} size="sm" items={BUCKET_EVERY} value={k.every}
              disabled={busy !== null}
              onValueChange={v => void act(l.id, async () => { await api.setBucketEvery(l.id, v); await loadLibs() })} />
          ) },
          { label: 'Read text', value: (
            <Select<'off' | 'on'> aria-label={`Whether the text of ${l.label}'s objects is read`} size="sm" items={TEXT_CHOICES} value={k.text ? 'on' : 'off'}
              disabled={busy !== null}
              onValueChange={v => v === 'on'
                ? askText(l.id, l.label)
                : void act(l.id, async () => { await api.setBucketText(l.id, false); await loadLibs() }, `No more text is read from ${from}; what was read stays searchable.`)} />
          ) },
          pw && (k.csp === 'aws' || k.csp === 'google') && (canBuild || k.endpoint || endpoints.length > 0) ? { label: 'Endpoint', value: (
            <EndpointInput label={l.label} value={k.endpoint ?? ''} listed={canBuild ? undefined : endpoints} disabled={busy !== null}
              onSave={v => act(l.id, async () => { try { await api.setBucketEndpoint(l.id, v) } finally { await loadLibs() } }, v ? `${l.label} is read at ${v} from now on.` : `${l.label} is read at the store's own address again.`)} />
          ) } : null,
        ],
        state: b.state === 'building' ? { tone: 'info', text: 'Listing and indexing', pulse: true, facts, notes }
          : b.state === 'updating' ? { tone: 'info', text: 'Listing again', pulse: true, facts, notes }
          : k.reading ? { tone: 'info', text: 'Reading text', pulse: true, facts, notes }
          : k.waits && !l.caps.index ? { tone: 'info', text: 'Waits for your sign-in', facts, notes }
          : b.state === 'failed' ? { tone: 'error', text: 'Failed', facts, notes }
          : !l.caps.index ? { tone: 'error', text: 'Index not found', facts, notes: [...notes, 'List again makes it.'] }
          : k.waits ? { tone: 'info', text: 'Ready; waits for your sign-in', facts, notes }
          : { tone: 'success', text: 'Ready', ...builtWrong(l), facts, notes },
        fullText: l.caps.fullText, meaning: meaningIn(l.caps),
        actions: (
          <>
            {k.reading && (
              <Button variant="secondary" size="sm" disabled={busy !== null}
                onClick={() => void act(l.id, async () => { await api.stopBucketText(l.id); await loadLibs() }, 'Stopped; the next pass goes on from there.')}>Stop reading</Button>
            )}
            <Button variant="secondary" size="sm" loading={busy === l.id} disabled={busy !== null || isBuilding(b.state) || k.reading}
              onClick={() => void act(l.id, async () => { await api.rebuildLibrary(l.id); await loadLibs() }, `Listing ${from} again.`)}>List again</Button>
          </>
        ),
        more: [removeEntry(l.label, busyHere, true, () => askRemove(l.label,
          <>Its index, which {cfg.appName} keeps in a folder of its own, is deleted. The objects in {from} are not touched.</>,
          true,
          () => act(l.id, async () => { await api.removeLibrary(l.id); await loadLibs(); reloadAppConfig() }, `Removed ${l.label} and its index.`)), l.removeWhy)],
        detail: isBuilding(b.state) || k.reading ? <BuildLine progress={b.progress} /> : undefined,
        footer: <LibraryLogButton id={l.id} label={l.label} />,
      })
      continue
    }
    if (l.build && l.copyOf) {
      const b = l.build
      const c = l.copyOf
      const from = copyWhere(c)
      const facts: ReactNode[] = [counts(b.dirs, b.files), c.checkedAt && `looked for changes ${when(c.checkedAt)}`].filter(Boolean)
      const notes: ReactNode[] = [
        c.changedAt && c.transfer && <>last brought {c.files} {c.files === 1 ? 'file' : 'files'}{c.deleted ? ` and removed ${c.deleted}` : ''} <a href={transferHash(c.transfer)}>{when(c.changedAt)}</a></>,
        c.error && `the last look failed: ${c.error}`,
        c.sourceEmpty && `The folder at ${from} has no files now, so the copy is kept as it was. If it is on a drive that is not connected, connect it, or press Update now to empty the copy.`,
        b.error,
      ].filter(Boolean)
      const looking = c.looking || !!c.running
      const busyHere = busy !== null || isBuilding(b.state) || looking
      rows.push({
        key: l.id, name: l.label, kind: `Copy of ${from}, kept in step with it`, access: libraryAccess(l),
        details: [
          // The folder at the location, as a path like Folder and Index: from the location's top.
          { label: 'Copied from', host: copyFrom(c), path: `/${c.path.replace(/^\/+/, '')}`, what: `folder ${l.label} is copied from`, whole: !!c.which },
          { label: 'Copy', path: l.sourceRoot ?? undefined },
          { label: 'Left out', value: <LibraryLeaveOut id={l.id} label={l.label} disabled={busy !== null} /> },
          { label: 'Look for changes', value: (
            <Select<number> aria-label={`How often ${l.label} looks for changes`} size="sm" items={COPY_EVERY} value={c.every}
              disabled={busy !== null}
              onValueChange={v => void act(l.id, async () => { await api.setCopyEvery(l.id, v); await loadLibs() })} />
          ) },
        ],
        state: b.state === 'building' ? { tone: 'info', text: 'Copying and indexing', pulse: true, facts, notes }
          : b.state === 'updating' || c.running ? { tone: 'info', text: 'Updating', pulse: true, facts, notes }
          : looking ? { tone: 'info', text: 'Looking for changes', pulse: true, facts, notes }
          : { tone: 'success', text: 'Ready', ...builtWrong(l), facts, notes: b.state !== 'failed' && !l.caps.index ? [...notes, 'Rebuild makes it again.'] : notes },
        fullText: l.caps.fullText, meaning: meaningIn(l.caps),
        depth: { value: l.depth ?? UNSTORED_LIBRARY_DEPTH, reload: loadLibs, applies: 'sync', locked: deploymentLocked },
        actions: (
          <>
            <Button variant="secondary" size="sm" disabled={busyHere}
              onClick={() => void rebuildBuilt(l.id, l.label)}>Rebuild</Button>
            <Button variant="secondary" size="sm" loading={busy === l.id} disabled={busyHere}
              onClick={() => void updateCopy(l.id, from)}>Update now</Button>
          </>
        ),
        more: [removeEntry(l.label, busyHere, true, () => askRemove(l.label,
          <>Its copy and its index, which {cfg.appName} keeps in a folder of its own, are deleted. The files at {from} are not touched.</>,
          true,
          () => act(l.id, async () => { await api.removeLibrary(l.id); await loadLibs(); reloadAppConfig() }, `Removed ${l.label}, its copy and its index.`)), l.removeWhy)],
        detail: isBuilding(b.state) ? <BuildLine progress={b.progress} />
          : c.running ? <p className="muted">Bringing changes from {from}. <a href={transferHash(c.running)}>Open the transfer</a></p>
          : looking ? <p className="muted">Looking for changes at {from}.</p>
          : undefined,
        footer: <LibraryLogButton id={l.id} label={l.label} />,
      })
      continue
    }
    if (l.build) {
      const b = l.build
      const facts: ReactNode[] = [counts(b.dirs, b.files), b.builtAt && `indexed ${when(b.builtAt)}`].filter(Boolean)
      // Its folder not there: said once, with what to do, in place of the
      // sync's own line for it.
      const notes: ReactNode[] = [l.missing ? <span data-testid="library-missing">{missingFolderText(l.missing)} Until then it is not synced, and search finds its files as they were.</span> : b.error,
        l.empty && !l.missing && <span data-testid="library-empty">{emptyFolderText(l.empty, 'Rebuild', !!cfg.signIn)}</span>,
        !!l.heldFolders?.length && !l.empty && !l.missing && <span data-testid="library-held">{heldFoldersText(l.heldFolders, 'Rebuild', !!cfg.signIn)}</span>,
        l.unreadable && !l.missing && <span data-testid="library-unreadable">{searchedInPart(l.unreadable)}</span>,
        ...(l.overlap ?? []).map(o => <span key={o.library} data-testid="library-overlap">{o.text}</span>),
        ...buildNotes(l.id, b, loadLibs)].filter(Boolean)
      const busyHere = busy !== null || isBuilding(b.state)
      rows.push({
        key: l.id, name: l.label, kind: 'Index of a folder on this machine, kept in step with it', access: libraryAccess(l),
        details: [
          { label: 'Folder', path: l.sourceRoot ?? undefined },
          l.writeChoice && { label: 'Access', value: <LibraryWriteChoice library={l} onSaved={saved => { setLibs(ls => ls?.map(x => (x.id === saved.id ? saved : x)) ?? ls); reloadAppConfig() }} /> },
          { label: 'Index', path: l.indexRoot },
          { label: 'Left out', value: <LibraryLeaveOut id={l.id} label={l.label} disabled={busy !== null} /> },
        ],
        state: b.state === 'building' ? { tone: 'info', text: 'Building', pulse: true, facts, notes }
          : b.state === 'updating' ? { tone: 'info', text: 'Updating', pulse: true, facts, notes }
          : b.state === 'failed' ? { tone: 'error', text: 'Failed', facts, notes }
          : l.missing ? { tone: 'error', text: 'Folder not found', facts, notes }
          // Nothing at all in its folder: its index kept, and said, not as an error.
          : l.empty && l.caps.index ? { tone: 'warning', text: 'Folder empty', facts, notes }
          // Its index was removed outside the Studio: search names it as left out.
          : !l.caps.index ? { tone: 'error', text: 'Index not found', facts, notes: [...notes, 'Rebuild makes it again.'] }
          : { tone: 'success', text: 'Ready', ...builtWrong(l), facts, notes },
        fullText: l.caps.fullText, meaning: meaningIn(l.caps),
        depth: { value: l.depth ?? UNSTORED_LIBRARY_DEPTH, reload: loadLibs, applies: 'sync', locked: deploymentLocked },
        actions: (
          <Button variant="secondary" size="sm" loading={busy === l.id} disabled={busyHere || !!l.missing}
            onClick={() => {
              const rebuild = () => rebuildBuilt(l.id, l.label)
              if ((l.empty && l.caps.index) || l.heldFolders?.length) askRebuild(l.label, 'Rebuild', l.empty ? null : l.heldFolders?.[0] ?? null, b.files ?? null, rebuild)
              else void rebuild()
            }}>Rebuild</Button>
        ),
        more: [removeEntry(l.label, busyHere, b.managed, () => askRemove(l.label, b.managed
          ? <>Its index, which {cfg.appName} keeps in a folder of its own, is deleted. The files in {l.sourceRoot ? <code>{l.sourceRoot}</code> : 'the folder'} are not touched.</>
          : <>{cfg.appName} stops searching it. Its index stays in <code>{b.indexDir}</code>, and the files in {l.sourceRoot ? <code>{l.sourceRoot}</code> : 'the folder'} are not touched.</>,
          b.managed,
          () => act(l.id, async () => { await api.removeLibrary(l.id); await loadLibs(); reloadAppConfig() },
            b.managed ? `Removed ${l.label} and its index.` : `Removed ${l.label}. Its index stays in ${b.indexDir}.`)), l.removeWhy)],
        detail: isBuilding(b.state) ? <BuildLine progress={b.progress} /> : undefined,
        footer: <LibraryLogButton id={l.id} label={l.label} />,
      })
      continue
    }
    rows.push({
      key: l.id, name: l.label, kind: `GUFI index on this machine, connected as it is${l.pinned ? ', set by the deployment' : ''}`, access: libraryAccess(l),
      details: [
        { label: 'Index', path: l.indexRoot },
        l.sourceRoot ? { label: 'Files', path: l.sourceRoot } : { label: 'Holds', value: holds(l.caps.fullText, meaningIn(l.caps)) },
        throughRow(l.id, l.label, l.readThrough, user.ssh && !l.pinned, loadLibs),
      ],
      state: l.caps.index
        ? { tone: 'success', text: 'Ready', facts: [], notes: l.pinned ? [PINNED_NOTE] : [] }
        : { tone: 'error', text: 'Index not found', facts: [], notes: ['There is no db.db at the index directory.', ...(l.pinned ? [PINNED_NOTE] : [])] },
      fullText: l.caps.fullText, meaning: meaningIn(l.caps),
      actions: null,
      more: l.pinned ? [] : [removeEntry(l.label, busy !== null, false, () => askRemove(l.label, <>{cfg.appName} stops searching it. The index stays where it is, in <code>{l.indexRoot}</code>.</>, false,
        () => act(l.id, async () => { await api.removeLibrary(l.id); await loadLibs(); reloadAppConfig() })), l.removeWhy)],
    })
  }
  for (const l of user.libraries) {
    const caps = capsOf(l.id)
    // Over ssh, its host as it was added; the address ssh reaches is in its
    // icon's title.
    const where = userShown(l)
    const remove = [removeEntry(l.label, busy !== null, false, () => askRemove(l.label, <>{cfg.appName} stops searching it. The index stays where it is{l.indexFolder ? <>, in <code>{l.indexFolder}</code></> : null} on {where}, and so do the files.</>, false,
      () => act(l.id, async () => { await api.removeUserLibrary(l.id); await loadUser(); reloadAppConfig() }, `Removed ${l.label}. Its index stays on ${where}.`))),
    ...(l.indexFolder ? [removeWithIndex(l, where)] : [])]
    // Its folder (My library's) or its index under home on a cloud cluster.
    const cloud = l.transport === 'ssh' ? undefined : clouds[l.site]
    const homeFolder = (!!l.space || (!!l.built && !l.shared)) && underCloudHome(cloud, l.sourceRoot ?? l.sourceDir)
    const homeIndex = underCloudHome(cloud, l.indexFolder ?? l.indexRoot)
    // Its Check is under way, pressed here or on a page since reloaded: what
    // the one before found waits for its answer, and none is started here.
    const asking = checking.includes(l.id)
    const lost = asking ? undefined : gone[l.id]
    const goneState = asking ? { tone: 'info' as const, text: 'Checking', pulse: true } : lost ? { tone: 'warning' as const, text: lostText(lost) } : null
    // Check asks its computer again, as you, and changes nothing; one it
    // could not ask leaves the card saying why, without asking again.
    const check = (on: string) => (
      <Button variant="secondary" size="sm" loading={busy === l.id || asking} disabled={busy !== null || asking}
        onClick={() => void act(l.id, async () => {
          try { await api.checkUserLibrary(l.id) } catch (e) { lookAgain(); throw e }
          await loadUser(); lookAgain()
        }, `Checked ${l.label} on ${on}.`)}>Check</Button>
    )
    const cloudNote = lost ? lost.line : l.moving ? null : (homeFolder || homeIndex) && cloud
      ? `${homeFolder && homeIndex ? 'Its folder and its index are' : homeFolder ? 'Its folder is' : 'Its index is'} under home on ${cloud.cluster}. ${cloudHomeFate(cloud.cluster)}${homeFolder ? '' : ' Rebuild makes the index again from the folder.'} ${attachedStorage(cloud)}`.trim()
      : null
    const access = libraryAccess({ label: l.label, site: where, writable: !!(l.mine || l.space || l.shared?.access === 'write'), sharedFrom: l.shared?.from, access: l.access })
    const machine = userMachineRef(l)
    const contents = counts(l.directories, l.files)
    const sshDetails: Detail[] = [
      ...(l.port ? [{ label: 'Port', value: String(l.port), mono: true }] : []),
      ...(l.sshOptions ? [{ label: 'SSH options', value: l.sshOptions, mono: true }] : []),
    ]
    if (l.built) {
      const host = where
      const facts: ReactNode[] = [contents, l.builtAt && `indexed ${when(l.builtAt)}`].filter(Boolean)
      const others = l.othersWrite && `${l.othersWrite} The Library writes in it as you, and a write cannot be sent outside it.`
      const plan = plans[l.id]
      const move = plan?.index && !isBuilding(l.state) && (
        <span>
          {plan.folder
            ? <>It can be kept in /shared: its files in <code>{plan.folder}</code> and its index in <code>{plan.index}</code>.</>
            : <>Its index can be kept in <code>{plan.index}</code>.</>}{' '}
          {plan.why ?? (
            <Button variant="outline" size="sm" disabled={busy !== null}
              onClick={() => void act(l.id, async () => { await api.moveUserLibrary(l.id); await loadUser(); setAsked(null) }, `Moving ${l.label} to /shared on ${host}.`)}>Move to /shared</Button>
          )}
        </span>
      )
      const going = l.moving && l.indexFolder && (
        <span>
          {l.movingTo
            ? <>Moving its files to <code>{l.movingTo}</code> and its index to <code>{l.indexFolder}</code>. It is searched where it is until the copies are checked, and its files cannot be changed until then.</>
            : <>Moving its index to <code>{l.indexFolder}</code>. It is searched where it is until the copy is checked.</>}
        </span>
      )
      const left = l.oldFolder && !isBuilding(l.state) && (
        <span>
          Its files were copied here. The folder they were in, <code>{l.oldFolder}</code>, still holds them, and can be deleted.{' '}
          <Button variant="ghost" size="sm" disabled={busy !== null} onClick={() => void act(l.id, async () => { await api.forgetOldFolder(l.id); await loadUser() })}>Dismiss</Button>
        </span>
      )
      const notes: ReactNode[] = [l.error, l.readOnlyWhy, others, depthNote(l), ...(l.gaps ?? []), cloudNote, move, going, left].filter(Boolean)
      const choice = asked?.id === l.id && (
        <DepthRebuild l={l} host={host} from={asked.from} busy={busy === l.id} onClose={() => setAsked(null)}
          onRebuild={() => void act(l.id, async () => { await api.refreshUserLibrary(l.id); await loadUser(); setAsked(null) }, `Rebuilding the index on ${host}.`)} />
      )
      rows.push({
        key: l.id, name: l.label, access, machine,
        // Its access and its system are beside its name; this says what it is and whose account reads it.
        kind: l.space ? `${cfg.signIn ? 'My library' : 'Your folder'}, as ${l.space.account}, read and written as you`
          : l.shared ? `Shared by ${l.shared.from}, ${l.shared.access === 'write' ? 'read and written' : 'read'} as you`
          : `Index built there over ${l.transport === 'ssh' ? 'ssh' : 'pw ssh'}${l.mine ? ', read and written as you' : ''}`,
        details: [
          { label: 'Folder', host, path: l.sourceRoot ?? l.sourceDir },
          { label: 'Index', host, path: l.indexRoot ?? l.indexDir ?? '' },
          ...sshDetails,
          throughRow(l.id, l.label, l.readThrough, user.ssh, loadUser),
          threadsRow(l),
        ],
        state: l.state === 'building' ? { tone: 'info', text: 'Building', pulse: true, facts, notes }
          : l.state === 'updating' ? { tone: 'info', text: l.moving ? 'Moving' : 'Updating', pulse: true, facts, notes }
          : goneState ? { ...goneState, facts, notes }
          : l.state === 'failed' ? { tone: 'error', text: 'Failed', facts, notes }
          : l.error ? { tone: 'warning', text: l.error.startsWith('Not moved: ') ? 'Ready; not moved' : 'Ready; the last build failed', facts, notes }
          : l.gaps?.length ? { tone: 'warning', text: 'Ready; some files were not read', facts, notes }
          : { tone: 'success', text: 'Ready', facts, notes },
        fullText: !!l.fullText, meaning: !!l.vectors,
        depth: { value: l.depth ?? UNSTORED_LIBRARY_DEPTH, reload: loadUser, applies: 'rebuild', built: l.builtDepth, building: isBuilding(l.state) },
        actions: (
          <>
            {!isBuilding(l.state) && check(host)}
            <Button variant="secondary" size="sm" loading={busy === l.id} disabled={busy !== null || asking || isBuilding(l.state)}
              onClick={() => void act(l.id, async () => { await api.refreshUserLibrary(l.id); await loadUser(); setAsked(null) }, `Rebuilding the index on ${host}.`)}>Rebuild</Button>
          </>
        ),
        more: remove,
        detail: isBuilding(l.state) || choice
          ? <>{isBuilding(l.state) && <BuildLine progress={l.progress} known={!!l.moving} />}{choice && <div className="lib-build">{choice}</div>}</>
          : undefined,
      })
      continue
    }
    if (l.transport === 'ssh') {
      const dest = where
      const facts: ReactNode[] = [contents, l.counting && COUNTING, l.builtAt && `index written ${when(l.builtAt)}`].filter(Boolean)
      const notes: ReactNode[] = [!asking && l.error, lost?.line].filter(Boolean)
      rows.push({
        key: l.id, name: l.label, kind: 'GUFI index over ssh, connected as it is', access, machine,
        details: [
          { label: 'Index', host: dest, path: l.indexRoot ?? '' },
          l.sourceRoot ? { label: 'Files', host: dest, path: l.sourceRoot } : { label: 'Holds', value: l.counting ? HOLDS_COUNTING : holds(!!caps?.fullText, meaningIn(caps)) },
          ...sshDetails,
          throughRow(l.id, l.label, l.readThrough, user.ssh, loadUser),
          threadsRow(l),
        ],
        state: goneState ? { ...goneState, facts, notes } : l.error ? { tone: 'warning', text: 'Check failed', facts, notes } : { tone: 'success', text: 'Ready', facts, notes },
        fullText: !!caps?.fullText, meaning: meaningIn(caps), counting: !!l.counting,
        actions: (
          <Button variant="secondary" size="sm" loading={busy === l.id || asking} disabled={busy !== null || asking}
            onClick={() => void act(l.id, async () => { await api.refreshUserLibrary(l.id); await loadUser(); lookAgain(l.id) }, `Checked the index on ${dest}.`)}>Check</Button>
        ),
        more: remove,
      })
      continue
    }
    if (l.existing) {
      const facts: ReactNode[] = [contents, l.counting && COUNTING, l.builtAt && `index written ${when(l.builtAt)}`].filter(Boolean)
      const notes: ReactNode[] = [!asking && l.error, cloudNote].filter(Boolean)
      rows.push({
        key: l.id, name: l.label, kind: 'GUFI index over pw ssh, connected as it is', access, machine,
        details: [
          { label: 'Index', host: l.site, path: l.indexRoot ?? '' },
          l.sourceRoot ? { label: 'Files', host: l.site, path: l.sourceRoot } : { label: 'Holds', value: l.counting ? HOLDS_COUNTING : holds(!!caps?.fullText, meaningIn(caps)) },
          throughRow(l.id, l.label, l.readThrough, user.ssh, loadUser),
          threadsRow(l),
        ],
        state: goneState ? { ...goneState, facts, notes } : l.error ? { tone: 'warning', text: 'Check failed', facts, notes } : { tone: 'success', text: 'Ready', facts, notes },
        fullText: !!caps?.fullText, meaning: meaningIn(caps), counting: !!l.counting,
        actions: (
          <Button variant="secondary" size="sm" loading={busy === l.id || asking} disabled={busy !== null || asking}
            onClick={() => void act(l.id, async () => { await api.refreshUserLibrary(l.id); await loadUser(); lookAgain(l.id) }, `Checked the index on ${l.site}.`)}>Check</Button>
        ),
        more: remove,
      })
      continue
    }
    const building = l.state === 'building' || l.state === 'updating'
    const facts: ReactNode[] = [building && l.run ? `run ${l.run.slug}` : null, contents, l.builtAt && `indexed ${when(l.builtAt)}`].filter(Boolean)
    const notes: ReactNode[] = [l.error, cloudNote].filter(Boolean)
    rows.push({
      key: l.id, name: l.label, kind: 'Index built on a cluster by a workflow job, yours alone', access, machine,
      details: [
        l.indexRoot ? { label: 'Index', host: l.site, path: l.indexRoot } : { label: 'Index', value: <span className="muted">being built</span> },
        { label: 'Files', host: l.site, path: l.sourceRoot ?? l.sourceDir },
        throughRow(l.id, l.label, l.readThrough, user.ssh, loadUser),
        threadsRow(l),
      ],
      state: l.state === 'building' ? { tone: 'info', text: 'Building', pulse: true, facts, notes }
        : l.state === 'updating' ? { tone: 'info', text: 'Updating', pulse: true, facts, notes }
        : goneState ? { ...goneState, facts, notes }
        : l.state === 'failed' ? { tone: 'error', text: 'Failed', facts, notes }
        : l.error ? { tone: 'warning', text: 'Ready; the last update failed', facts, notes }
        : { tone: 'success', text: 'Ready', facts, notes },
      fullText: !!caps?.fullText, meaning: meaningIn(caps),
      actions: (
        <>
          {!building && l.indexRoot && check(l.site)}
          <Button variant="secondary" size="sm" loading={busy === l.id} disabled={busy !== null || asking || building}
            onClick={() => void act(l.id, async () => { await api.refreshUserLibrary(l.id); await loadUser(); lookAgain(l.id) }, 'Updating the index on the cluster.')}>Refresh</Button>
        </>
      ),
      more: remove,
    })
  }

  // An index from before GUFI 0.8.0 that reads wrongly says so, whatever kind of row it is.
  const formatNotes = new Map<string, string>([...(libs ?? []).map(l => [l.id, l.formatNote] as const), ...user.libraries.map(l => [l.id, l.formatNote] as const)]
    .filter((e): e is readonly [string, string] => !!e[1]))
  for (const r of rows) {
    const note = formatNotes.get(r.key)
    if (note) r.state.notes.push(note)
    // What its last search was told. Refused, it is not Ready, whatever its
    // last Check said; with a folder left out it is.
    const of = user.libraries.find(l => l.id === r.key)
    const last = of?.lastSearch
    if (!of || !last || checking.includes(of.id)) continue
    r.state.notes.push(`Last search: ${last.reason} (${when(last.at)})`)
    if (lastSearchFailed(of) && r.state.tone === 'success') { r.state.tone = 'warning'; r.state.text = LAST_SEARCH_FAILED }
  }

  const primary = libs?.find(l => l.primary)
  const primaryPath = standalone?.primary?.path ?? primary?.sourceRoot ?? null
  // pw ssh is a choice wherever it is offered; the form says why when it cannot be used yet.
  const options = addOptions(canBuild, user, !!cfg.platform, buckets)

  return (
    <>
      {dialog}
      {heading && <h1>Libraries</h1>}
      <p className="muted view-sub">
        Every library searched here. {cfg.signIn
          ? <>{cfg.kbLabel} is written here, unless its card says it is read only for you. My library and the
            libraries you index on your remote computers are written as your account there, where it may write.</>
          : <>{cfg.kbLabel}, your folder on this computer, is written here, and so is another folder on this computer
            whose card says Read and write. The libraries you index on your remote computers are written as your
            account there, where it may write.</>}
        {' '}The Studio does not change the others itself: {cfg.signIn ? 'folders indexed on this computer, ' : ''}indexes connected as they
        are, buckets, and kept copies.{cfg.signIn ? '' : ' piko can change files in a folder on this computer when you start it there and allow it.'} Transfers can copy files to an index on a remote computer, where your account can write.
      </p>
      {!libs ? <Loader inline size={16} label="Loading…" /> : (
        <div className="lib-cards">
          {rows.map(r => {
            // Its access, as the Library switcher names it.
            const listed = cfg.libraries?.find(x => x.id === r.key)
            // The card's own listing first: the app's config may be older.
            const fresh = libs.find(x => x.id === r.key)
            const access = fresh ? libraryAccess(fresh) : listed ? libraryAccess(listed) : r.access
            const machine = r.machine ?? (listed ? libraryMachine(listed) : null)
            const details = r.details.filter((d): d is Detail => !!d)
            // Its name as the person sees it, renamed in place by the pencil
            // beside it.
            const name = r.name
            const more = r.more
            const main = libs.find(x => x.id === r.key)
            const own = user.libraries.find(x => x.id === r.key)
            const who = (main ?? own)?.access?.who
            return (
              <Card key={r.key} size="fill" padding="none" interactive={false}
                className={['lib-card', focused === r.key ? 'lib-focus' : ''].filter(Boolean).join(' ')}
                render={<section aria-label={name} data-library={r.key} />}>
                <div className="lib-card-head">
                  <div className="lib-card-title">
                    <h2 className="lib-name">{listed ? <InlineLibraryName library={{ ...listed, label: name }} signIn={!!cfg.signIn} onRenamed={() => { void loadLibs(); void loadUser() }} /> : r.name}{listed && <LibraryMark library={listed} machine={false} />}<span className="lib-access"> · <AccessText text={access} machine={machine} /></span></h2>
                    <div className="lib-kind">{r.kind}</div>
                    <div className="lib-state">
                      <StatusBadge variant={r.state.tone} dot={!r.state.pulse} pulse={r.state.pulse} size="sm">{r.state.text}</StatusBadge>
                      {r.state.facts.length > 0 && (
                        <span className="lib-facts">{r.state.facts.map((f, i) => <span key={i}>{i > 0 && ' · '}{f}</span>)}</span>
                      )}
                    </div>
                  </div>
                  <div className="lib-card-actions">
                    {r.actions}
                    {more.length > 0 && (
                      <ActionMenu label={`More actions for ${name}`} align="end" items={more}>
                        <MoreIcon />
                      </ActionMenu>
                    )}
                  </div>
                </div>
                {r.state.notes.length > 0 && (
                  <ul className="lib-notes">{r.state.notes.map((n, i) => <li key={i}>{n}</li>)}</ul>
                )}
                <dl className="lib-fields">
                  {who && (
                    <div className="lib-field lib-field-path lib-field-who">
                      <dt>Access</dt>
                      <dd>
                        <LibraryAccessSection id={r.key} name={name} who={who} files={main?.primary ? mainFiles : undefined}
                          opens={main?.primary && mainFiles ? { running: indexing } : undefined}
                          shares={!!own && own.transport !== 'ssh' && !!(own.space || own.own)}
                          onChanged={() => { void loadLibs(); void loadUser(); reloadAppConfig() }} />
                      </dd>
                    </div>
                  )}
                  {details.map(d => (
                    <div key={d.label} className={d.path !== undefined ? 'lib-field lib-field-path' : 'lib-field'}>
                      <dt>{d.label}</dt>
                      <dd>{d.path !== undefined
                        ? (d.path ? <PathLine host={d.host} machine={machine} path={d.path} whole={d.whole} what={d.what ?? `${d.label.toLowerCase()} path of ${r.name}`} /> : <span className="muted">none</span>)
                        : d.mono ? <code>{d.value}</code> : d.value}</dd>
                    </div>
                  ))}
                  <div className="lib-field">
                    <dt>Depth</dt>
                    <dd>
                      {r.depth
                        ? r.depth.locked
                          ? <div className="lib-depth-locked" title={r.depth.locked}><span>{depthLabel(r.depth.value)}</span><div className="muted">{r.depth.locked}</div></div>
                          : <IndexDepthSelect library={r.name} value={r.depth.value} disabled={busy !== null}
                            onChange={v => {
                              const d = r.depth!
                              // Back at the depth its index has, there is nothing to rebuild.
                              const from = d.built ?? (asked?.id === r.key ? asked.from : d.value)
                              const same = from === v && !d.building
                              void act(r.key, async () => {
                                await api.setLibraryDepth(r.key, v); await d.reload(); reloadAppConfig()
                                if (d.applies === 'rebuild') setAsked(same ? null : { id: r.key, from })
                              }, d.applies === 'sync' ? `${r.name}: ${depthLabel(v)}. It is applied in the background now.`
                                : same ? `${r.name}: ${depthLabel(v)}, the depth its index has.` : undefined)
                            }} />
                        : <AsBuilt fullText={r.fullText} meaning={r.meaning} counting={r.counting} />}
                    </dd>
                  </div>
                </dl>
                {r.detail && <div className="lib-card-detail">{r.detail}</div>}
                {r.footer && <div className="lib-card-foot">{r.footer}</div>}
              </Card>
            )
          })}
        </div>
      )}
      {standalone && <DeleteIndexDialog controls={mainControls} folder={primary?.sourceRoot} />}
      {libs && (
        <p className="muted lib-depth-note">
          Depth is how far an index goes, each stop adding to the one before: Names; Text, the words inside files; Text + OCR,
          text in images and scanned pages; Meaning on documents, search by meaning over documents and images; and Meaning on
          all files, about three times the indexing time of Meaning on documents. For a library {cfg.appName} builds it is a
          choice: one built here applies a new depth in the background at once. One built on a remote computer applies it when
          it is rebuilt, which is offered as the depth changes, and its card says so until then. An index connected as it is
          stays as it was built.
        </p>
      )}

      {!adding && (
        <div className="query-actions lib-add">
          <Button variant="primary" icon={<AddIcon />} onClick={openAdd}>Add a library</Button>
          <Button variant="secondary" onClick={() => setImporting(true)}>Import…</Button>
          {libs && <Button variant="secondary" onClick={() => setExporting(true)}>Export…</Button>}
        </div>
      )}
      <Modal open={importing} onClose={() => setImporting(false)} size="lg" title="Import libraries"
        description={IMPORT_ABOUT}
        footer={<Button variant="secondary" onClick={() => setImporting(false)}>Close</Button>}>
        {importing && <LibraryImport onDone={imported} />}
      </Modal>
      {libs && <LibraryExport open={exporting} onClose={() => setExporting(false)} libraries={libs} userLibraries={user.libraries} />}

      {adding && (
        <section className="lib-add-form" aria-label="Add a library"
          ref={el => { addForm.current = el }}>
          <div className="lib-add-head">
            <div className="tool-group">Add a library</div>
            <IconButton icon={<CloseIcon />} label="Close" size="sm" onClick={() => setAdding(false)} />
          </div>
          <AddLibrary options={options} browse={!!standalone} onImported={imported}
            onAdded={(lib, started, here, count) => added(addedMessage(lib, started, here, count))}
            onStarted={() => added(CLUSTER_STARTED)} />
        </section>
      )}

      {standalone && (
        <Modal open={changing} onClose={() => { if (!restarting) setChanging(false) }} dismissible={!restarting} size="lg"
          title="Change the main folder"
          description={`${cfg.appName} restarts to open the folder you choose. Build its index afterwards from this page.`}
          footer={<Button variant="secondary" disabled={restarting} onClick={() => setChanging(false)}>Close</Button>}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <FolderPicker current={primaryPath} start={standalone.primary?.exists && primaryPath ? primaryPath : '~'}
              disabled={indexing} pollMs={pollMs} onRestarting={setRestarting}
              onChanged={async () => {
                const [s] = await Promise.all([loadStatus(), loadLibs(), loadUser()])
                reloadAppConfig()
                return s?.primary?.path
              }} />
          </div>
        </Modal>
      )}
    </>
  )
}

/** A card's line for the folders its last pass could not read, as Search
 *  says it (SettingsLibrary.unreadable). */
const searchedInPart = (what: string) => `Searched in part: ${what}.`

/** What an index with no files reachable from here can be searched by. */
/** Whether search by meaning reads a library: the Studio's own vectors, or
 *  those in GUFI's external databases. */
function meaningIn(caps?: { vectors: boolean; extVectors?: boolean }): boolean {
  return !!(caps?.vectors || caps?.extVectors)
}

function holds(fullText: boolean, vectors: boolean): string {
  return vectors ? 'Names, metadata, text and meaning' : fullText ? 'Names, metadata and text' : 'Names and metadata'
}

/**
 * A path on one line: cut in the middle where it is too long, so its start
 * and its last folders both show, whole on hover and to a screen reader,
 * with Copy beside it. `host` prefixes host: for a path on another system, whose icon stands
 * before it. `whole` wraps it instead: what a cut would lose tells its place
 * from another.
 */
function PathLine({ host, machine, path, what, whole }: { host?: string; machine?: MachineRef | null; path: string; what: string; whole?: boolean }) {
  const full = host ? `${host}:${path}` : path
  // The tail kept whole: the last two names where they are short, or the last one.
  const parts = full.split('/')
  const keep = parts.length > 2 && parts.slice(-2).join('/').length <= 28 ? 2 : 1
  const tail = parts.length > 1 ? `/${parts.slice(-keep).join('/')}` : ''
  const head = parts.length > 1 ? parts.slice(0, -keep).join('/') : full
  if (whole) {
    return (
      <span className="lib-path">
        {host && machine && <MachineGlyph machine={machine} />}
        <code className="lib-path-whole">{full}</code>
        <CopyButton text={full} label={`the ${what}`} size="xs" quiet={false} />
      </span>
    )
  }
  return (
    <span className="lib-path">
      {host && machine && <MachineGlyph machine={machine} />}
      <code className="lib-path-text" title={full} aria-label={full}>
        <span className="lib-path-head" aria-hidden="true">{head}</span>
        <span className="lib-path-tail" aria-hidden="true">{tail}</span>
      </code>
      <CopyButton text={full} label={`the ${what}`} size="xs" quiet={false} />
    </span>
  )
}

/** Another address an ACTIVATE bucket's store is asked at: typed, and saved
 *  when left, or chosen from the administrator's list (listed). */
function EndpointInput({ label, value, listed, disabled, onSave }: { label: string; value: string; listed?: string[]; disabled: boolean; onSave: (v: string) => Promise<unknown> }) {
  const [typed, setTyped] = useState<string | null>(null)
  if (listed) {
    return <Select<string> aria-label={`Endpoint of ${label}`} size="sm" items={endpointItems(listed, value)} value={value} disabled={disabled} onValueChange={v => { if ((v ?? '') !== value) void onSave(v ?? '') }} />
  }
  const save = () => {
    const v = (typed ?? value).trim()
    setTyped(null)
    if (v !== value) void onSave(v)
  }
  return (
    <Input size="sm" mono spellCheck={false} autoComplete="off" aria-label={`Endpoint of ${label}`} placeholder="the store's own" disabled={disabled}
      value={typed ?? value} onChange={e => setTyped(e.target.value)} onBlur={save}
      onKeyDown={e => { if (e.key === 'Enter') e.currentTarget.blur(); else if (e.key === 'Escape') setTyped(null) }} />
  )
}

/** What an index connected as it is has, in the depth's words. */
function AsBuilt({ fullText, meaning, counting }: { fullText: boolean; meaning: boolean; counting?: boolean }) {
  if (counting) return <span>Being counted</span>
  return <span>{meaning ? 'Text and meaning' : fullText ? 'Text' : 'Names'} <span className="muted">as built</span></span>
}
