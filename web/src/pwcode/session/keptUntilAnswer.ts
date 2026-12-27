import { steerMayHaveLanded } from '@parallelworks/piko'
import { STUDIO_MACHINE } from '../newChatStart'

/**
 * A message to piko on this computer that got no answer (it takes the
 * connection and answers nothing: stopped, or the computer is loaded) is
 * kept until piko answers again, then sent once.
 *
 * piko's view tries a send again under its name (sendId) while no answer
 * comes, for a minute from its first try. A first try that waits for piko
 * takes half of that, so a silence of a minute ended it, and the view put
 * the words back in the box, not sent. Here such a try is held instead: the
 * session is read every few seconds, and once piko answers, the same
 * request goes again, under the same name. The Studio gives a repeat the
 * answer the first had, one at a time (server-go chat/pwcodesendid.go),
 * and piko answers a name it has as it did the first, so a try that reached
 * piko before it went silent is not taken twice. A refusal that says nothing
 * went (piko not running, say) is not held: its words go back as before.
 * Stop ends what the session holds (endKept): piko's Stop waits for the
 * send it would end, and the words go back, not sent.
 */

/** How often a held send reads its session to learn whether piko answers. */
let askEveryMs = 3000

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

/** Stop: ends each send the session holds; each gives the answer it had.
 *  Whether there was one. */
export function endKept(session: string): boolean {
  const ends = holding.get(session)
  if (!ends?.size) return false
  holding.delete(session)
  for (const end of ends) end()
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

/**
 * The answer to a named message to piko on this computer, held while piko
 * gives none: undefined where it is not such a message or got an answer;
 * else the answer to the same request sent again once piko answers, or the
 * one it had where its session is gone meanwhile.
 */
export async function keptUntilAnswer(request: Request, response: Response): Promise<Response | undefined> {
  const body = bodies.get(request)
  if (body === undefined || !(await noAnswer(response))) return undefined
  const id = decodeURIComponent(MESSAGES.exec(new URL(request.url).pathname)?.[1] ?? '')
  const session = new URL(request.url)
  session.pathname = session.pathname.replace(/\/messages$/, '')
  let end = () => {}
  const ended = new Promise<void>(r => { end = r })
  let ends = holding.get(id)
  if (!ends) holding.set(id, ends = new Set())
  ends.add(end)
  try {
    let last = response
    for (;;) {
      if (await pauseOr(askEveryMs, ended)) return last
      const read = await fetch(new Request(session, { headers: request.headers })).catch(() => null)
      if (read && (read.status === 404 || read.status === 410)) return last
      if (!read?.ok) continue
      const again = await fetch(new Request(request.url, { method: 'POST', headers: request.headers, body })).catch(() => null)
      if (!again) continue
      if (!(await noAnswer(again))) return again
      last = again
    }
  } finally {
    ends.delete(end)
    if (!ends.size && holding.get(id) === ends) holding.delete(id)
  }
}
