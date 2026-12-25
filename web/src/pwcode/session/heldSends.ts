import { steerMayHaveLanded } from '@parallelworks/piko'
import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react'

/**
 * A message piko's view sends is the page's alone until its send is
 * settled: the view tries it again under its name (sendId) while no answer
 * comes, and the Studio may wait for this computer's piko to start before
 * it goes. A page reloaded or closed meanwhile lost the words: neither
 * sent nor kept, nor back in the box.
 *
 * So each is kept in the browser, with its chat, from its first try until
 * its send ends (sent, or its words back in the box, which the view does).
 * A page that opens the chat again asks the Studio what the chat keeps of
 * those left (GET /api/chat/pwcode/{chat}/sends, server-go chat
 * pwcodesendid.go): one sent, or kept as not sent (its Not sent card), is
 * let go; the words of one the chat has nothing of go back in the box,
 * with a line. One whose last try may have reached piko (no answer came)
 * is looked for in the session's transcript first, once the session
 * answers: piko may have taken it, and then it is not called not sent.
 */

const KEY = 'studio.pwcode.held'

export interface HeldSend {
  sendId: string
  chat: string
  machine: string
  session: string
  text: string
  /** Pictures it went with, which are not kept. */
  pictures: number
  /** When its first try went (ms). */
  at: number
  /** Its last try may have reached piko: one under way, or one that got
   *  no answer. */
  landed: boolean
  /** The page that sent it. */
  page: string
  /** When that page last said it was still open, where the browser has no
   *  locks (0 once it went). */
  beat?: number
}

/** This page, while it is open: a send it holds is not another page's to
 *  settle (the browser holds the lock until the page goes). */
const PAGE = Math.random().toString(36).slice(2, 12)
const PAGE_LOCK = `studio-page-${PAGE}`
let locked = false
function lockPage(): void {
  if (locked) return
  locked = true
  try { void navigator.locks?.request(PAGE_LOCK, () => new Promise<void>(() => {})) } catch { /* no locks: the page's beat says it is open */ }
  // The page going: its sends are left, for the next page to settle.
  try { window.addEventListener('pagehide', () => change(all => all.map(e => (e.page === PAGE ? { ...e, beat: 0 } : e)))) } catch { /* no window */ }
}
const hasLocks = () => { try { return !!navigator.locks } catch { return false } }

// Where the browser has no locks, a page with sends under way says every
// few seconds that it is still open.
const BEAT_MS = 4000
const OPEN_MS = 12_000
let beating: ReturnType<typeof setInterval> | undefined
function beat(): void {
  if (!under.size) { clearInterval(beating); beating = undefined; return }
  change(all => all.map(e => (e.page === PAGE && e.beat !== 0 ? { ...e, beat: Date.now() } : e)))
}

function read(): HeldSend[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? '[]') as unknown
    return Array.isArray(v) ? v as HeldSend[] : []
  } catch { return [] }
}
function write(all: HeldSend[]): void {
  try {
    if (all.length) localStorage.setItem(KEY, JSON.stringify(all))
    else localStorage.removeItem(KEY)
  } catch { /* storage full or off: the send goes on as before */ }
}
function change(fn: (all: HeldSend[]) => HeldSend[]): void { write(fn(read())) }

/** Lets go of sends by name: settled, or settled since the page loaded. */
export function forgetHeld(ids: Iterable<string>): void {
  const gone = new Set(ids)
  if (gone.size) change(all => all.filter(e => !gone.has(e.sendId)))
}

// The sends under way from this page, by session: the names their tries
// carried, let go of when each ends.
interface Under { chat: string; ids: Set<string> }
const under = new Map<string, Set<Under>>()
const sessionKey = (machine: string, session: string) => `${machine}/${session}`

/** heldWhile is send, a message from the chat's session view, its tries
 *  kept in the browser until it ends. */
export function heldWhile<T>(chat: string | undefined, machine: string, session: string, send: Promise<T>): Promise<T> {
  if (!chat) return send
  setLine(chat, '')
  const key = sessionKey(machine, session)
  const u: Under = { chat, ids: new Set() }
  let set = under.get(key)
  if (!set) under.set(key, set = new Set())
  set.add(u)
  if (!beating && !hasLocks()) beating = setInterval(beat, BEAT_MS)
  const done = () => {
    set.delete(u)
    if (!set.size) under.delete(key)
    forgetHeld(u.ids)
  }
  send.then(done, done)
  return send
}

const MESSAGES = /^\/api\/code\/machines\/([^/]+)\/sessions\/([^/]+)\/messages$/

// The name each try carried, by its request: its answer comes once its
// body has gone, when the request can no longer be read.
const tryName = new WeakMap<Request, string>()

/** A try of a send under way: kept, as one that may reach piko. Never in
 *  the way of the send. */
export async function heldTry(request: Request): Promise<void> {
  try { await keepTry(request) } catch { /* the send goes on as before */ }
}
async function keepTry(request: Request): Promise<void> {
  const m = request.method === 'POST' ? MESSAGES.exec(new URL(request.url).pathname) : null
  const set = m && under.get(sessionKey(decodeURIComponent(m[1]), decodeURIComponent(m[2])))
  if (!m || !set?.size) return
  const body = await request.clone().json().catch(() => null) as { text?: unknown; sendId?: unknown; images?: unknown } | null
  const sendId = typeof body?.sendId === 'string' ? body.sendId : ''
  const text = typeof body?.text === 'string' ? body.text : ''
  if (!sendId || !text.trim()) return
  lockPage()
  tryName.set(request, sendId)
  const [u] = set
  u.ids.add(sendId)
  change(all => {
    const was = all.find(e => e.sendId === sendId)
    if (was) return all.map(e => (e === was ? { ...e, landed: true, beat: Date.now() } : e))
    return [...all, { sendId, chat: u.chat, machine: decodeURIComponent(m[1]), session: decodeURIComponent(m[2]), text, pictures: Array.isArray(body?.images) ? body.images.length : 0, at: Date.now(), landed: true, page: PAGE, beat: Date.now() }]
  })
}

/** What a try was answered: taken (sent), or refused, which reached piko
 *  or may have. */
export async function heldAnswer(request: Request, response: Response): Promise<void> {
  try { await keepAnswer(request, response) } catch { /* the send goes on as before */ }
}
async function keepAnswer(request: Request, response: Response): Promise<void> {
  const sendId = tryName.get(request)
  if (!sendId || !read().some(e => e.sendId === sendId)) return
  if (response.ok) { forgetHeld([sendId]); return }
  const p = await response.clone().json().catch(() => ({})) as { code?: string; type?: string }
  const landed = steerMayHaveLanded({ status: response.status, code: p.code, type: p.type } as Parameters<typeof steerMayHaveLanded>[0])
  change(all => all.map(e => (e.sendId === sendId ? { ...e, landed } : e)))
}

/** Sends of the chat that a page left before they were settled: none of
 *  a page still open (another window's sends are its own): one that holds
 *  its lock, or, with no locks, one that said so of late. */
async function leftBehind(chat: string): Promise<HeldSend[]> {
  const going = new Set([...under.values()].flatMap(set => [...set].flatMap(u => [...u.ids])))
  const mine = read().filter(e => e.chat === chat && !going.has(e.sendId))
  if (!mine.length) return []
  if (!hasLocks()) return mine.filter(e => e.page === PAGE || !e.beat || Date.now() - e.beat > OPEN_MS)
  let open = new Set<string>()
  try {
    const q = await navigator.locks.query()
    open = new Set((q?.held ?? []).map(l => l.name ?? ''))
  } catch { /* the locks not read: as none held */ }
  return mine.filter(e => e.page === PAGE || !open.has(`studio-page-${e.page}`))
}

/** The line over the box with words put back. */
export const HELD_NOT_SENT = 'This message was not sent: the page was closed before it went. It is back in the box.'
export const HELD_PICTURES = ' Its pictures were not kept; attach them again.'
/** The line for a message the chat keeps as not sent while piko does not
 *  answer, where the chat cannot show it yet. */
export const heldKept = (text: string) => {
  const t = text.trim().replace(/\s+/g, ' ')
  return `This message was not sent, as piko did not start: "${t.length > 80 ? t.slice(0, 80) + '…' : t}". It shows in the chat with Retry once piko runs.`
}

type Said = 'sent' | 'kept' | 'none'

/** How far before a send's first try a message of the transcript may be
 *  timed and still be it (the machine's clock and the page's differ). */
const SKEW_MS = 5 * 60_000

type Said2 = { role?: string; content?: unknown; timestamp?: string }
/** Whether a user message of the transcript is the one sent: its words,
 *  not one with the same words from before. */
const isIt = (e: HeldSend) => (m: Said2) => {
  if (m.role !== 'user' || typeof m.content !== 'string' || !m.content.includes(e.text.trim())) return false
  const at = m.timestamp ? Date.parse(m.timestamp) : NaN
  return !Number.isFinite(at) || at >= e.at - SKEW_MS
}

// The line over a chat's box once words are put back: the chat's, so a
// view drawn again keeps it; it goes when dismissed, or as the chat sends.
const lines = new Map<string, string>()
const lineListeners = new Set<() => void>()
function setLine(chat: string, line: string): void {
  if ((lines.get(chat) ?? '') === line) return
  if (line) lines.set(chat, line)
  else lines.delete(chat)
  for (const l of lineListeners) l()
}
const onLines = (l: () => void) => { lineListeners.add(l); return () => { lineListeners.delete(l) } }

// The sends a view of the chat is deciding: one view decides each, so two
// views drawn at once do not put the same words back twice.
const deciding = new Set<string>()

/**
 * What a chat's session view does with the sends a page left: let go of
 * the ones the chat keeps, and put the words of the others back in the box
 * with a line. Those that may have reached piko wait for the session to
 * answer (`live`, with its transcript), and are let go of where piko has
 * them.
 */
export function useHeldSends({ chat, live, transcript, drawn, putBack }: {
  chat: string | undefined
  /** The session's own view is drawn, with its box (not a subagent's). */
  drawn: boolean
  /** The session's feed is connected: its transcript is piko's own. */
  live: boolean
  transcript: { messages?: readonly Said2[]; steered?: readonly Said2[] } | null | undefined
  putBack: (text: string) => void
}): { line: string; dismiss: () => void } {
  // Its own line over the box, which the view's other notices do not take
  // the place of.
  const line = useSyncExternalStore(onLines, () => (chat ? lines.get(chat) ?? '' : ''))
  const dismiss = useCallback(() => { if (chat) setLine(chat, '') }, [chat])
  // Those that may have reached piko, waiting for the session's answer.
  const waiting = useRef<HeldSend[]>([])
  // Those the chat keeps as not sent, in the line until the session answers.
  const kept = useRef<{ chat: string; line: string; sends: HeldSend[] } | null>(null)
  const answering = useRef(false)
  answering.current = live && !!transcript
  const latest = useRef(putBack)
  latest.current = putBack
  // Words for the box, until the session's own view is drawn with it.
  const toGive = useRef<HeldSend[]>([])
  const shown = useRef(drawn)
  shown.current = drawn
  const give = () => {
    if (!shown.current) return
    const all = toGive.current
    toGive.current = []
    for (const e of all) {
      forgetHeld([e.sendId])
      deciding.delete(e.sendId)
      latest.current(e.text)
      setLine(e.chat, HELD_NOT_SENT + (e.pictures ? HELD_PICTURES : ''))
    }
  }
  const giveBack = (e: HeldSend) => { toGive.current.push(e); give() }
  const letGo = (e: HeldSend) => { forgetHeld([e.sendId]); deciding.delete(e.sendId) }
  const decide = useRef<() => void>(() => {})
  decide.current = () => {
    if (!live || !transcript) return
    if (kept.current) {
      if (lines.get(kept.current.chat) === kept.current.line) setLine(kept.current.chat, '')
      for (const e of kept.current.sends) letGo(e)
      kept.current = null
    }
    if (!waiting.current.length) return
    const all = [...(transcript.messages ?? []), ...(transcript.steered ?? [])]
    const left = waiting.current
    waiting.current = []
    for (const e of left) {
      if (all.some(isIt(e))) letGo(e)
      else giveBack(e)
    }
  }
  useEffect(() => {
    if (!chat) return
    let off = false
    let mine: HeldSend[] = []
    void (async () => {
      const found = await leftBehind(chat)
      if (off) return
      mine = found.filter(e => !deciding.has(e.sendId))
      for (const e of mine) deciding.add(e.sendId)
      const left = mine
      if (!left.length) return
      const res = await fetch(`/api/chat/pwcode/${encodeURIComponent(chat)}/sends?ids=${left.map(e => encodeURIComponent(e.sendId)).join(',')}`).catch(() => null)
      const said = res?.ok ? await res.json().catch(() => null) as Record<string, Said> | null : null
      // Not asked: asked again as the chat opens next.
      if (!said || off) return
      const keptNow: HeldSend[] = []
      for (const e of left) {
        const s = said[e.sendId]
        if (s === 'kept' && !answering.current) keptNow.push(e)
        else if (s === 'sent' || s === 'kept') letGo(e)
        else if (s === 'none' && e.landed) waiting.current.push(e)
        else if (s === 'none') giveBack(e)
        else deciding.delete(e.sendId)
      }
      // Kept as not sent while the session does not answer: in sight here,
      // and kept in the browser, until it answers and the chat shows it
      // with Retry.
      if (keptNow.length) {
        kept.current = { chat, line: keptNow.map(e => heldKept(e.text)).join(' '), sends: keptNow }
        setLine(chat, kept.current.line)
      }
      decide.current()
    })()
    // Those not decided are the next view's to decide.
    return () => { off = true; waiting.current = []; toGive.current = []; kept.current = null; for (const e of mine) deciding.delete(e.sendId) }
  }, [chat])
  useEffect(() => { decide.current() }, [live, transcript])
  useEffect(() => { give() }, [drawn])
  return { line, dismiss }
}
