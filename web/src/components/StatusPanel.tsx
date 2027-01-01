import { useEffect, useRef, useState, type ReactNode } from 'react'
import { type SignIn, signInBlocks, useSignIns } from '../pwcode/signIn'
import { accountsHref } from '../accounts'
import { Button, DisclosurePanel, IconButton, ProgressBar, StatusDot, type BadgeVariant } from '@parallelworks/ui'
import { statusLook } from '../statusLook'
import { ChevronRightIcon } from '@parallelworks/ui/icons'
import { currentLibrary, userMachine, userMachineRef, userShown, type IndexStatus, type PublicLibrary, type UserLibrary } from '../api'
import { hasActivate, mainWritable, reloadAppConfig, type AppConfig } from '../config'
import { setPanelOpen, usePanel } from '../panelState'
import { modelLabel, syncIndex, useShared, type AiHealth, type KbStats } from '../statusShare'
import { indexSummary, kickIndexStatus, useIndexStatus } from '../indexActivity'
import { aiLabel, modelsReady } from './StatusFooter'
import { openInSideView } from './RunPane'
import { openSessionWindow, showsInStudio, type SessionInfo } from './SessionView'
import { DetailsBody, detailsSummary, useEntryDetails } from './LibraryDetails'
import { plural } from '../plural'
import { readNow, useWatch } from '../live'
import { type LastSearch, onLastSearch } from '../lastSearch'
import { builtWrong, type BuiltHere, LAST_SEARCH_FAILED, lastSearchFailed, lostText, onLibrariesLooked, type LibrariesKnown } from '../libraryState'
import { onLibrariesChanged } from '../libraryWatch'
import { keepMissing } from '../steady'
import type { MachineRef } from '../machines'
import { MachineLabel } from './MachineLabel'
import { libraryMark } from '../libraryLabel'
import { emptyFolderText, MAIN_FOLDER_OTHER, missingFolderText } from './LibraryScope'
import { useShownSessionTokens } from '../pwcode/session/tokenCounts'
import { SessionTokensBody, tokensSummary } from '../pwcode/session/SessionTokens'

/**
 * The status panel at the right of every page: what is running, the
 * libraries and the index, the model (while AI features are on), and the
 * connections (the platform, attached MCP servers, and machines that hold
 * remote libraries, when there are any), each a card
 * whose header line says the one thing worth knowing and opens to the
 * detail. It reads only what is cheap: local routes every 10 seconds while
 * it is open and the tab is visible, the platform's session list once a
 * minute, and the footer's own model and index reads, which it shares
 * rather than repeats. Closed, it asks for nothing.
 */

/** Work delegated to a pw code session, as the Code page lists it. */
export interface TaskRow { id: string; objective: string; state: string }
export interface FleetAgent { id: string; name: string; state: string }
interface DelegatedRow { session: string; objective: string; state: string; finished?: string }
// A delegated session waiting for an approval needs a person, as an agent
// does under input-required; one stopped on an error in the last hour is
// shown failed.
export const delegatedState = (s: DelegatedRow, now = Date.now()) =>
  s.state === 'waiting' ? 'input-required'
    : s.state === 'stopped' && s.finished && now - Date.parse(s.finished) < 3600_000 ? 'failed'
      : s.state
export interface RunRow { slug: string; workflow: string; owner?: string | null; launchedAt: string; state: string; endedAt: string | null }
export interface McpRow { name: string; tools: number; error: string | null; checkedAt?: string | null }

export interface StatusData {
  tasks: TaskRow[] | null
  fleet: FleetAgent[] | null
  runs: RunRow[] | null
  sessions: SessionInfo[] | null
  idx: IndexStatus | null
  userLibs: UserLibrary[] | null
  /** The library list as it is now (/api/libraries): the app config is
   *  read once, so a library whose index was built since showed as not
   *  indexed there. */
  libs: (PublicLibrary & Partial<BuiltHere>)[] | null
  mcp: McpRow[] | null
  /** What the Studio knows of the libraries on other computers, which
   *  asks none of them (/api/user-libraries/known). */
  known: LibrariesKnown | null
}

const EMPTY: StatusData = { tasks: null, fleet: null, runs: null, sessions: null, idx: null, userLibs: null, libs: null, mcp: null, known: null }
const FAST_MS = 10_000
const SLOW_MS = 60_000
/** While a library is not checked yet, what the Studio knows is read this
 *  often, for this long since that was first so of it. The page's socket
 *  tells of a change by itself; a page without one reads. */
const SOON_MS = 2_000
const SOON_FOR_MS = 20_000

// Kept across a close and reopen, so the cards come back drawn and a
// toggle does not refetch the platform's list.
let lastData: StatusData = EMPTY
// Attached servers are checked once a page load; polls read the last state.
let mcpChecked = false
// A deployment with delegation off refuses the fleet route; ask once.
let fleetRefused = false

/** Tests start from nothing. */
// Sessions one read alone left out (steady.ts).
const sessionsMissed = new Set<string>()
export function resetStatusPanelForTests(): void { lastData = EMPTY; mcpChecked = false; fleetRefused = false; sessionsMissed.clear() }

const LIVE_TASK = new Set(['submitted', 'working', 'input-required', 'failed'])
const TERMINAL_RUN = new Set(['completed', 'error', 'failed', 'canceled', 'cancelled', 'skipped'])
const runEnded = (r: RunRow) => !!r.endedAt || TERMINAL_RUN.has(String(r.state).toLowerCase())

function ago(iso: string | null | undefined): string {
  if (!iso) return ''
  const s = Math.max(0, (Date.now() - Date.parse(iso)) / 1000)
  if (s < 90) return `${Math.round(s)}s ago`
  if (s < 5400) return `${Math.round(s / 60)}m ago`
  if (s < 172800) return `${Math.round(s / 3600)}h ago`
  return `${Math.round(s / 86400)}d ago`
}
const go = (hash: string) => { location.hash = hash }

function runTone(state: string): { tone: BadgeVariant; pulse: boolean } {
  const s = String(state).toLowerCase()
  const look = statusLook(s === 'faulted' ? 'error' : s)
  return { tone: look.variant ?? 'muted', pulse: !!look.pulse }
}

/** Opens a run the way the page it is clicked on does: beside the chat on
 *  the chat page, in the Workflows page's side view everywhere else. */
export function openRun(slug: string, view: string): void {
  if (view === 'chat') { window.postMessage({ type: 'ade-side-view', run: slug }, window.location.origin); return }
  if (view !== 'workflows') go('#view=workflows')
  openInSideView({ run: slug })
}

/** A session the Studio can show (relayed, or a platform desktop) opens in
 *  a side view, as on the chat and Workflows pages; one served only under
 *  the platform's address opens in a window of its own. */
export function openSession(s: SessionInfo, view: string): void {
  if (!showsInStudio(s)) { openSessionWindow(s); return }
  if (view === 'chat') { window.postMessage({ type: 'ade-side-view', session: s }, window.location.origin); return }
  if (view !== 'workflows') go('#view=workflows')
  openInSideView({ session: s })
}

// ---- what each card's header line says ----

export interface Summary { text: string; tone: BadgeVariant | null; pulse?: boolean }

export function activitySummary(d: Pick<StatusData, 'tasks' | 'fleet' | 'runs' | 'sessions'>): Summary {
  const tasks = (d.tasks ?? []).filter(t => LIVE_TASK.has(t.state))
  const fleet = d.fleet ?? []
  const waiting = tasks.filter(t => t.state === 'input-required').length + fleet.filter(a => a.state === 'input-required').length
  const running = tasks.filter(t => t.state === 'working' || t.state === 'submitted').length + fleet.filter(a => a.state === 'working').length
    + (d.runs ?? []).filter(r => !runEnded(r)).length
  const sessions = (d.sessions ?? []).length
  // Two parts at most, so the line stays one line: what needs the viewer,
  // then what runs, then the sessions open.
  const parts = [
    waiting ? `${waiting} need${waiting === 1 ? 's' : ''} you` : '',
    running ? `${running} running` : '',
    sessions ? plural(sessions, 'session') : '',
  ].filter(Boolean).slice(0, 2)
  return { text: parts.join(' · ') || 'idle', tone: waiting ? 'warning' : running ? 'info' : null, pulse: !waiting && running > 0 }
}

export interface LibLine { id: string; label: string; kind: string; state: string; tone: BadgeVariant; pulse: boolean; count: string | null; note: string | null
  /** The machine kind says it is on. */
  machine?: MachineRef
  /** What its last pass came to, on a line of its own beside its count: it
   *  is searched as it was. */
  kept?: string }

/** Every library the viewer has: the configured ones, and their own on
 *  their clusters, including any still building or failed. `mainIndexed` is
 *  the main library's index as the index status says now (the footer's
 *  source); the app's config, read when the page loaded, may predate a
 *  build that finished since. */
/** The config's libraries, each with its capabilities, what may be done in
 *  it and whether its folder is there as the live list has them. Which
 *  libraries are listed stays the config's. */
export function freshLibraries(cfg: PublicLibrary[], live: StatusData['libs']): (PublicLibrary & Partial<BuiltHere>)[] {
  if (!live) return cfg
  const byId = new Map(live.map(l => [l.id, l]))
  return cfg.map(l => {
    const n = byId.get(l.id)
    return n ? { ...l, caps: n.caps, writable: n.writable, access: n.access, writeChoice: n.writeChoice, missing: n.missing, empty: n.empty, emptyOther: n.emptyOther, build: n.build, copyOf: n.copyOf, bucket: n.bucket } : l
  })
}

/** A card's words, inside a line. */
const low = (s: string) => s.charAt(0).toLowerCase() + s.slice(1)
const NOT_CHECKED = 'not checked yet'
type Said = Pick<LibLine, 'state' | 'tone' | 'note'>

/** `signIn`: the main library is the one people share; without it, the
 *  main library is the person's own, on this computer. */
export function libraryLines(libs: (PublicLibrary & Partial<BuiltHere>)[], userLibs: UserLibrary[] | null, stats: KbStats | null, mainIndexed?: boolean, signIn = false, known: LibrariesKnown | null = null): LibLine[] {
  const counted = (id: string): number | undefined => {
    const one = stats?.libraries?.find(l => l.id === id)
    if (one) return one.available ? one.files : undefined
    return !stats?.libraries && currentLibrary() === id ? stats?.files : undefined
  }
  // As a library's card has it (LibrariesSection.tsx), for one on another
  // computer that is not being built: what is wrong there comes before its
  // count, which is only what was last counted. Until the Studio has said
  // what it knows (`known`), it is not checked yet.
  const there = (id: string, on: string, last: LastSearch | null | undefined, n: number | null | undefined, well: Said): Said => {
    const lost = known?.gone.find(g => g.id === id)
    if (lost) return { state: low(lostText(lost)), tone: 'warning', note: lost.line }
    if (well.tone !== 'success') return well
    const said = known?.lastSearch && id in known.lastSearch ? known.lastSearch[id] : last
    if (lastSearchFailed({ lastSearch: said })) return { state: low(LAST_SEARCH_FAILED), tone: 'warning', note: said?.reason ?? null }
    if (known && !known.unasked.includes(id)) return well
    return { state: NOT_CHECKED, tone: 'muted', note: `${known ? `Nothing has looked at its index on ${on} since the Studio started.` : `Whether its index is on ${on} is not known yet.`}${n != null ? ` Last counted: ${plural(n, 'file')}.` : ''}` }
  }
  const lines: LibLine[] = []
  for (const l of libs) {
    if (userLibs?.some(u => u.id === l.id)) continue
    const st = stats?.libraries?.find(x => x.id === l.id)
    const n = counted(l.id)
    const indexed = l.primary && mainIndexed !== undefined ? mainIndexed : l.caps.index
    const mark = libraryMark(l, signIn)
    // Its folder on this computer is not there any more: the folder, and
    // what to do, as the card and Details say it.
    if (l.missing) {
      lines.push({ id: l.id, label: l.label, kind: l.missing, state: 'folder not found', tone: 'warning', pulse: false, count: null, note: missingFolderText(l.missing, l.primary ? MAIN_FOLDER_OTHER : undefined) })
      continue
    }
    // One built here whose last pass failed, as its card has it.
    // Until the list of the person's own libraries has come, one on another
    // computer may be theirs.
    const early = !userLibs && l.site && indexed && !l.empty && (!st || st.available) ? there(l.id, l.site, null, n, { state: 'indexed', tone: 'success', note: null }) : null
    const wrong = !l.primary && !(l.empty && indexed) && (!st || st.available) ? builtWrong(l) : null
    lines.push({
      id: l.id, label: l.label,
      // The mark its name carries everywhere else (libraryLabel.tsx).
      kind: l.primary && !signIn ? 'on this computer' : mark ? (mark.kind === 'on' ? `on ${mark.machine.name}` : mark.kind) : l.writable ? 'read and write' : 'read only',
      ...(!l.primary && mark?.kind === 'on' ? { machine: mark.machine } : {}),
      state: st && !st.available ? 'unavailable' : indexed && l.empty ? 'folder empty' : indexed ? 'indexed' : 'not indexed',
      tone: st && !st.available ? 'warning' : indexed && l.empty ? 'warning' : indexed ? 'success' : 'muted', pulse: false,
      count: n != null ? plural(n, 'file') : null,
      note: st && !st.available ? st.error ?? null : indexed && l.empty ? emptyFolderText(l.empty, !l.primary ? 'Rebuild' : signIn ? 'a new build of the index' : 'Update index', signIn) : null,
      ...(wrong && {
        tone: wrong.tone, note: [l.copyOf?.error, l.bucket?.error, l.build?.error].filter(Boolean).join('\n') || null,
        ...(wrong.usable ? { kept: low(wrong.text) } : { state: low(wrong.text) }),
      }),
      ...early,
    })
  }
  for (const u of userLibs ?? []) {
    const n = u.files ?? counted(u.id)
    const pulse = u.state === 'building' || u.state === 'updating'
    const well: Said = u.state !== 'ready' ? { state: u.state, tone: u.state === 'failed' ? 'error' : 'info', note: u.error } : { state: u.state, tone: 'success', note: u.error }
    const is = pulse ? well : there(u.id, userShown(u), u.lastSearch, n, well)
    lines.push({
      id: u.id, label: u.label, kind: `on ${userShown(u)}`, machine: u.transport === 'ssh' ? userMachineRef(u) : { name: userMachine(u) },
      pulse, count: n != null ? plural(n, 'file') : null, ...is,
    })
  }
  return lines
}

export function librariesSummary(lines: LibLine[], idx: IndexStatus | null): Summary {
  const failed = lines.filter(l => l.tone === 'error').length
  // A library whose folder was found empty is searched as it was indexed.
  const empty = lines.filter(l => l.state === 'folder empty').length
  const unavailable = lines.filter(l => l.tone === 'warning' && l.state !== 'folder empty' && !l.kept).length
  const kept = lines.filter(l => l.kept).length
  const building = lines.filter(l => l.pulse).length
  if (failed) return { text: `${failed} failed`, tone: 'error' }
  if (unavailable) return { text: `${unavailable} unavailable`, tone: 'warning' }
  if (empty) return { text: empty === 1 ? '1 folder empty' : `${empty} folders empty`, tone: 'warning' }
  if (kept) return { text: `${kept} not up to date`, tone: 'warning' }
  if (idx?.running) return { text: indexSummary(idx).text.replace(/^Indexing/, 'indexing'), tone: 'info', pulse: true }
  if (idx?.lastError) return { text: 'sync failed', tone: 'error' }
  if (building) return { text: `${building} building`, tone: 'info', pulse: true }
  // No index yet: no sync has made one, whenever the last ran.
  if (idx?.indexed === false && !idx.job) return { text: 'not indexed yet', tone: null }
  if (idx?.lastSweepAt) return { text: `synced ${ago(idx.lastSweepAt)}`, tone: null }
  return { text: plural(lines.length, 'library', 'libraries'), tone: null }
}

export function modelSummary(ai: AiHealth | null, model: string | null, stopped?: boolean): Summary {
  if (!ai) return { text: model ?? '', tone: null }
  if (ai.status === 'ok') return { text: model ?? `${ai.models} models`, tone: 'success' }
  return { text: aiLabel(ai.status, stopped, ai.noKey), tone: ai.status === 'unconfigured' || ai.status === 'off' ? 'muted' : 'warning' }
}

/** What a connection is: the ACTIVATE platform, an attached MCP server, a
 *  machine that holds remote libraries, or pw code's sign-in on a machine. */
export type ConnKind = 'platform' | 'mcp' | 'site' | 'pwcode'
export interface ConnLine { key: string; kind: ConnKind; name: string; meta: string; tone: BadgeVariant; title?: string; onClick?: () => void
  /** A line under the name. */
  sub?: string
  /** The machine it is, for a site. */
  machine?: MachineRef }

export const CONN_GROUPS: { kind: ConnKind; label: string }[] = [
  { kind: 'platform', label: 'ACTIVATE platform' },
  { kind: 'mcp', label: 'Attached MCP servers' },
  { kind: 'site', label: 'Machines with remote libraries' },
  { kind: 'pwcode', label: 'piko sign-in to ACTIVATE' },
]

export function connectionLines(o: {
  platform: boolean; authEnabled: boolean | null; signInStopped?: boolean; ai: AiHealth | null; mcp: McpRow[] | null
  libs: PublicLibrary[]; userLibs: UserLibrary[] | null
  /** pw code's sign-in on each machine the Studio asked (pwcode/signIn.tsx). */
  signIns?: SignIn[] | null
  known?: LibrariesKnown | null
}): ConnLine[] {
  const rows: ConnLine[] = []
  if (o.platform) {
    // Models from an endpoint of the Studio's own: its key never goes to the
    // platform, so platformAccess false is not a refusal, and the ACTIVATE
    // sign-in beside it is not tried here. The row says no more than that.
    rows.push(o.ai?.endpoint
      ? { key: 'platform', kind: 'platform', name: 'Platform', meta: 'not checked', sub: "Signed in to ACTIVATE. The assistant uses this Studio's own endpoint.", tone: 'muted',
          title: "Signed in to ACTIVATE, not checked here. The assistant uses this Studio's own endpoint." }
      : o.ai?.platformAccess === false
        ? { key: 'platform', kind: 'platform', name: 'Platform', meta: 'your key does not reach it', tone: 'warning', onClick: () => go(accountsHref('activate')) }
        : { key: 'platform', kind: 'platform', name: 'Platform', meta: 'connected', tone: 'success' })
  } else if (o.authEnabled) {
    rows.push({ key: 'platform', kind: 'platform', name: 'Platform', meta: o.signInStopped ? 'sign in again to use it' : 'sign in with ACTIVATE to use it', tone: 'warning', onClick: () => go(accountsHref('activate')) })
  }
  for (const m of o.mcp ?? []) {
    const key = `mcp:${m.name}`
    rows.push(m.error
      ? { key, kind: 'mcp', name: m.name, meta: 'not answering', tone: 'warning', title: m.error }
      : m.checkedAt === null
        ? { key, kind: 'mcp', name: m.name, meta: 'not checked yet', tone: 'muted' }
        : { key, kind: 'mcp', name: m.name, meta: `connected, ${plural(m.tools, 'tool')}`, tone: 'success' })
  }
  // The clusters the viewer's libraries live on, as their libraries last
  // found them; the panel does not reach out to check. A library is in both
  // lists, so each is counted once, by id, on the machine the server names
  // (userMachine): a host added as host, user@host or an ssh config alias
  // is one machine, named by those as they were added, with the address ssh
  // reaches in its icon's title.
  const sites = new Map<string, Map<string, string>>()
  const ssh = new Set<string>()
  const where = new Map<string, { site: string; state: string; ssh: boolean; shown?: string }>()
  for (const l of o.libs) if (l.site) where.set(l.id, { site: l.site, state: 'ready', ssh: l.access?.where === 'system' && l.access.via === 'ssh', shown: l.access?.system })
  for (const u of o.userLibs ?? []) where.set(u.id, { site: userMachine(u), state: u.state, ssh: u.transport === 'ssh', shown: userShown(u) })
  const added = new Map<string, Set<string>>()
  for (const [id, w] of where) {
    sites.set(w.site, (sites.get(w.site) ?? new Map()).set(id, w.state))
    if (w.ssh) { ssh.add(w.site); added.set(w.site, (added.get(w.site) ?? new Set()).add(w.shown || w.site)) }
  }
  for (const [site, byId] of sites) {
    const states = [...byId.values()]
    const failed = states.includes('failed')
    const ids = [...byId.keys()]
    const lost = o.known?.gone.find(g => g.unreached && byId.has(g.id))
    const name = [...added.get(site) ?? [site]].join(', ')
    rows.push({
      key: `site:${site}`, kind: 'site', name, machine: ssh.has(site) ? (name === site ? { name, kind: 'ssh' } : { name, kind: 'ssh', hostname: site }) : { name },
      ...(lost ? { meta: low(lostText(lost)), tone: 'warning' as const, title: lost.line }
        : failed ? { meta: 'a library build failed', tone: 'warning' as const }
        : ids.every(id => (o.known ? o.known.unasked.includes(id) : !o.userLibs || o.userLibs.some(u => u.id === id))) ? { meta: NOT_CHECKED, tone: 'muted' as const, title: o.known ? 'Nothing has looked at the libraries there since the Studio started.' : 'What the Studio knows of the libraries there has not come yet.' }
        : { meta: plural(states.length, 'library', 'libraries'), tone: 'success' as const }),
    })
  }
  for (const s of o.signIns ?? []) {
    const key = `pwcode:${s.machineId ?? s.machine}`
    const machine = { name: s.machine }
    if (signInBlocks(s)) rows.push({ key, kind: 'pwcode', name: s.machine, machine, meta: s.state === 'expired' ? 'sign-in expired' : 'not signed in', tone: 'warning', title: s.message })
    else if (s.state === 'signed_in') rows.push({ key, kind: 'pwcode', name: s.machine, machine, meta: s.user ? `signed in as ${s.user}` : 'signed in', tone: 'success' })
    else rows.push({ key, kind: 'pwcode', name: s.machine, machine, meta: 'not known', tone: 'muted', title: s.detail || 'The Studio could not ask pw there whether it is signed in.' })
  }
  return rows
}

export function connectionsSummary(rows: ConnLine[]): Summary {
  const attention = rows.filter(r => r.tone === 'warning' || r.tone === 'error').length
  if (attention) return { text: `${attention} need${attention === 1 ? 's' : ''} attention`, tone: 'warning' }
  // A row not checked (muted) is counted apart, not as connected.
  const connected = rows.filter(r => r.tone === 'success').length
  const unchecked = rows.filter(r => r.tone === 'muted').length
  if (unchecked && !connected) return { text: `${unchecked} not checked`, tone: null }
  return { text: `${connected} connected${unchecked ? `, ${unchecked} not checked` : ''}`, tone: null }
}

// ---- what it reads ----

function useStatusData(agents: boolean, delegated: boolean, runs: boolean, mcp = true, elsewhere = false): [StatusData, (p: Partial<StatusData>) => void] {
  const [data, setData] = useState<StatusData>(lastData)
  const patch = (p: Partial<StatusData>) => setData(d => (lastData = { ...d, ...p }))
  useWatch<{ sessions: DelegatedRow[] }>('/api/delegated', FAST_MS, delegated, d => patch({ tasks: (d.sessions ?? []).map(s => ({ id: s.session, objective: s.objective, state: delegatedState(s) })) }))
  const [refused, setRefused] = useState(fleetRefused)
  useWatch<{ agents: FleetAgent[] }>('/api/fleet', FAST_MS, agents && !refused, d => patch({ fleet: d.agents ?? [] }), e => {
    if (e.status === 403) { fleetRefused = true; setRefused(true); patch({ fleet: [] }) }
  })
  useWatch<{ runs: RunRow[] }>('/api/runs', FAST_MS, runs, d => patch({ runs: d.runs ?? [] }))
  // Checked once, then the last state is read.
  const [checked, setChecked] = useState(mcpChecked)
  useEffect(() => {
    if (!mcp || mcpChecked) return
    mcpChecked = true
    readNow<{ servers: McpRow[] }>('/api/settings/mcp-servers').then(d => patch({ mcp: d.servers ?? [] })).catch(() => {}).finally(() => setChecked(true))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mcp])
  useWatch<{ servers: McpRow[] }>('/api/settings/mcp-servers?cached=1', FAST_MS, mcp && checked, d => patch({ mcp: d.servers ?? [] }))
  // A platform request and a cluster check behind the viewer's own
  // libraries, so once a minute, the footer's pace. A refusal leaves the
  // list as it was. A session one read alone leaves out stays a read
  // longer: the platform flaps (steady.ts).
  useWatch<{ sessions: SessionInfo[] }>('/api/sessions', SLOW_MS, runs,
    d => patch({ sessions: keepMissing(lastData.sessions, (d.sessions ?? []).filter(s => s.status === 'running'), s => s.name, sessionsMissed) }),
    () => patch({ sessions: lastData.sessions ?? [] }), true)
  useWatch<{ libraries: UserLibrary[] }>('/api/user-libraries', SLOW_MS, true, d => patch({ userLibs: d.libraries ?? [] }), undefined, true)
  useWatch<{ libraries: PublicLibrary[] }>('/api/libraries', SLOW_MS, true, d => patch({ libs: d.libraries ?? [] }), undefined, true)
  // What the cards in Settings would say of the libraries on other
  // computers, as far as the Studio knows it: no computer is asked. Read
  // again once a card, a search or a build has told something new. Asked
  // beside the list of them, not after it, where the page's own list has
  // one on another computer.
  const remote = data.userLibs ? data.userLibs.length > 0 : elsewhere
  const waits = data.known ? data.known.unasked.join() : ''
  const [soon, setSoon] = useState(false)
  useEffect(() => {
    if (!remote || !waits) return
    setSoon(true)
    const t = setTimeout(() => setSoon(false), SOON_FOR_MS)
    return () => { clearTimeout(t); setSoon(false) }
  }, [remote, waits])
  const anyRemote = useRef(remote)
  anyRemote.current = remote
  useWatch<LibrariesKnown>('/api/user-libraries/known', soon ? SOON_MS : FAST_MS, remote, d => patch({ known: { gone: d.gone ?? [], unasked: d.unasked ?? [], lastSearch: d.lastSearch } }))
  useEffect(() => {
    // Also before the list of them has come, which asks more than this does.
    const look = () => { if (anyRemote.current) readNow('/api/user-libraries/known').catch(() => {}) }
    const stop = [
      onLibrariesLooked(look),
      onLastSearch(last => {
        if (lastData.userLibs?.some(l => l.id in last)) patch({ userLibs: lastData.userLibs.map(l => (l.id in last ? { ...l, lastSearch: last[l.id] } : l)) })
        if (lastData.known?.lastSearch) patch({ known: { ...lastData.known, lastSearch: { ...lastData.known.lastSearch, ...last } } })
        look()
      }),
      onLibrariesChanged(() => { for (const p of ['/api/user-libraries', '/api/libraries']) readNow(p).catch(() => {}); look() }),
    ]
    return () => { for (const off of stop) off() }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  // The Fleet page changed an agent (retired, paused, woken): read the
  // fleet now rather than at the next reading (FleetPage's FLEET_CHANGED).
  useEffect(() => {
    if (!agents || refused) return
    const onFleet = () => { readNow('/api/fleet').catch(() => {}) }
    window.addEventListener('ade:fleet-changed', onFleet)
    return () => window.removeEventListener('ade:fleet-changed', onFleet)
  }, [agents, refused])
  return [data, patch]
}

// ---- the parts ----

const CARDS_KEY = 'ade-status-cards'
const CARD_DEFAULTS: Record<string, boolean> = { activity: true, details: true, tokens: true }
function readCards(): Record<string, boolean> {
  try { return JSON.parse(localStorage.getItem(CARDS_KEY) ?? '{}') as Record<string, boolean> } catch { return {} }
}

function Card({ id, title, summary, children }: { id: string; title: string; summary: Summary; children: ReactNode }) {
  const [open, setOpen] = useState(() => readCards()[id] ?? CARD_DEFAULTS[id] ?? false)
  const toggle = () => {
    const next = !open
    setOpen(next)
    try { localStorage.setItem(CARDS_KEY, JSON.stringify({ ...readCards(), [id]: next })) } catch { /* not remembered */ }
  }
  const panelId = `status-card-${id}`
  return (
    <section className="status-card" data-card={id}>
      <button type="button" className="status-card-head" aria-expanded={open} aria-controls={panelId} onClick={toggle}>
        <span className="status-card-title">{title}</span>
        <ChevronRightIcon aria-hidden="true" size={14} className={`status-card-chev${open ? ' open' : ''}`} />
        <span className="status-card-summary">
          {summary.tone && <StatusDot variant={summary.tone} pulse={summary.pulse} size={6} />}
          <span className="status-card-summary-text">{summary.text}</span>
        </span>
      </button>
      <DisclosurePanel open={open} id={panelId}><div className="status-card-inner">{children}</div></DisclosurePanel>
    </section>
  )
}

function Row({ tone, pulse, name, sub, subWraps, more, meta, title, onClick }: {
  tone: BadgeVariant; pulse?: boolean; name: ReactNode; sub?: ReactNode; meta?: ReactNode; title?: string; onClick?: () => void
  /** The line under the name wraps, where all of it is to be read. */
  subWraps?: boolean
  /** One more line, under that one. */
  more?: string
}) {
  const inner = (
    <>
      <StatusDot variant={tone} pulse={pulse} size={7} className="status-row-dot" />
      {sub
        ? <span className="status-row-text"><span className="status-row-name">{name}</span><span className={`status-row-sub${subWraps ? ' wraps' : ''}`}>{sub}</span>{more && <span className="status-row-sub wraps">{more}</span>}</span>
        : <span className="status-row-name">{name}</span>}
      {meta && <span className="status-row-meta">{meta}</span>}
    </>
  )
  return onClick
    ? <button type="button" className="status-row" title={title} onClick={onClick}>{inner}</button>
    : <div className="status-row" title={title}>{inner}</div>
}

const Group = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="status-group"><div className="status-group-label">{label}</div>{children}</div>
)

const PANEL_ICON = (
  <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.5"><rect x="1.75" y="2.25" width="12.5" height="11.5" rx="2"/><path d="M10 2.5v11"/></svg>
)

/** Shows or hides the panel. Pages put it at their top right; while the
 *  panel shows, its own copy sits at the panel's top instead. */
export function PanelToggle({ inPanel = false, className }: { inPanel?: boolean; className?: string }) {
  const p = usePanel()
  if (!p.offered || (!inPanel && p.visible)) return null
  return (
    <IconButton
      className={`panel-toggle${className ? ` ${className}` : ''}`}
      label={inPanel ? 'Hide the status panel' : 'Show the status panel'}
      pressed={inPanel}
      onClick={() => setPanelOpen(!inPanel)}
      icon={PANEL_ICON}
    />
  )
}

/** The model the chat last chose, from the chat package's own record, for
 *  when the chat has not mounted to say. */
function rememberedModel(): string | null {
  try { const v = JSON.parse(localStorage.getItem('aiChat.model') ?? 'null'); return typeof v === 'string' ? modelLabel({ id: v }) : null } catch { return null }
}

export function StatusPanel({ view, cfg }: { view: string; cfg: AppConfig }) {
  const p = usePanel()
  if (!p.visible) return null
  // The cards wait for the configuration, which says which sections exist.
  return (
    <aside className="status-panel" aria-label="Status">
      <div className="status-panel-head">
        <span className="status-panel-title">Status</span>
        <PanelToggle inPanel />
      </div>
      {cfg.loaded && <PanelCards view={view} cfg={cfg} />}
    </aside>
  )
}

function PanelCards({ view, cfg }: { view: string; cfg: AppConfig }) {
  const shown = (id: string) => !cfg.sections || cfg.sections.includes(id)
  // With AI features off there are no agents to show, and attached MCP
  // servers serve only the assistant, so neither is asked about.
  const ai = cfg.aiEnabled !== false
  const agentsOn = ai && shown('agents')
  const runsOn = !!cfg.platform && shown('workflows')
  // Delegated work opens on the Code page, for people with ACTIVATE.
  const tasksOn = agentsOn && hasActivate(cfg)
  const [data] = useStatusData(agentsOn, tasksOn, runsOn, ai, !!cfg.libraries?.some(l => l.site))
  const shared = useShared()
  // On the Library page, what is selected in its tree (LibraryDetails.tsx).
  const details = useEntryDetails(view === 'library')
  // In a pw code chat or session, what it has spent (pwcode/session/tokenCounts.ts).
  const tokens = useShownSessionTokens(view)
  const [syncing, setSyncing] = useState(false)
  const sync = async () => {
    setSyncing(true)
    kickIndexStatus()
    await syncIndex()
    kickIndexStatus()
    setSyncing(false)
  }

  // Activity: what is running, then the latest runs, then open sessions.
  const tasks = tasksOn ? (data.tasks ?? []).filter(t => LIVE_TASK.has(t.state)) : []
  const fleet = agentsOn ? (data.fleet ?? []).filter(a => a.state !== 'retired') : []
  const me = [cfg.user.username, cfg.user.id]
  const myRuns = runsOn ? (data.runs ?? []).filter(r => !r.owner || me.includes(r.owner)) : []
  const byNewest = (a: RunRow, b: RunRow) => (a.launchedAt < b.launchedAt ? 1 : -1)
  const running = myRuns.filter(r => !runEnded(r)).sort(byNewest)
  const runs = [...running.slice(0, 6), ...myRuns.filter(runEnded).sort(byNewest).slice(0, 3)]
  const sessions = runsOn ? data.sessions ?? [] : []
  const hasActivity = tasks.length + fleet.length + runs.length + sessions.length > 0

  // The index status the footer and the pages show, read once for all.
  const idx = useIndexStatus()
  const libs = libraryLines(freshLibraries(cfg.libraries ?? [], data.libs), data.userLibs, shared.stats, idx?.indexed, !!cfg.signIn, data.known)
  // A library indexed since the page loaded joins the switcher, Search and
  // Query as well: they read the app config.
  const newlyIndexed = (cfg.libraries ?? []).filter(l => !l.caps.index && data.libs?.some(n => n.id === l.id && n.caps.index)).map(l => l.id).join(',')
  useEffect(() => { if (newlyIndexed) reloadAppConfig() }, [newlyIndexed])
  const model = shared.model ?? rememberedModel()
  const signIns = useSignIns(ai && !!cfg.platform && !!shared.authEnabled)
  const conns = connectionLines({ platform: !!cfg.platform, authEnabled: shared.authEnabled, signInStopped: cfg.signInStopped, ai: shared.ai, mcp: ai ? data.mcp : null, libs: cfg.libraries ?? [], userLibs: data.userLibs, signIns, known: data.known })
  const ix = indexSummary(idx)
  // No index yet, and none being built: no sync is offered, since it has
  // nothing to bring up to date.
  const unbuilt = idx?.indexed === false && !idx.running && !idx.job

  return (
    <div className="status-panel-cards">
      {view === 'library' && (
        <Card id="details" title="Details" summary={{ text: detailsSummary(details), tone: null }}>
          <DetailsBody state={details} />
        </Card>
      )}
      {tokens && (
        <Card id="tokens" title="Tokens" summary={{ text: tokensSummary(tokens), tone: null }}>
          <SessionTokensBody tokens={tokens} />
        </Card>
      )}
      {hasActivity && (
        <Card id="activity" title="Activity" summary={activitySummary({ tasks, fleet, runs: myRuns, sessions })}>
          {(tasks.length > 0 || fleet.length > 0) && (
            <Group label="Agents">
              {tasks.map(t => (
                <Row key={t.id} tone={t.state === 'input-required' ? 'warning' : t.state === 'failed' ? 'error' : 'info'}
                  pulse={t.state === 'working' || t.state === 'submitted'}
                  name={t.objective} meta={t.state === 'input-required' ? 'needs you' : t.state === 'failed' ? 'failed' : t.state === 'submitted' ? 'starting' : 'working'}
                  title={t.objective} onClick={() => go(`#view=code?session=${encodeURIComponent(t.id)}`)} />
              ))}
              {fleet.map(a => (
                <Row key={a.id} tone={a.state === 'working' ? 'info' : a.state === 'input-required' ? 'warning' : 'muted'}
                  pulse={a.state === 'working'} name={a.name} meta={a.state === 'input-required' ? 'needs you' : a.state}
                  onClick={() => go(`#view=agents:fleet?agent=${encodeURIComponent(a.id)}`)} />
              ))}
            </Group>
          )}
          {runs.length > 0 && (
            <Group label="Runs">
              {runs.map(r => {
                const { tone, pulse } = runTone(r.state)
                return (
                  <Row key={r.slug} tone={tone} pulse={pulse} name={r.workflow} title={r.slug}
                    meta={runEnded(r) ? `${r.state} ${ago(r.endedAt ?? r.launchedAt)}` : r.state}
                    onClick={() => openRun(r.slug, view)} />
                )
              })}
            </Group>
          )}
          {sessions.length > 0 && (
            <Group label="Sessions">
              {sessions.slice(0, 6).map(s => (
                <Row key={`${s.user}/${s.name}`} tone="info" name={s.name} meta={s.type}
                  title={showsInStudio(s) ? 'Open it in the side view' : 'Open it in a window of its own'} onClick={() => openSession(s, view)} />
              ))}
              {sessions.length > 6 && (
                <button type="button" className="status-more" onClick={() => go('#view=workflows')}>{sessions.length - 6} more on the Workflows page</button>
              )}
            </Group>
          )}
        </Card>
      )}
      {libs.length > 0 && (
        <Card id="libraries" title="Libraries" summary={librariesSummary(libs, idx)}>
          {libs.map(l => (
            <Row key={l.id} tone={l.tone} pulse={l.pulse} name={l.label} sub={l.machine ? <>on <MachineLabel machine={l.machine} breaks /></> : l.kind} more={l.kept} title={l.note ?? undefined}
              meta={(l.state === 'indexed' || l.state === 'ready') && l.count ? l.count : l.state} />
          ))}
          <div className="status-sync">
            <StatusDot size={7} className="status-row-dot"
              variant={idx?.lastError ? 'warning' : idx?.running || syncing ? 'info' : idx?.lastSweepAt && !unbuilt ? 'success' : 'muted'} pulse={!!idx?.running || syncing} />
            <span className="status-row-name" title={idx?.lastError ?? undefined}>
              {ix.running ? ix.text : syncing ? 'Syncing now' : idx?.lastError ? `Sync failed: ${idx.lastError}` : unbuilt ? 'Not indexed yet' : idx?.lastSweepAt ? `Synced ${ago(idx.lastSweepAt)}` : 'Not synced yet'}
            </span>
            {mainWritable(cfg) && !unbuilt && <Button variant="ghost" size="xs" onClick={() => void sync()} disabled={syncing || !!idx?.running}>Sync now</Button>}
          </div>
          {ix.running && <ProgressBar aria-label={ix.text} size="sm" value={ix.percent} max={100} showValue="none" />}
          <button type="button" className="status-link" onClick={() => go('#view=settings:libraries')}>Library settings</button>
        </Card>
      )}
      {cfg.aiEnabled !== false && (shared.ai || model) && (
        <Card id="model" title="Model" summary={modelSummary(shared.ai, model, cfg.signInStopped)}>
          {model && <Row tone={shared.ai?.status === 'ok' ? 'success' : 'muted'} name={model} sub={shared.modelSub ?? undefined} meta={shared.modelProvider ?? 'selected'} title={shared.modelTitle ?? model} />}
          {shared.ai && (
            <Row tone={shared.ai.status === 'ok' ? 'success' : shared.ai.status === 'unconfigured' || shared.ai.status === 'off' ? 'muted' : 'warning'}
              name={shared.ai.status === 'ok' ? modelsReady(shared.ai.models) : aiLabel(shared.ai.status, cfg.signInStopped, shared.ai.noKey)}
              sub={shared.ai.status === 'ok' ? undefined : shared.ai.message ?? undefined}
              title={shared.ai.gatewayHost ? `Through ${shared.ai.gatewayHost}` : undefined} />
          )}
          {shared.ai?.lastCallFailure && (
            <Row tone="warning" name={`Last call failed ${ago(shared.ai.lastCallFailure.at)}`} title={shared.ai.lastCallFailure.message} />
          )}
          {shared.authEnabled && <button type="button" className="status-link" onClick={() => go('#view=settings:access')}>Model access</button>}
        </Card>
      )}
      {conns.length > 0 && (
        <Card id="connections" title="Connections" summary={connectionsSummary(conns)}>
          <p className="status-card-note">What this Studio connects to beyond its own folder and index.</p>
          {CONN_GROUPS.map(g => {
            const rows = conns.filter(c => c.kind === g.kind)
            return rows.length > 0 && (
              <Group key={g.kind} label={g.label}>
                {rows.map(c => <Row key={c.key} tone={c.tone} name={c.machine ? <MachineLabel machine={c.machine} breaks /> : c.name} sub={c.sub} subWraps meta={c.meta} title={c.title} onClick={c.onClick} />)}
              </Group>
            )
          })}
          {conns.some(c => c.kind === 'mcp') && (
            <button type="button" className="status-link" onClick={() => go('#view=settings:rag')}>MCP server settings</button>
          )}
        </Card>
      )}
    </div>
  )
}
