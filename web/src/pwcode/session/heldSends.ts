import { steerMayHaveLanded } from '@parallelworks/piko'
import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react'
import { typedPart } from '../carried'
import { scopeHeaderNow } from '../sentScope'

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
 * It is found there where the session has its words more times than it
 * had as the send began (as piko's own view tells a lost send), and the
 * chat is asked again just before its words go back.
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
  /** Where the session had its words as the send began: the history
   *  places of its messages with them, and how many others (not placed
   *  yet, or waiting in piko's queue or as a steer). */
  had?: number[]
  hadElse?: number
}

/** Sends left longer than this are dropped unasked. */
const KEEP_MS = 30 * 24 * 60 * 60_000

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
    return Array.isArray(v) ? (v as HeldSend[]).filter(e => !(Date.now() - e.at > KEEP_MS)) : []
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

// The sends under way from this page, by session: the chat each is for,
// fixed as the person sent it, the names their tries carried, let go of
// when each ends, whether a try of it went yet, and the answer that ended
// it early, where one did.
// scope: the chat's Scope as the person had it when they sent it, which
// each of its tries carries (sentScope.ts).
interface Under { chat: string; scope: string; ids: Set<string>; seen: Seen | null | undefined; begun: boolean; ended?: Ended; text?: string }

/** A change the person made in the chat's Scope menu: the chat's sends
 *  under way from this page carry it in their tries from now on, so one
 *  that goes again later does not take back what the person changed.
 *  Another chat's keep their own. */
export function rescopeHeld(chat: string): void {
  const now = scopeHeaderNow()
  for (const set of under.values()) for (const u of set) if (u.chat === chat) u.scope = now
}

/** An answer that ended a send before its tries did: its status and body. */
export interface Ended { status: number; body: string }

/** A try of a send, as sendOfTry found it: the chat its send was sent
 *  from, the answer that ended its send (none while it goes on), and how
 *  to tell it this try's answer. */
export interface TryOf { chat: string; scope: string; ended?: Ended; answered: (ok: boolean, ended?: Ended) => void }

// Which send each try is of, by what the try itself carries: the name
// (sendId) piko's view gives every try of one message, or one steer;
// the last steer each session was given, whose words piko's view sends
// again at once as a message when the steer is refused.
const byName = new Map<string, Under>()
const lastSteer = new Map<string, { u: Under; text: string; refusedAt?: number }>()
/** How soon after its steer's refusal piko's view sends it as a message. */
const FALLBACK_MS = 2000

/** The send under way from this page that a try to the session is of
 *  (route: messages or direction; its name and words): the send its name
 *  was first seen with; for a message with the words of the steer just
 *  refused, which piko's view sends next of that steer, the steer's send;
 *  else the oldest send that has not tried yet, as piko's view sends
 *  each once the one before it has ended. Never one by its place alone,
 *  so one that ended does not take the next one's tries. */
export function sendOfTry(machine: string, session: string, route: string, sendId: string, text: string): TryOf | undefined {
  const key = sessionKey(machine, session)
  const steer = lastSteer.get(key)
  lastSteer.delete(key)
  let u = sendId ? byName.get(sendId) : undefined
  if (!u && steer?.refusedAt && Date.now() - steer.refusedAt < FALLBACK_MS && route === 'messages' && steer.text === text) u = steer.u
  if (!u) u = [...under.get(key) ?? []].find(x => !x.begun)
  if (!u) return undefined
  const of = u
  of.begun = true
  if (sendId) byName.set(sendId, of)
  const mine: { u: Under; text: string; refusedAt?: number } | null = route === 'direction' ? { u: of, text } : null
  if (mine) lastSteer.set(key, mine)
  return {
    chat: of.chat,
    scope: of.scope,
    ended: of.ended,
    answered: (ok, ended) => {
      if (mine && !ok) mine.refusedAt = Date.now()
      if (ended) of.ended = ended
    },
  }
}
const under = new Map<string, Set<Under>>()

// The words of the chat's sends under way from this page, once a try of
// each went, as one string a snapshot can compare: what its view says it
// keeps while it cannot draw the session (useSendsGoing).
const goingWords = new Map<string, string>()
const goingListeners = new Set<() => void>()
const WORDS_APART = '\u0000'
function tellGoing(chat: string): void {
  const words = [...under.values()].flatMap(set => [...set].filter(u => u.chat === chat && u.text).map(u => u.text as string)).join(WORDS_APART)
  if ((goingWords.get(chat) ?? '') === words) return
  if (words) goingWords.set(chat, words)
  else goingWords.delete(chat)
  for (const l of goingListeners) l()
}
const onGoing = (l: () => void) => { goingListeners.add(l); return () => { goingListeners.delete(l) } }

/** The words of the chat's sends under way from this page, each once a
 *  try of it went, until it ends: sent, or its words back in the box. */
export function useSendsGoing(chat: string | undefined): string[] {
  const words = useSyncExternalStore(onGoing, () => (chat ? goingWords.get(chat) ?? '' : ''))
  return useMemo(() => (words ? words.split(WORDS_APART) : []), [words])
}
const sessionKey = (machine: string, session: string) => `${machine}/${session}`

/** heldWhile is send, a message from the chat's session view, its tries
 *  kept in the browser until it ends, with the session as it stood before
 *  it (its view's transcript). */
export function heldWhile<T>(chat: string | undefined, machine: string, session: string, start: () => Promise<T>): Promise<T> {
  if (!chat) return start()
  const seen = views.get(chat)
  const send = start()
  setBack(chat, '')
  const key = sessionKey(machine, session)
  const u: Under = { chat, scope: scopeHeaderNow(), ids: new Set(), seen, begun: false }
  let set = under.get(key)
  if (!set) under.set(key, set = new Set())
  set.add(u)
  if (!beating && !hasLocks()) beating = setInterval(beat, BEAT_MS)
  const done = () => {
    set.delete(u)
    if (!set.size) under.delete(key)
    forgetHeld(u.ids)
    for (const [name, of] of byName) if (of === u) byName.delete(name)
    if (u.text) tellGoing(chat)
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
  // Its send, as the chat's name was found for it (sendOfTry, api.ts);
  // else the oldest that has not tried yet, as sendOfTry finds it.
  let u = sendId ? byName.get(sendId) : undefined
  if (!u && sendId) {
    u = [...set].find(x => !x.begun)
    if (u) { u.begun = true; byName.set(sendId, u) }
  }
  if (!u || !text.trim()) return
  if (!u.text) { u.text = text; tellGoing(u.chat) }
  lockPage()
  tryName.set(request, sendId)
  u.ids.add(sendId)
  change(all => {
    const was = all.find(e => e.sendId === sendId)
    if (was) return all.map(e => (e === was ? { ...e, landed: true, beat: Date.now() } : e))
    const had = u.seen ? counted(text, u.seen) : { at: [], other: 0 }
    return [...all, { sendId, chat: u.chat, machine: decodeURIComponent(m[1]), session: decodeURIComponent(m[2]), text, pictures: Array.isArray(body?.images) ? body.images.length : 0, at: Date.now(), landed: true, page: PAGE, beat: Date.now(), had: had.at, hadElse: had.other }]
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
  // One whose page went (its pagehide) is left even while the browser
  // still holds that page's lock.
  return mine.filter(e => e.page === PAGE || e.beat === 0 || !open.has(`studio-page-${e.page}`))
}

/** The line over the box with words put back. */
export const HELD_NOT_SENT = 'This message was not sent: the page was closed before it went. It is back in the box.'
export const HELD_PICTURES = ' Its pictures were not kept; attach them again.'
const quoted = (text: string) => {
  const t = text.trim().replace(/\s+/g, ' ')
  return `"${t.length > 80 ? t.slice(0, 80) + '…' : t}"`
}
/** The line for a message the chat keeps as not sent while piko does not
 *  answer, where the chat cannot show it yet. */
export const heldKept = (text: string) => `This message was not sent, as piko did not start: ${quoted(text)}. It shows in the chat with Retry once piko runs.`
/** What is said after the words of a message this page still sends while
 *  its session cannot be drawn (piko does not answer): the words are
 *  nowhere else on the page. */
export const HELD_GOING = 'Kept. It is sent when piko answers.'
/** The line for a message piko may have, while piko does not answer. */
export const heldUnknown = (text: string) => `piko has not answered, so it is not known yet whether it got this message: ${quoted(text)}. It comes back to the box if piko does not have it.`

/** What the chat keeps of a send, as the Studio says: sent, kept as not
 *  sent, nothing, or still on its way there. */
type Said = 'sent' | 'kept' | 'none' | 'going'

/** How long a send the Studio still has on its way is waited for before
 *  it is asked about again. */
const GOING_MS = 3000

/** When an ask the Studio did not answer (it restarts, say) is asked
 *  again, each a while after the last; then no more until the chat opens
 *  again. */
const ASK_AGAIN_MS = [3000, 10_000, 30_000, 60_000, 120_000]

type Said2 = { role?: string; content?: unknown; historyIndex?: number }
type Seen = {
  messages?: readonly Said2[]
  steered?: readonly Said2[]
  queued?: readonly Said2[]
  notes?: readonly Said2[]
  paged?: number
}
const typedOf = (m: Said2) => (typeof m.content === 'string' ? typedPart(m.content).trim() : null)

/** Where the session has text, as the person typed it: the history places
 *  of its messages with it, and how many others have it (not placed yet,
 *  or waiting in piko's queue or as a steer). */
function counted(text: string, t: Seen): { at: number[]; other: number } {
  const want = text.trim()
  const at: number[] = []
  let other = 0
  const msgs = t.messages ?? []
  for (let i = t.paged ?? 0; i < msgs.length; i++) {
    const m = msgs[i]
    if (m?.role !== 'user' || typedOf(m) !== want) continue
    if (typeof m.historyIndex === 'number') at.push(m.historyIndex)
    else other++
  }
  for (const m of [...(t.notes ?? []), ...(t.steered ?? []), ...(t.queued ?? [])]) if (typedOf(m) === want) other++
  return { at, other }
}

/** Whether piko has the send: the session has its words more times than
 *  it had as the send began. A transcript read again may begin later in
 *  the history (its last items only), so only the places it still holds
 *  are compared. */
function pikoHas(e: Pick<HeldSend, 'text' | 'had' | 'hadElse'>, t: Seen): boolean {
  const now = counted(e.text, t)
  const msgs = (t.messages ?? []).slice(t.paged ?? 0)
  const placed = msgs.flatMap(m => (typeof m.historyIndex === 'number' ? [m.historyIndex] : []))
  const from = placed.length ? Math.min(...placed) : Infinity
  const before = (e.had ?? []).filter(i => i >= from).length + (e.hadElse ?? 0)
  return now.at.length + now.other > before
}

// The session as each chat's view last drew it: what a send began with.
const views = new Map<string, Seen | null | undefined>()

/** A session as a transcript read gives it (its tail, or the whole of it):
 *  its history from historyStart, and what waits in piko's queue or as a
 *  steer. */
export interface SessionRead {
  history?: readonly { kind?: string; text?: string; turnId?: string }[] | null
  historyStart?: number
  queued?: readonly { text?: string; turnId?: string }[] | null
  steered?: readonly { text?: string }[] | null
}
const seenOfRead = (r: SessionRead): Seen => ({
  messages: (r.history ?? []).map((h, i) => ({ role: h.kind, content: h.text, historyIndex: (r.historyStart ?? 0) + i })),
  queued: (r.queued ?? []).map(q => ({ content: q.text })),
  steered: (r.steered ?? []).map(q => ({ content: q.text })),
})

/** Whether piko has a message this page sends under the name sendId, by
 *  its session as read now. Where the chat's view had drawn the session as
 *  the send began, as pikoHas tells it: the words more times than then, by
 *  history places. Where it had not (or this page does not hold the send),
 *  false while the session has the words nowhere, else undefined: it is
 *  not known whether they are this message's. */
export function pikoHasNamed(sendId: string, text: string, read: SessionRead): boolean | undefined {
  const t = seenOfRead(read)
  const seen = byName.get(sendId)?.seen
  if (seen) {
    const had = counted(text, seen)
    return pikoHas({ text, had: had.at, hadElse: had.other }, t)
  }
  const now = counted(text, t)
  return now.at.length + now.other > 0 ? undefined : false
}

// The line over a chat's box: the chat's, so a view drawn again keeps it.
// Words put back are said until dismissed or the chat sends; a send kept as
// not sent, or one piko may have, while it waits for piko.
interface Parts { back: string; kept: Map<string, string>; unknown: Map<string, string> }
const parts = new Map<string, Parts>()
const partsOf = (chat: string) => {
  let p = parts.get(chat)
  if (!p) parts.set(chat, p = { back: '', kept: new Map(), unknown: new Map() })
  return p
}
const lines = new Map<string, string>()
const lineListeners = new Set<() => void>()
function show(chat: string): void {
  const p = partsOf(chat)
  const line = [p.back, ...p.kept.values(), ...p.unknown.values()].filter(Boolean).join(' ')
  if ((lines.get(chat) ?? '') === line) return
  if (line) lines.set(chat, line)
  else lines.delete(chat)
  for (const l of lineListeners) l()
}
function setBack(chat: string, line: string): void { partsOf(chat).back = line; show(chat) }
function said(chat: string, kind: 'kept' | 'unknown', id: string, line: string): void {
  const p = partsOf(chat)[kind]
  if (line) p.set(id, line)
  else p.delete(id)
  show(chat)
}
const onLines = (l: () => void) => { lineListeners.add(l); return () => { lineListeners.delete(l) } }

// The sends a view of the chat is deciding: one view decides each, so two
// views drawn at once do not put the same words back twice.
const deciding = new Set<string>()

async function ask(chat: string, sends: HeldSend[]): Promise<Record<string, Said> | null> {
  const res = await fetch(`/api/chat/pwcode/${encodeURIComponent(chat)}/sends?ids=${sends.map(e => encodeURIComponent(e.sendId)).join(',')}`).catch(() => null)
  return res?.ok ? await res.json().catch(() => null) as Record<string, Said> | null : null
}

/**
 * What a chat's session view does with the sends a page left: let go of
 * the ones the chat keeps, and put the words of the others back in the box
 * with a line. Those that may have reached piko wait for the session to
 * answer (`live`, with its transcript), said meanwhile in the line, and
 * are let go of where piko has them; the chat is asked again just before
 * the words of the others go back.
 */
export function useHeldSends({ chat, live, transcript, drawn, putBack }: {
  chat: string | undefined
  /** The session's feed is connected: its transcript is piko's own. */
  live: boolean
  transcript: Seen | null | undefined
  /** The session's own view is drawn, with its box (not a subagent's). */
  drawn: boolean
  putBack: (text: string) => void
}): { line: string; dismiss: () => void } {
  // The session as this view draws it, for a send that begins; let go
  // with the view.
  useEffect(() => {
    if (!chat) return
    views.set(chat, transcript)
    return () => { if (views.get(chat) === transcript) views.delete(chat) }
  }, [chat, transcript])
  const line = useSyncExternalStore(onLines, () => (chat ? lines.get(chat) ?? '' : ''))
  const dismiss = useCallback(() => {
    if (!chat) return
    const p = partsOf(chat)
    p.back = ''
    p.kept.clear()
    p.unknown.clear()
    show(chat)
  }, [chat])
  const latest = useRef(putBack)
  latest.current = putBack
  const now = useRef({ live, transcript, drawn })
  now.current = { live, transcript, drawn }
  const answering = () => now.current.live && !!now.current.transcript
  // Those that may have reached piko, waiting for the session's answer;
  // those kept as not sent, in the line until it answers; words for the
  // box, until the session's own view is drawn with it.
  const waiting = useRef<HeldSend[]>([])
  const kept = useRef<HeldSend[]>([])
  const toGive = useRef<HeldSend[]>([])
  // How many times each send's ask got no answer, through the looks at
  // piko between them.
  const tries = useRef(new Map<string, number>())
  // Each run of the chat's effect has its own: a chat hidden and shown
  // again (Activity) keeps this view, and what the run before asked or
  // waited for is not this run's to settle.
  interface Run { off: boolean; timers: Set<ReturnType<typeof setTimeout>> }
  const current = useRef<Run | null>(null)
  const letGo = (e: HeldSend) => {
    forgetHeld([e.sendId])
    deciding.delete(e.sendId)
    said(e.chat, 'kept', e.sendId, '')
    said(e.chat, 'unknown', e.sendId, '')
  }
  const give = () => {
    if (!now.current.drawn) return
    const all = toGive.current
    toGive.current = []
    // Only words still held: none goes back twice, whatever asked.
    const held = new Set(read().map(x => x.sendId))
    for (const e of all) {
      if (!held.has(e.sendId)) { deciding.delete(e.sendId); continue }
      held.delete(e.sendId)
      letGo(e)
      latest.current(e.text)
      setBack(e.chat, HELD_NOT_SENT + (e.pictures ? HELD_PICTURES : ''))
    }
  }
  const giveBack = (e: HeldSend) => { toGive.current.push(e); give() }
  // The Studio's answer for each send; again: asked just before its words
  // go back, once piko was looked at.
  const settle = (run: Run, sends: HeldSend[], answer: Record<string, Said>, again: boolean) => {
    for (const e of sends) {
      const s = answer[e.sendId]
      if (s === 'sent' || (s === 'kept' && answering())) letGo(e)
      else if (s === 'kept') { kept.current.push(e); said(e.chat, 'kept', e.sendId, heldKept(e.text)) }
      else if (s === 'going') {
        // A try was under way: piko may have it by now, so it is looked
        // for there again before its words could go back.
        said(e.chat, 'unknown', e.sendId, heldUnknown(e.text))
        const timer = setTimeout(() => { run.timers.delete(timer); if (!run.off) void asked(run, [e], false) }, GOING_MS)
        run.timers.add(timer)
      }
      else if (s === 'none' && e.landed && !again) { waiting.current.push(e); said(e.chat, 'unknown', e.sendId, heldUnknown(e.text)) }
      else if (s === 'none') giveBack(e)
      // Not answered: asked again as the chat opens next.
      else deciding.delete(e.sendId)
    }
    decide.current()
  }
  const asked = async (run: Run, sends: HeldSend[], again: boolean) => {
    if (!chat || !sends.length) return
    const answer = await ask(chat, sends)
    if (run.off) return
    if (!answer) {
      // Not answered: asked again a while later, then as the chat opens
      // next, with nothing said meanwhile that nothing would take away.
      const n = Math.max(...sends.map(e => tries.current.get(e.sendId) ?? 0))
      const wait = ASK_AGAIN_MS[n]
      if (wait === undefined) {
        for (const e of sends) { said(e.chat, 'kept', e.sendId, ''); said(e.chat, 'unknown', e.sendId, ''); deciding.delete(e.sendId) }
        return
      }
      for (const e of sends) tries.current.set(e.sendId, n + 1)
      const timer = setTimeout(() => {
        run.timers.delete(timer)
        if (run.off) return
        // One asked just before its words go back: piko went on meanwhile,
        // and is looked at once more before the Studio is asked again.
        if (again) { waiting.current.push(...sends); decide.current() }
        else void asked(run, sends, false)
      }, wait)
      run.timers.add(timer)
      return
    }
    settle(run, sends, answer, again)
  }
  const decide = useRef<() => void>(() => {})
  decide.current = () => {
    const t = now.current.transcript
    const run = current.current
    if (!run || run.off || !answering() || !t) return
    for (const e of kept.current) letGo(e)
    kept.current = []
    const left = waiting.current
    waiting.current = []
    const notThere: HeldSend[] = []
    for (const e of left) {
      if (pikoHas(e, t)) letGo(e)
      else notThere.push(e)
    }
    void asked(run, notThere, true)
  }
  useEffect(() => {
    if (!chat) return
    const run: Run = { off: false, timers: new Set() }
    current.current = run
    let mine: HeldSend[] = []
    void (async () => {
      const found = await leftBehind(chat)
      if (run.off) return
      mine = found.filter(e => !deciding.has(e.sendId))
      for (const e of mine) deciding.add(e.sendId)
      await asked(run, mine, false)
    })()
    // Those not decided are the next run's to decide.
    return () => {
      run.off = true
      for (const timer of run.timers) clearTimeout(timer)
      if (current.current === run) current.current = null
      // Every send this run took up, those waiting to be asked again too.
      for (const e of [...mine, ...waiting.current, ...kept.current]) { said(e.chat, 'kept', e.sendId, ''); said(e.chat, 'unknown', e.sendId, '') }
      waiting.current = []; kept.current = []; toGive.current = []; tries.current.clear()
      for (const e of mine) deciding.delete(e.sendId)
    }
  }, [chat])
  useEffect(() => { decide.current() }, [live, transcript])
  useEffect(() => { give() }, [drawn])
  return { line, dismiss }
}
