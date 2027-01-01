import { useEffect, useSyncExternalStore } from 'react'
import type { PwCodeMachine, PwCodeSession } from '@parallelworks/piko'
import type { TransferSummary } from './transferApi'
import { waitsOnYou } from './code/waiting'
import { watch, type Watch } from './live'

/**
 * What needs the person across the Studio, in one place: the menu's marks,
 * the chat list's marks and the Notices page all read this, and it carries
 * the Code page's listing, so they cannot disagree.
 *
 * It is followed at 30 seconds while the tab shows (live.ts), and read at
 * once when something in the page says it changed: a reply ended, pw code
 * asked or was answered, the Code page's own listing shows another session
 * waiting, or another tab of this browser said so. While a chat is open in
 * front of the person, a reply in it is said to be seen as it shows up.
 */

export interface Notice {
  id: string
  /** unread: a file the Studio keeps that it could not read, for an
   *  administrator with the file, why and what to do. */
  kind: 'chat' | 'code' | 'fleet' | 'delegated' | 'transfer' | 'library' | 'share' | 'unread'
  what: 'waiting' | 'reply' | 'note' | 'finished' | 'failed' | 'shared'
  title: string
  text: string
  at: string
  /** Where it opens; "" for one that opens nowhere (a file the Studio
   *  could not read, other than the settings file). */
  href: string
  conversation?: string
  session?: string
  /** The folder someone shared with them, for one of kind share. */
  share?: NoticeShare
  /** The menu entries that count it. */
  nav: string[]
}

/** A folder shared with the person, or with a group they are in. */
export interface NoticeShare {
  id: string
  /** The account it is from. */
  from: string
  label: string
  folder: string
  /** The machine it is on, as its libraries name it, and that machine's name. */
  site: string
  system: string
  group?: string
  access: 'read' | 'write'
}

/** The state of one of the person's chats, for its row in the list. */
export interface ChatNotice {
  session?: string
  /** That session's machine, as the chat knows it. */
  machine?: string
  machineName?: string
  /** The session is on the Studio's own computer. */
  local?: boolean
  /** Its session where the listing does not have it. */
  row?: PwCodeSession
  working?: boolean
  waiting?: boolean
  unread?: 'reply' | 'note'
  /** Its title, where it is working or has something new. */
  title?: string
}

/** A standing agent in a wake-up now. */
export interface WorkingAgent {
  id: string
  name: string
}

export interface Notices {
  items: Notice[]
  chats: Record<string, ChatNotice>
  /** The Code page's listing could be read. */
  listed: boolean
  machines: PwCodeMachine[]
  sessions: PwCodeSession[]
  /** The Transfers entry's summary, as of the last read. */
  transfers?: TransferSummary
  /** Whether a folder is shared with them is being asked now. */
  looking?: boolean
  /** The standing agents in a wake-up now. */
  agents?: WorkingAgent[]
  /** Read at least once. */
  loaded: boolean
}

const NONE: Notices = { items: [], chats: {}, listed: false, machines: [], sessions: [], loaded: false }
/** How often the notices are followed while the tab shows. */
export const NOTICES_EVERY_MS = 30_000
/** How long after something happens its read goes, so several in a row are
 *  one request, and the server has stored what happened. */
export const NOTICES_SOON_MS = 400
/** How soon it is read again while a person's machines are asked. */
export const NOTICES_LOOKING_MS = 4_000
/** A reading that comes this soon after the page's own may be from before it. */
const SETTLE_MS = 3_000
const CHANNEL = 'studio-notices'

let state = NONE
let shown = NONE
const listeners = new Set<() => void>()
let enabled = false
/** The chat open on the page, and whether the Transfers page is. */
let front: string | null = null
let onTransfers = false
/** Replies being written in this page, which it knows before a read. */
const writing = new Set<string>()
/** Replies that ended in this page, with the last read begun before the
 *  end: what that read said of them working is older news. */
const endedHere = new Map<string, number>()
let following: Watch | null = null
let soon: ReturnType<typeof setTimeout> | null = null
let soonAt = 0
let soonTell = false
let reads = 0
/** Requests of the page's own under way, and when the last one ended. */
let sending = 0
let sentAt = 0
let channel: BroadcastChannel | null = null
/** Chats the person left since the last read, to say seen with the next. */
let left: string[] = []

const visible = () => document.visibilityState === 'visible'

/** The chat in front of the person: open, on the page, in a tab that shows. */
const inFront = () => (visible() ? front : null)

/** The notices as the page shows them: without those of the chat in front
 *  of the person, which they are dealing with, nor a failed transfer's
 *  while the Transfers page shows it. */
function compute(): Notices {
  const here = inFront()
  const items = state.items.filter(i => !(here && i.conversation === here) && !(onTransfers && i.kind === 'transfer'))
  let chats = state.chats
  if (writing.size || endedHere.size || (here && chats[here]?.unread)) {
    chats = { ...chats }
    for (const id of endedHere.keys()) if (chats[id]?.working) chats[id] = { ...chats[id], working: false }
    for (const id of writing) chats[id] = { ...chats[id], working: true, unread: undefined }
    if (here && chats[here]?.unread) chats[here] = { ...chats[here], unread: undefined }
  }
  return { ...state, items, chats }
}

function changed() {
  shown = compute()
  for (const f of listeners) f()
}

function take(d: Partial<Notices> | null) {
  if (!d || !Array.isArray(d.items)) return
  state = { items: d.items, chats: d.chats ?? {}, listed: !!d.listed, machines: d.machines ?? [], sessions: d.sessions ?? [], transfers: d.transfers, agents: d.agents ?? [], loaded: true }
  changed()
  if (d.looking) refreshNotices({ tell: false, after: NOTICES_LOOKING_MS })
}

async function send(path: string, body?: unknown, keepalive = false): Promise<void> {
  const n = ++reads
  sending++
  try {
    const res = await fetch(path, body === undefined ? undefined : {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), keepalive,
    })
    const d = res.ok ? await res.json() as Partial<Notices> : null
    // A slower answer to an earlier request is older news.
    if (n === reads) {
      if (d) {
        for (const [id, before] of endedHere) if (before < n) endedHere.delete(id)
        take(d)
      }
      else if (state.loaded && state.listed) { state = { ...state, listed: false }; changed() }
    }
  } catch { /* the next read tries again */ } finally { sending--; sentAt = Date.now() }
}

/** What is followed, as it is read. */
function follow(d: Partial<Notices>): void {
  // The page's own requests mark things seen: what was read before that is
  // older news, and it is read again.
  if (sending || Date.now() - sentAt < SETTLE_MS) { if (!soon) refreshNotices({ tell: false, after: SETTLE_MS }); return }
  take(d)
  const here = inFront()
  if (here && d.chats?.[here]?.unread) void read()
}

/** Reads the notices now. The chat in front, and those just left, are seen. */
function read(): Promise<void> {
  if (soon) { clearTimeout(soon); soon = null }
  const tell = soonTell
  soonTell = false
  const seen = [...new Set([...left, ...(inFront() ? [front!] : [])])]
  left = []
  const done = seen.length ? send('/api/notices/seen', { conversations: seen }) : send('/api/notices')
  if (tell) void done.then(tellTabs)
  return done
}

/** Tells this browser's other tabs that something changed. */
function tellTabs() {
  try { channel?.postMessage('changed') } catch { /* closed */ }
}

/** Reads shortly, once for several calls, and tells the other tabs. */
export function refreshNotices({ tell = true, after = NOTICES_SOON_MS }: { tell?: boolean; after?: number } = {}): void {
  if (!enabled) return
  soonTell ||= tell
  // Several in a row are one read, after the last of them.
  const at = Date.now() + after
  if (soon && at <= soonAt) return
  if (soon) clearTimeout(soon)
  soonAt = at
  soon = setTimeout(() => {
    soon = null
    if (visible() || left.length) void read()
    // A hidden tab reads when it shows again; the others may read now.
    else if (soonTell) { soonTell = false; tellTabs() }
  }, after)
}

/** The chat Assistant shows, or null for none or another page. */
export function setFrontChat(id: string | null): void {
  if (front === id) return
  if (front && enabled && visible()) left.push(front)
  front = id
  changed()
  if (enabled && (left.length || id)) refreshNotices({ after: 50 })
}

/** Whether the Transfers page shows: its failures are seen there. */
export function setTransfersShown(on: boolean): void {
  if (onTransfers === on) return
  onTransfers = on
  changed()
}

/** A reply in a chat is being written, or ended. The menu marks it at once;
 *  a read soon after brings its title, or its new reply once it ends, and
 *  tells the other tabs. */
export function setReplying(conversationId: string, on: boolean): void {
  if (writing.has(conversationId) === on) return
  if (on) { writing.add(conversationId); endedHere.delete(conversationId) } else { writing.delete(conversationId); endedHere.set(conversationId, reads) }
  changed()
  refreshNotices()
}

const waitKey = (sessions: readonly PwCodeSession[]) => sessions
  .filter(waitsOnYou)
  .map(s => `${s.id}:${((s as { approvals?: { id: string }[] | null }).approvals ?? []).map(a => a.id).sort().join()}`).sort().join(' ')

/** The Code page's own listing, which it reads more often: what it shows
 *  waiting is what the menu shows. */
export function publishListing(d: { machines?: PwCodeMachine[] | null; sessions?: PwCodeSession[] | null } | undefined): void {
  if (!enabled || !d?.sessions) return
  const other = state.loaded && waitKey(d.sessions) !== waitKey(state.sessions)
  state = { ...state, machines: d.machines ?? [], sessions: d.sessions, listed: true }
  changed()
  if (other) refreshNotices({ tell: false })
}

/** A pw code session was opened: the end of delegated work there is seen. */
export function sessionSeen(session: string): void {
  if (state.items.some(i => i.session === session && i.what !== 'waiting' && i.kind === 'delegated')) void send('/api/notices/seen', { conversations: [], session }).then(tellTabs)
}

/** Takes notices off the list until something else happens there. */
export function dismissNotices(ids: string[]): Promise<void> {
  state = { ...state, items: state.items.filter(i => !ids.includes(i.id)) }
  changed()
  return send('/api/notices/dismiss', { ids }).then(tellTabs)
}

function onVisibility() {
  if (!visible()) {
    // What the open chat showed until now was seen; a reply from here on is not.
    if (front) { left.push(front); void read() }
    changed()
    return
  }
  changed()
}
const onChange = () => refreshNotices()
const EVENTS: [string, (e: Event) => void][] = [
  ['ade:chat-answered', onChange],
  ['ade-pwcode-approval', onChange],
  ['ade-pwcode-approval-resolved', onChange],
  ['ade:fleet-changed', onChange],
  // With a key of their own, a person is told what is shared with them, and
  // with ACTIVATE, of their delegated work.
  ['ade:model-access-changed', onChange],
]

function start() {
  enabled = true
  following = watch<Partial<Notices>>('/api/notices', NOTICES_EVERY_MS, follow, () => {
    if (state.loaded && state.listed) { state = { ...state, listed: false }; changed() }
  })
  document.addEventListener('visibilitychange', onVisibility)
  for (const [e, f] of EVENTS) window.addEventListener(e, f)
  try {
    channel = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel(CHANNEL)
    if (channel) channel.onmessage = () => { if (visible()) refreshNotices({ tell: false }) }
  } catch { channel = null }
}

function stop() {
  enabled = false
  following?.stop()
  following = null
  if (soon) clearTimeout(soon)
  soon = null
  sentAt = 0
  soonTell = false
  left = []
  document.removeEventListener('visibilitychange', onVisibility)
  for (const [e, f] of EVENTS) window.removeEventListener(e, f)
  channel?.close()
  channel = null
  writing.clear()
  endedHere.clear()
  reads++
  state = NONE
  changed()
}

/** Reads the notices while the app is open. */
export function useNoticesRead(on: boolean): void {
  useEffect(() => {
    if (!on) return
    start()
    return stop
  }, [on])
}

const subscribe = (f: () => void) => { listeners.add(f); return () => { listeners.delete(f) } }

export function useNotices(): Notices {
  return useSyncExternalStore(subscribe, () => shown)
}

/** The machines of the Code page's listing, for what names one (machines.ts);
 *  null while the listing cannot be read. */
export function useNoticeMachines(): { machines: PwCodeMachine[] | null; loaded: boolean } {
  const machines = useSyncExternalStore(subscribe, () => (shown.listed ? shown.machines : null))
  const loaded = useSyncExternalStore(subscribe, () => shown.loaded)
  return { machines, loaded }
}

/** How many notices a menu entry counts. */
export function countFor(n: Notices, entry: string): number {
  return n.items.filter(i => i.nav.includes(entry)).length
}

/** What a menu entry's mark says: how many wait on the person, what is
 *  working there by name, and what ended there that they have not seen. */
export interface EntryMark {
  waiting: number
  running: string[]
  /** Words for each line of what ended, as "New reply: <titles>". */
  ended: { words: string; titles: string[] }[]
}

const sessionTitle = (s: PwCodeSession) => {
  const o = s as unknown as { name?: string; autoName?: string; preview?: string }
  return o.name || o.autoName || (o.preview ?? '').trim().split('\n')[0].trim() || 'piko session'
}

/** The mark of Assistant (chat), Code or Agents. Assistant: its chats being
 *  answered, and its new replies. Code: the piko sessions running that are
 *  not a chat's, and the end of work delegated to piko. Agents: the
 *  standing agents in a wake-up. */
export function entryMark(n: Notices, entry: 'chat' | 'code' | 'agents', codeWaiting = 0): EntryMark {
  const ended: EntryMark['ended'] = []
  const line = (words: string, titles: string[]) => { if (titles.length) ended.push({ words, titles }) }
  if (entry === 'chat') {
    const chats = Object.values(n.chats)
    const of = (c: ChatNotice) => c.title || 'Untitled chat'
    line('New reply', chats.filter(c => c.unread === 'reply' && !c.working && !c.waiting).map(of))
    line('New note', chats.filter(c => c.unread === 'note' && !c.working && !c.waiting).map(of))
    return { waiting: n.items.filter(i => i.what === 'waiting' && i.nav.includes('chat')).length, running: chats.filter(c => c.working && !c.waiting).map(of), ended }
  }
  if (entry === 'code') {
    const chatSessions = new Set(Object.values(n.chats).map(c => c.session).filter(Boolean))
    const running = n.sessions.filter(s => s.status === 'running' && !chatSessions.has(s.id)).map(sessionTitle)
    const delegated = n.items.filter(i => i.kind === 'delegated')
    line('Finished', delegated.filter(i => i.what === 'finished').map(i => i.title))
    line('Stopped', delegated.filter(i => i.what === 'failed').map(i => i.title))
    return { waiting: codeWaiting, running, ended }
  }
  return { waiting: countFor(n, 'agents'), running: (n.agents ?? []).map(a => a.name), ended }
}

/** Up to three names, then how many more: "A, B, C and 2 more". */
export function someOf(titles: string[]): string {
  const shown = titles.slice(0, 3).join(', ')
  return titles.length > 3 ? `${shown} and ${titles.length - 3} more` : shown
}
