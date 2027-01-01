import createClient from 'openapi-fetch'
import { createPwCodeApi, type PwCodePaths } from '@parallelworks/piko'
import { feedSocket } from '../live'
import type { PWCodePlatform } from './platform'
import { clearRefused, ofMachine, setRefused } from './refused'
import { endpointStopOf, sessionKey, setEndpointStop } from './endpoints'
import { refusedSendNow, sendNowMissing } from './session/sendNowSupport'
import { feedClosed, markPikoGone, saysPikoGone, sessionOfPath } from './pikoGoneMark'
import { STUDIO_MACHINE } from './newChatStart'
import { limitRefused } from './pikoLimit'
import { heldAnswer, heldTry, sendOfTry, type TryOf } from './session/heldSends'
import { chatOfSession } from './sessionChat'
import { keepBody, keptUntilAnswer } from './session/keptUntilAnswer'
import { CHAT_GONE, KEPT_IN_EVENT, type KeptIn } from '../chatGone'
import { chatTurned } from '../chatTurn'
import { SCOPE_HEADER, scopeHeaderNow } from './sentScope'

/** The header that names the chat a session request is for. */
const CHAT_HEADER = 'X-Studio-Chat'

/**
 * pw code sessions over @parallelworks/piko, the client PW Code on the web
 * uses. The Studio's server serves the platform's own routes for the
 * viewer's own pw code chats (server-go/internal/chat/pwcodeproxy.go) and
 * sends each on: through ACTIVATE as the viewer for a session on another
 * machine, or to the daemon the Studio reaches for one it drives directly.
 * The event feeds the package opens at /ws/code/..., a session's and the
 * listing's, are the Studio's /api/pwcode-feed/..., where the viewer's
 * sign-in identifies them.
 */
export const pwClient = createClient<PwCodePaths>({ baseUrl: typeof location === 'undefined' ? '' : location.origin })

// The session the Code page has open in its own pane, which the listing
// then has too, in a chat or not.
let openPane = ''
export function setOpenPane(machine: string, session: string): void { openedPane(machine && session ? `${machine}/${session}` : '') }
/** Forgets it, unless another has been opened since. */
export function clearOpenPane(machine: string, session: string): void { if (openPane === `${machine}/${session}`) openedPane('') }
function openedPane(v: string): void {
  if (openPane === v) return
  openPane = v
  tellPane()
}

// The listing's feed, and the pane it was told is open.
let feed: WebSocket | null = null
let told = ''
function tellPane(): void {
  if (feed?.readyState !== WebSocket.OPEN || told === openPane) return
  told = openPane
  feed.send(JSON.stringify({ open: openPane }))
}
// This page's own id for itself, on each session feed it opens: a page
// reopening a feed from a cursor its session's daemon cannot replay from
// is told so once (server-go chat/pwcodefeedtold.go), and another window
// with the same cursor is told too.
const PAGE_ID = Math.random().toString(36).slice(2, 12)
const withPage = (path: string) => (/\/sessions\/[^/]+\/events\?/.test(path) ? `${path}&page=${PAGE_ID}` : path)
function openSocket(path: string): WebSocket {
  if (!path.startsWith('/ws/code/sessions')) {
    const ws = new WebSocket(feedURL(withPage(path)))
    // A session's feed on this computer that closes, having opened, may be
    // piko gone from it: the session is asked once (pikoGoneMark.ts).
    if (path.startsWith(`/ws/code/machines/${STUDIO_MACHINE}/`)) {
      let opened = false
      ws.addEventListener('open', () => { opened = true })
      ws.addEventListener('close', () => { if (opened) feedClosed(path) })
    }
    return ws
  }
  told = openPane
  const ws = feedSocket(feedURL(path) + (openPane ? `&open=${encodeURIComponent(openPane)}` : ''))
  feed = ws
  ws.addEventListener('open', () => { if (feed === ws) tellPane() })
  return ws
}
// A path with a part left unfilled ({machine} with no machine) reaches no
// session: it is sent nowhere, and answered here as a refusal the view says
// in a sentence, as any other.
export const UNFILLED_PATH = 'This was not sent: the page did not know which machine the session is on. Open the chat again and try once more.'
pwClient.use({
  onRequest({ request }) {
    if (!/[{}]|%7[bd]/i.test(new URL(request.url).pathname)) return undefined
    return new Response(JSON.stringify({ title: 'Not sent', status: 400, detail: UNFILLED_PATH, code: 'unfilled_path' }), { status: 400, headers: { 'Content-Type': 'application/problem+json' } })
  },
})

// Each request to a session a chat's view shows names the chat
// (sessionChat.ts); a message to a chat no longer there is kept in a new
// chat (server-go chat/pwcodegonechat.go), which the page opens as for
// one the chat stream kept.
//
// A send (a message or a steer) names the chat it was sent from, fixed as
// the person sent it (heldSends.ts heldWhile), so each of its tries does,
// also one that goes once the chat's view is gone: one queued behind
// another, a steer sent again as a message, a try again while piko
// starts or does not answer. Each try finds its own send by what it
// carries (sendOfTry). An answer that kept it, or said the chat is no
// longer on the Studio, ends that send alone: piko's view would send a
// refused steer again as a message, and try a send again, but nothing
// more of it leaves the page, and each such try is given that answer.
// The sends after it go as they would.
const SESSION_PATH = /^\/api\/code\/machines\/([^/]+)\/sessions\/([^/]+)/
const SEND_PATH = /^\/api\/code\/machines\/([^/]+)\/sessions\/([^/]+)\/(messages|direction)$/
const TAKES_SCOPE = /^\/api\/code\/machines\/[^/]+\/sessions\/[^/]+\/(?:subagents\/[^/]+\/)?(?:messages|direction|direction\/now|commands|plan)$/
// The send each try is of, and its words, by its request as it went. The
// words are read before it goes: a browser gives a request's body once, so
// one that was sent has none to read or clone.
const triesOf = new WeakMap<Request, TryOf>()
const wordsOf = new WeakMap<Request, string>()
async function tryOf(request: Request): Promise<{ send?: TryOf; text?: string }> {
  const m = request.method === 'POST' ? SEND_PATH.exec(new URL(request.url).pathname) : null
  if (!m) return {}
  const body = await request.clone().json().catch(() => null) as { sendId?: unknown; text?: unknown } | null
  const text = typeof body?.text === 'string' ? body.text : undefined
  return { send: sendOfTry(decodeURIComponent(m[1]), decodeURIComponent(m[2]), m[3], typeof body?.sendId === 'string' ? body.sendId : '', text ?? ''), text }
}
pwClient.use({
  async onRequest({ request }) {
    const m = SESSION_PATH.exec(new URL(request.url).pathname)
    if (!m) return undefined
    const { send, text } = await tryOf(request)
    if (send?.ended) return new Response(send.ended.body, { status: send.ended.status, headers: { 'Content-Type': 'application/problem+json' } })
    const chat = send?.chat ?? chatOfSession(decodeURIComponent(m[1]), decodeURIComponent(m[2]))
    if (!chat) return undefined
    const headers = new Headers(request.headers)
    headers.set(CHAT_HEADER, chat)
    // What starts or steers a turn carries the chat's Scope as the person
    // had it when they sent it (sentScope.ts).
    if (request.method === 'POST' && TAKES_SCOPE.test(new URL(request.url).pathname)) headers.set(SCOPE_HEADER, send?.scope ?? scopeHeaderNow())
    const named = new Request(request, { headers })
    if (send) triesOf.set(named, send)
    if (text !== undefined) wordsOf.set(named, text)
    return named
  },
  async onResponse({ request, response }) {
    const send = triesOf.get(request)
    const from = request.headers.get(CHAT_HEADER)
    if (response.status !== 404 || !from) {
      send?.answered(response.ok)
      // A message or steer the Studio kept in the chat as it went to piko.
      if (response.ok && from && request.method === 'POST' && SEND_PATH.test(new URL(request.url).pathname)) chatTurned(from)
      return undefined
    }
    const p = await response.clone().json().catch(() => null) as { keptIn?: unknown; detail?: unknown } | null
    const kept = typeof p?.keptIn === 'string' && !!p.keptIn && typeof p.detail === 'string' && !!p.detail
    send?.answered(false, kept || p?.detail === CHAT_GONE ? { status: response.status, body: await response.clone().text() } : undefined)
    if (kept) {
      const text = wordsOf.get(request)
      const detail: KeptIn = { from, to: p!.keptIn as string, said: p!.detail as string, ...(text !== undefined ? { text } : {}) }
      window.dispatchEvent(new CustomEvent(KEPT_IN_EVENT, { detail }))
    }
    return undefined
  },
})

pwClient.use({
  onRequest({ request }) {
    const url = new URL(request.url)
    if (!openPane || request.method !== 'GET' || url.pathname !== '/api/code/sessions') return undefined
    url.searchParams.set('open', openPane)
    return new Request(url, request)
  },
})

// A command typed in the session's composer reads the session's palette
// first, and the package sends the line as a message when the palette
// comes back empty: "/plan ..." then reached the session as text, which it
// refuses. A palette that could not be read fails the command instead, with
// the Studio's reason (the session not taken up yet, say), and the line
// stays in the composer to send again.
pwClient.use({
  async onResponse({ request, response }) {
    if (response.ok || request.method !== 'GET' || !/\/sessions\/[^/]+\/palette$/.test(new URL(request.url).pathname)) return undefined
    const p = await response.clone().json().catch(() => null) as { detail?: string; error?: string } | null
    throw new Error(p?.detail ?? p?.error ?? `The session's commands could not be read (${response.status}). Try again in a moment.`)
  },
})

// A message the chat's session view sends is kept in the browser from its
// first try until its send ends, so a page closed meanwhile does not lose
// it (session/heldSends.ts).
pwClient.use({
  async onRequest({ request }) { await heldTry(request); return undefined },
  async onResponse({ request, response }) { await heldAnswer(request, response); return undefined },
})

// A relayed chat whose session another pw code had open on its host moved
// to that pw code as the view read it (server-go chat/pwcodehost.go), or a
// chat's session was no longer on its machine (chat/pwcodegone.go): the
// chat reads its link again, and its view follows the machine it is on now,
// or gives way to the chat's own thread and the line that says why.
pwClient.use({
  onResponse({ request, response }) {
    const moved = response.headers.get('X-Studio-Chat-Moved')
    const session = /\/sessions\/([^/]+)/.exec(new URL(request.url).pathname)?.[1]
    if (moved && session) window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: moved, session: decodeURIComponent(session) } }))
    return undefined
  },
})

// piko gone from this computer (server-go pwcode.PikoGone): its chats say
// so in their own line and ask piko nothing more until pw is back
// (pikoGone.tsx).
pwClient.use({
  async onResponse({ request, response }) {
    if (response.status !== 503) return undefined
    // Of the session it is said for: another daemon may answer its own.
    const session = sessionOfPath(new URL(request.url, location.origin).pathname)
    if (!session) return undefined
    const p = await response.clone().json().catch(() => null)
    if (saysPikoGone(p)) markPikoGone({ session })
    return undefined
  },
})

// A send on an endpoint that stopped (server-go pwcode/endpointurl.go): its
// address changed in piko's list, or the endpoint is gone from it. The
// chat that has the session says so over its composer.
pwClient.use({
  async onResponse({ request, response }) {
    if (response.status !== 409) return undefined
    const session = /\/sessions\/([^/]+)/.exec(new URL(request.url).pathname)?.[1]
    if (!session) return undefined
    const p = await response.clone().json().catch(() => null) as Parameters<typeof endpointStopOf>[0]
    const stop = endpointStopOf(p)
    if (stop) setEndpointStop(sessionKey(decodeURIComponent(session)), stop)
    return undefined
  },
})

// A session refused for the ACTIVATE platform its machine's pw code runs
// on: the view offers to restart it there (PWCodeSession).
pwClient.use({
  async onResponse({ request, response }) {
    const machine = /\/machines\/([^/]+)\/sessions\//.exec(new URL(request.url).pathname)?.[1]
    if (!machine) return undefined
    const key = ofMachine(decodeURIComponent(machine))
    if (response.ok) clearRefused(key)
    else if (response.status === 409) {
      const p = await response.clone().json().catch(() => null) as { platform?: PWCodePlatform } | null
      if (p?.platform) setRefused(key, p.platform)
    }
    return undefined
  },
})

// A mode refused at piko's limit on this computer as piko gave it then
// (server-go chat/pwcodelimitnow.go): the list narrows to it at once, and
// the open chat reads its machine again (pikoLimit.ts).
pwClient.use({
  async onResponse({ response }) {
    if (response.status !== 409) return undefined
    const p = await response.clone().json().catch(() => null) as { pikoLimit?: unknown } | null
    if (p && 'pikoLimit' in p) limitRefused(p.pikoLimit)
    return undefined
  },
})

// Send now on a machine whose piko predates it: no such route there, so a
// 404. The view says why in a sentence and offers it there no more
// (session/sendNowSupport.ts).
pwClient.use({
  async onResponse({ request, response }) {
    if (request.method !== 'POST' || response.status !== 404) return undefined
    const machine = /\/machines\/([^/]+)\/sessions\/[^/]+(?:\/subagents\/[^/]+)?\/direction\/now$/.exec(new URL(request.url).pathname)?.[1]
    if (!machine) return undefined
    const p = await response.clone().json().catch(() => null) as { code?: string } | null
    if (!sendNowMissing(response.status, p?.code)) return undefined
    const detail = refusedSendNow(decodeURIComponent(machine))
    return new Response(JSON.stringify({ title: 'Send now unavailable', status: 404, detail, code: 'send_now_unsupported' }), { status: 404, headers: { 'Content-Type': 'application/problem+json' } })
  },
})

// A message to piko on this computer that got no answer is held until
// piko answers, then sent once under its name (session/keptUntilAnswer.ts).
// Last, so it has each try as it went, and its answer is the one the
// middlewares above are given.
pwClient.use({
  async onRequest({ request }) { await keepBody(request); return undefined },
  async onResponse({ request, response }) { return keptUntilAnswer(request, response) },
})

/** The Studio's address for a feed the package names by its platform path. */
export function feedURL(path: string, origin = location.origin): string {
  return origin.replace(/^http/, 'ws') + '/api/pwcode-feed' + path.replace(/^\/ws\/code/, '')
}

// As PW Code on the web reads a session: the transcript's end first, and
// its images by ref, each loaded as it is drawn (the Studio passes the
// session's images on, pictures only).
export const pwCode = createPwCodeApi(pwClient, {
  openSocket,
  hidden: () => document.hidden,
  // What streamed into a hidden page, applied about once a second there, is
  // drawn at once as the page is seen again.
  whenShown: shown => {
    const seen = () => { if (!document.hidden) shown() }
    document.addEventListener('visibilitychange', seen)
    return () => document.removeEventListener('visibilitychange', seen)
  },
  previewsByRef: true,
  transcriptEndFirst: true,
})

/** Moves the chat to the session its session was cleared into (/clear, here
 *  or wherever the session is directed from), and has the chat read its
 *  link again. */
export async function followCleared(conversationId: string, session: string): Promise<void> {
  const r = await fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/follow`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ session }),
  })
  if (!r.ok) {
    const p = await r.json().catch(() => null) as { detail?: string; error?: string } | null
    throw new Error(p?.detail ?? p?.error ?? `The chat could not follow the cleared session (${r.status}).`)
  }
  window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId, session } }))
}

/** The machine id a chat's session is shown under: its platform machine
 *  for a relayed session, else the Studio's own (directMachine). */
export function sessionMachine(link: { relay?: boolean; machine?: string }): string {
  return link.relay && link.machine ? link.machine : 'studio'
}
