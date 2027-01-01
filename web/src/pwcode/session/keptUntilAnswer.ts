import { steerMayHaveLanded } from '@parallelworks/piko'
import { useSyncExternalStore } from 'react'
import { typedPart } from '../carried'
import { STUDIO_MACHINE } from '../newChatStart'
import { pikoHasNamed, type SessionRead } from './heldSends'

/**
 * A message to piko on this computer that got no answer (it takes the
 * connection and answers nothing: stopped, or the computer is loaded) is
 * kept until piko answers again, then sent once.
 *
 * piko's view tries a send again under its name (sendId) while no answer
 * comes, for a minute from its first try. A first try that waits for piko
 * takes half of that, so a silence of a minute ended it, and the view put
 * the words back in the box, not sent. Here such a try is held instead: the
 * session's transcript is read every few seconds, and once piko answers,
 * the same request goes again, under the same name. The Studio gives a
 * repeat the answer the first had, one at a time (server-go
 * chat/pwcodesendid.go), and piko answers a name it has as it did the
 * first. A piko restarted meanwhile (Restart piko, pw, a new sign-in) has
 * forgotten the name, and its session may hold the message from the first
 * try: so before the second try the read is looked at, by the rule a page
 * opened again has (heldSends.ts pikoHasNamed). piko having it, nothing
 * more goes and the view is answered that it was taken, with the turn the
 * session gives it, as piko would have answered. Its words there where
 * the view could not tell how often the session had them before (it had
 * not drawn the session), the send ends not sent, its words back in the
 * box with a line that says why: sent again it might be taken twice.
 * A refusal that says nothing went (piko not running, say) is not held:
 * its words go back as before. Stop ends what the session holds (endKept):
 * piko's Stop waits for the send it would end, and the words go back, not
 * sent.
 */

/** How often a held send reads its session to learn whether piko answers;
 *  after a second try piko read but did not answer, twice as long each
 *  time, up to LONGEST_ASK_MS. */
let askEveryMs = 3000
const LONGEST_ASK_MS = 30_000

/** Sets how often a held send reads its session (tests). */
export function setKeptAsk(ms: number): () => void {
  const was = askEveryMs
  askEveryMs = ms
  return () => { askEveryMs = was }
}

const MESSAGES = new RegExp(`^/api/code/machines/${STUDIO_MACHINE}/sessions/([^/]+)/messages$`)

// The body of each named message to this computer's piko, by its request
// as it went: a browser gives a request's body once.
const bodies = new WeakMap<Request, string>()

/** Keeps the body of a named message to piko on this computer. */
export async function keepBody(request: Request): Promise<void> {
  if (request.method !== 'POST' || !MESSAGES.test(new URL(request.url).pathname)) return
  const text = await request.clone().text().catch(() => '')
  const body = (() => { try { return JSON.parse(text) as { sendId?: unknown } } catch { return null } })()
  if (typeof body?.sendId === 'string' && body.sendId) bodies.set(request, text)
}

/** Whether an answer is piko giving none: the send may have reached it. */
async function noAnswer(response: Response): Promise<boolean> {
  if (response.ok) return false
  const p = await response.clone().json().catch(() => ({})) as { code?: string; type?: string }
  return steerMayHaveLanded({ status: response.status, code: p.code, type: p.type } as Parameters<typeof steerMayHaveLanded>[0])
}

// The held sends of each session, by its id: each ends at once when told.
const holding = new Map<string, Set<() => void>>()
const watchers = new Set<() => void>()
const tellHeld = () => { for (const w of watchers) w() }
const watchHeld = (w: () => void) => { watchers.add(w); return () => { watchers.delete(w) } }

/** Whether a send to the session is held now, for its view to say so where
 *  it draws the session (its words then show in their bubble). */
export function useKept(session: string): boolean {
  return useSyncExternalStore(watchHeld, () => !!session && !!holding.get(session)?.size)
}

/** Stop: ends each send the session holds; each gives the answer it had.
 *  Whether there was one. */
export function endKept(session: string): boolean {
  const ends = holding.get(session)
  if (!ends?.size) return false
  holding.delete(session)
  for (const end of ends) end()
  tellHeld()
  return true
}

// A pause of ms, or less where the send is ended meanwhile: whether it was.
function pauseOr(ms: number, ended: Promise<void>): Promise<boolean> {
  let timer: ReturnType<typeof setTimeout> | undefined
  return Promise.race([
    new Promise<boolean>(r => { timer = setTimeout(() => r(false), ms) }),
    ended.then(() => true),
  ]).finally(() => clearTimeout(timer))
}

/** The line of a send ended as it is not known whether piko has it. */
export const KEPT_NOT_KNOWN = 'piko answers again, and its session has these words already, so it is not known whether it took this message. It is back in the box: look at the chat before you send it again.'

// The session's transcript, its tail as piko's view reads it; where pw
// reads no transcript a page at a time (404, 405), the whole session. Gone
// where the session is; null where it could not be read now.
type Read = { gone: true } | { read: SessionRead } | null
async function readSession(session: URL, headers: Headers): Promise<Read> {
  const tail = new URL(session)
  tail.pathname += '/transcript'
  tail.search = '?previews=refs&tail=200&older=omit'
  const r = await fetch(new Request(tail, { headers })).catch(() => null)
  if (!r) return null
  if (r.status === 410) return { gone: true }
  if (r.ok) {
    const v = await r.json().catch(() => null) as { tail?: unknown } | null
    return v?.tail && typeof v.tail === 'object' ? { read: v.tail as SessionRead } : null
  }
  if (r.status !== 404 && r.status !== 405) return null
  const whole = new URL(session)
  whole.search = '?previews=refs'
  const w = await fetch(new Request(whole, { headers })).catch(() => null)
  if (!w) return null
  if (w.status === 404 || w.status === 410) return { gone: true }
  if (!w.ok) return null
  const d = await w.json().catch(() => null) as unknown
  return d && typeof d === 'object' ? { read: d as SessionRead } : null
}

const json = (status: number, body: unknown, type = 'application/json') => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': type } })

// piko's answer to a message it took, as the session holds it: its turn,
// and whether it waits in piko's queue.
function taken(read: SessionRead, text: string): Response {
  const want = text.trim()
  const same = (t?: string) => typedPart(t ?? '').trim() === want
  const queued = [...(read.queued ?? [])].reverse().find(m => same(m.text))
  if (queued) return json(200, { turnId: queued.turnId, queued: true })
  const placed = [...(read.history ?? [])].reverse().find(m => m.kind === 'user' && same(m.text))
  return json(200, { ...(placed?.turnId ? { turnId: placed.turnId } : {}), queued: false })
}

/**
 * The answer to a named message to piko on this computer, held while piko
 * gives none: undefined where it is not such a message or got an answer;
 * else, once piko answers, that it was taken where the session has it, or
 * the answer to the same request sent again; the one it had where its
 * session is gone meanwhile or Stop ends it.
 */
export async function keptUntilAnswer(request: Request, response: Response): Promise<Response | undefined> {
  const body = bodies.get(request)
  if (body === undefined || !(await noAnswer(response))) return undefined
  const sent = JSON.parse(body) as { sendId: string; text?: unknown }
  const text = typeof sent.text === 'string' ? sent.text : ''
  const id = decodeURIComponent(MESSAGES.exec(new URL(request.url).pathname)?.[1] ?? '')
  const session = new URL(request.url)
  session.pathname = session.pathname.replace(/\/messages$/, '')
  // Stop: said at once, so a read under way when it comes sends nothing
  // after it (pauseOr sees it only during a pause).
  let stopped = false
  let end = () => {}
  const ended = new Promise<void>(r => { end = () => { stopped = true; r() } })
  let ends = holding.get(id)
  if (!ends) holding.set(id, ends = new Set())
  ends.add(end)
  tellHeld()
  try {
    let last = response
    let wait = askEveryMs
    for (;;) {
      if (await pauseOr(wait, ended)) return last
      const read = await readSession(session, request.headers)
      if (!read) continue
      if ('gone' in read) return last
      const has = pikoHasNamed(sent.sendId, text, read.read)
      if (has) return taken(read.read, text)
      if (has === undefined) return json(409, { title: 'Not sent', status: 409, detail: KEPT_NOT_KNOWN, code: 'kept_not_known' }, 'application/problem+json')
      if (stopped) return last
      const again = await fetch(new Request(request.url, { method: 'POST', headers: request.headers, body })).catch(() => null)
      if (!again) continue
      if (!(await noAnswer(again))) return again
      last = again
      wait = Math.min(wait * 2, LONGEST_ASK_MS)
    }
  } finally {
    ends.delete(end)
    if (!ends.size && holding.get(id) === ends) holding.delete(id)
    tellHeld()
  }
}
