import { useSyncExternalStore } from 'react'
import { bindLibraryStart, startOf } from './pwcode/newChatStart'
import type { PWCodePlatform } from './pwcode/platform'

/**
 * What answers each conversation, on this page: the one place the chat's
 * parts learn it from. It holds the Studio's answers to GET
 * /api/chat/engine, and what a reply's stream or a switch said since, both
 * the server's word. Nothing here reads a chat's record: the record names
 * the engine stored for the chat, which is not what answers it for a
 * person pw code is not for here (the Studio does), so taking
 * both made the chat's parts set it back and forth, each change asking
 * the server again.
 *
 * A change reaches the parts through useEngine; no part reads the server
 * again because of one, so a read never leads to another.
 */

/** What answers a conversation: 'pwcode', 'studio', the id of an outside
 *  harness the Studio drives ('ursa'), or '' when that is not known yet (a
 *  new chat takes the Studio's default). */
export type Engine = '' | 'pwcode' | 'studio' | (string & {})

/** One way an outside harness works: an agent of its own, or a mode. */
export interface HarnessAgent { id: string; name: string; hint: string }

/** An outside harness that may answer a chat (server-go internal/harness). */
export interface HarnessInfo {
  id: string
  name: string
  hint: string
  /** The first is the one a chat starts with. */
  agents: HarnessAgent[]
  /** Why it cannot answer here, null when it can. */
  reason: string | null
  /** It runs on the model the composer's picker names. */
  picksModel: boolean
}

/** GET /api/chat/engine: what answers by default, and whether pw code is
 *  offered to this person (with why not). */
export interface EngineInfo {
  setting: 'auto' | 'pwcode' | 'studio'
  /** What a new chat starts with. */
  default: Exclude<Engine, ''>
  /** What this conversation answers with (its own, or a new chat's). */
  current?: Exclude<Engine, ''>
  /** Something has answered the conversation. */
  answered?: boolean
  pwcode: boolean
  reason: string | null
  /** The reason is piko not answering now (its daemon stalled): neither
   *  gone, off nor refused. A chat of piko's stays with it, and the page
   *  asks again by itself until it answers. */
  stalled?: boolean
  /** piko is this Studio's on an endpoint of its own (no ACTIVATE sign-in
   *  here), answering or not: the menu keeps it, greyed with the reason
   *  where it does not answer now. */
  onEndpoint?: boolean
  /** Only the Studio's own endpoint answers now, as piko for the ACTIVATE
   *  account does not (a Studio of one signed in): the one line that says
   *  why ACTIVATE's models are missing. The page asks again by itself
   *  until it goes. */
  activateWhy?: string | null
  /** Where the reason is that pw code runs on another ACTIVATE platform. */
  platform?: PWCodePlatform | null
  toolsDown?: string | null
  /** The model Settings names for pw code. */
  model?: string
  /** The one the person chose last, in any browser, which comes before
   *  that, and the allocation that billed it. */
  lastModel?: string
  lastAllocation?: string
  /** The outside harnesses switched on here, and the way the one that
   *  answers this conversation works in it. */
  harnesses?: HarnessInfo[]
  harnessAgent?: string
}

const ENGINE_LAST = 'ade-chat-engine'
const validEngine = (v: unknown): Engine => (typeof v === 'string' && /^[a-z][a-z0-9-]{0,31}$/.test(v) ? v : '')

/** Why neither what answers a chat nor the way it works can be changed now. */
export const REPLY_RUNNING = 'A reply is being written; switch what answers when it ends.'

/** Whether an outside harness answers. */
export const isHarness = (e: Engine | undefined): boolean => !!e && e !== 'pwcode' && e !== 'studio'

const HARNESS_AGENT = 'ade-harness-agent'
/** The way chosen here for each conversation since the page opened; the
 *  server keeps the one its last message went out with. */
const agents = new Map<string, string>()
function lastAgents(): Record<string, string> {
  try { return JSON.parse(localStorage.getItem(HARNESS_AGENT) || '{}') as Record<string, string> } catch { return {} }
}

/** The way harness works in a conversation: the one chosen in it, else the
 *  one last chosen here, '' for the harness's first. */
export function harnessAgent(harness: string, conversationId: string | null | undefined): string {
  const id = conversationId ?? ''
  return agents.get(`${harness} ${id}`) || (id && entries.get(id)?.info?.harnessAgent) || lastAgents()[harness] || ''
}

/** Chooses the way harness works in a conversation, and in new ones. */
export function setHarnessAgent(harness: string, agent: string, conversationId: string | null): void {
  agents.set(`${harness} ${conversationId ?? ''}`, agent)
  // A new chat starts with the last one chosen, wherever that was.
  if (conversationId) agents.delete(`${harness} `)
  try { localStorage.setItem(HARNESS_AGENT, JSON.stringify({ ...lastAgents(), [harness]: agent })) } catch { /* storage unavailable: the choice lasts until reload */ }
  for (const l of [...listeners]) l()
}

/** What a message tells the server of the way its harness works. */
export function askedAgent(conversationId: string | null | undefined): { harnessAgent?: string } {
  const engine = knownEngine(conversationId) || getLastEngine()
  const agent = isHarness(engine) ? harnessAgent(engine, conversationId) : ''
  return agent ? { harnessAgent: agent } : {}
}

/** harnessAgent, kept current. */
export function useHarnessAgent(harness: string, conversationId: string | null): string {
  return useSyncExternalStore(onEngine, () => harnessAgent(harness, conversationId))
}

/** The engine last chosen in this browser, for new chats. The server keeps
 *  each conversation's own, so a chat answers the same from any browser;
 *  on a Studio of one it keeps the last chosen too, in place of this
 *  (PUT /api/chat/engine), so every window starts new chats with it. */
export function getLastEngine(): Engine {
  try { return validEngine(localStorage.getItem(ENGINE_LAST)) } catch { return '' }
}

/** A conversation's entry ('' for a new chat): the Studio's last answer
 *  (undefined until one comes, null when the read failed), and what
 *  answers it now. */
export interface EngineEntry { info?: EngineInfo | null; current: Engine }
const NONE: EngineEntry = { current: '' }
const entries = new Map<string, EngineEntry>()
// When each conversation was last told what answers it (a stream, a
// switch): a read that started before that says what it said before.
const told = new Map<string, number>()
let clock = 0
const listeners = new Set<() => void>()
const reads = new Map<string, Promise<EngineInfo | null>>()

function put(key: string, next: EngineEntry): void {
  const had = entries.get(key)
  if (had && had.current === next.current && JSON.stringify(had.info) === JSON.stringify(next.info)) return
  entries.set(key, next)
  for (const l of [...listeners]) l()
}

/**
 * Asks the Studio what answers a conversation (null: a new chat, which
 * starts with the last choice made here), by the rule its next message is
 * sent by. One read for every part that asks while it is on its way.
 * asked: a person's press (the piko menu opened), which the Studio answers
 * afresh where piko failed, never from what it kept.
 */
export function readEngine(conversationId: string | null, asked = false, check = false): Promise<EngineInfo | null> {
  const key = conversationId ?? ''
  const q = new URLSearchParams()
  if (conversationId) q.set('conversation', conversationId)
  if (asked) q.set('ask', '1')
  // check: a model list opened, which the Studio answers with whether piko
  // answers now, not with what it kept of that.
  if (check) q.set('check', '1')
  const last = getLastEngine()
  if (last) q.set('last', last)
  const url = `/api/chat/engine?${q}`
  const going = reads.get(url)
  if (going) return going
  const started = ++clock
  const read = fetch(url)
    .then(r => (r.ok ? r.json() as Promise<EngineInfo> : null))
    .catch(() => null)
    .then(d => {
      const had = entries.get(key)
      // What the server says answers a conversation something has answered;
      // what it was told since this read started, if it was.
      const fresh = (told.get(key) ?? 0) < started
      const current = conversationId && fresh && d?.answered && d.current ? d.current : had?.current ?? ''
      put(key, { info: d, current })
      return d
    })
    .finally(() => { if (reads.get(url) === read) reads.delete(url) })
  reads.set(url, read)
  return read
}

/** The Studio's answer for a conversation as the page has it, read only
 *  when it has none yet: for a part that appears once the chat is open,
 *  which the chat bar's menu keeps current. */
export function engineInfo(conversationId: string | null): Promise<EngineInfo | null> {
  const had = entries.get(conversationId ?? '')
  return had?.info !== undefined ? Promise.resolve(had.info) : readEngine(conversationId)
}

/** What answers a conversation, as last heard here. */
export function knownEngine(conversationId: string | null | undefined): Engine {
  return conversationId ? entries.get(conversationId)?.current ?? '' : ''
}

/** Records what answers a conversation, as the server says it now (a
 *  reply's stream, a switch). */
export function knowEngine(conversationId: string, value: Engine): void {
  told.set(conversationId, ++clock)
  const had = entries.get(conversationId)
  put(conversationId, { info: had?.info, current: validEngine(value) })
}

/** Chats whose first message asks for what they were started on. */
const asking = new Set<string>()

/** Sets what answers the new chat being written, without making it the
 *  choice new chats start with ('': the default again). */
export function setNewChatEngine(value: Engine): void {
  if ((entries.get('')?.current ?? '') === value) return
  told.set('', ++clock)
  put('', { info: entries.get('')?.info, current: value })
}

/** A conversation was made for the new chat: one started from the Library
 *  takes where it starts and what answers it along, and so does one the
 *  chat bar showed piko for by default, so a stall of piko's as its first
 *  message goes never hands it to the Studio. */
export function newConversation(conversationId: string): void {
  const had = entries.get('')
  const value = had?.current || (had?.info && answersNow(had) === 'pwcode' ? 'pwcode' : '')
  bindLibraryStart(conversationId)
  if (!value) return
  setNewChatEngine('')
  knowEngine(conversationId, value)
  asking.add(conversationId)
}

/** What a message asks for, in a chat that was started on pw code and that
 *  pw code has not answered: it answers, or says why not. */
export function askedEngine(conversationId: string | null | undefined): { engine?: 'pwcode' } {
  return conversationId && asking.has(conversationId) && knownEngine(conversationId) === 'pwcode' ? { engine: 'pwcode' } : {}
}

/** pw code answers the chat: the server keeps that from here on. */
export function pwcodeAnswers(conversationId: string): void {
  asking.delete(conversationId)
  knowEngine(conversationId, 'pwcode')
}

/** Calls back on every change; returns the way to stop. */
export function onEngine(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** A conversation's entry, kept current. */
export function useEngine(conversationId: string | null): EngineEntry {
  const key = conversationId ?? ''
  return useSyncExternalStore(onEngine, () => entries.get(key) ?? NONE)
}

/** What answers a conversation now, or would answer a new chat. */
export function answersNow({ current, info }: EngineEntry): Exclude<Engine, ''> {
  return current || (info?.current ?? info?.default ?? 'studio')
}

/**
 * The person switches what answers a conversation, between turns: the
 * server keeps it for that conversation (PUT .../engine), and it becomes
 * the last choice, which new chats start with. A chat with no
 * conversation yet keeps it here until its first message. Rejects with
 * the server's reason (a reply being written, say).
 */
export async function switchEngine(value: Exclude<Engine, ''>, conversationId?: string | null, opts?: { say?: boolean; model?: string }): Promise<boolean> {
  // say: a chat with messages says who answers from here on, with model
  // where it names one (the server writes the line, and whether it did
  // comes back as noted).
  let noted = false
  if (conversationId) {
    const res = await fetch(`/api/chat/conversations/${encodeURIComponent(conversationId)}/engine`, {
      method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ engine: value, ...(opts?.say ? { say: true, ...(opts.model ? { model: opts.model } : {}) } : {}) }),
    })
    const d = (await res.json().catch(() => ({}))) as { error?: string; noted?: boolean }
    if (!res.ok) throw new Error(d.error ?? `${res.status}`)
    noted = d.noted === true
  }
  try { localStorage.setItem(ENGINE_LAST, value) } catch { /* storage unavailable: the choice lasts until reload */ }
  if (conversationId) knowEngine(conversationId, value)
  else {
    // Kept by the Studio before it is read again, which goes by it. A
    // Studio without the route (older) has this browser's choice only.
    const res = await fetch('/api/chat/engine', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ engine: value }) })
    if (!res.ok && res.status !== 404) {
      const d = (await res.json().catch(() => ({}))) as { error?: string }
      throw new Error(d.error ?? `${res.status}`)
    }
    // A chat started from the Library keeps its own choice.
    setNewChatEngine(startOf(null).library ? value : '')
    await readEngine(null)
  }
  return noted
}

/** Forgets what is known: someone else is the viewer, or their ACTIVATE
 *  sign-in changed (viewerCache.ts). */
export function forgetEngines(): void {
  entries.clear(); told.clear(); reads.clear(); asking.clear(); agents.clear()
  for (const l of [...listeners]) l()
}
