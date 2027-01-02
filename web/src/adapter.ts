import { linkHeard, modelFound, modelHeard, noneRuns, replyBegan, type GeneratingModel, type ModelWait } from './modelWait'
import { refreshNotices, setReplying } from './notices'
import { SIGNIN_EVENT } from './pwcode/signIn'
import { canRestart, type PWCodePlatform } from './pwcode/platform'
import { clearRefused, ofChat, setRefused } from './pwcode/refused'
import { setPikoMissing } from './pwcode/pikoMissing'
import { setUnsent } from './pwcode/unsent'
import { attachmentDownloadUrl, openAttachment } from './chatAttachments'
import type { Allocation, ChatAdapter, GeneratingReply, ModelsList, StreamCompletion } from '@parallelworks/ui/ai'
import { aiAllocations, allocationProblem, type PwCodeAllocationProblem } from '@parallelworks/piko'
import { toast } from '@parallelworks/ui'
import { SIGN_IN_TO_CHAT } from './signIn'
import { forgetChat, readChat, takeReadAhead } from './chatRecord'
import { setCacheViewer } from './viewerCache'
import { getChatLibrary, getEffort, getLabelScope, getLastEngine, getPersona, hasEffort, knowEngine, setEffort } from './labelScope'
import { GOES_TO, GOES_TO_SESSION } from './chatLinks'
import { availabilityMark, fetchModels, unmarkedModelId } from './api'
import { setListingPartial } from './components/ModelNotOffered'
import { firstMessagePick } from './pwcode/newChatPick'
import { handFirstMessage } from './pwcode/firstMessage'
import { holdModels, modelHeld, PWCODE_MODEL, pwCodeStandsIn } from './pwcode/ownModel'
import { firstMessageStart } from './pwcode/newChatStart'
import { askedAgent, askedEngine, knownEngine, newConversation, pwcodeAnswers } from './chatEngine'
import { CHAT_GONE, chatGoneFromList, chatRequestError, KEPT_IN_EVENT, type KeptIn } from './chatGone'
import { chatMade } from './pwcode/session/carryComposer'
import { firstFromStart, forgetSoon, keptFromStart, madeFromStart } from './chat/startDraft'
import { failedByResult, foldRecovered, recoveryTracker } from './recoveredSteps'
import { withStepOutcomes } from './pwcode/stepFailed'
import { endpointStopOf, setEndpointStop } from './pwcode/endpoints'
import { markPikoGone, saysPikoGone } from './pwcode/pikoGoneMark'
import { limitRefused } from './pwcode/pikoLimit'
import { chatTurned } from './chatTurn'
import { chatTitleFor } from './chatTitle'
import { rememberToolCommands, rememberToolListing, rememberToolHits } from './components/GufiCommands'

// pw code stood in for the models last listed.
let stoodIn = false

async function listModels(): Promise<ModelsList> {
  // The shared request is typed loosely; the package's own types apply here.
  const data = await fetchModels().catch(e => {
    if (pwCodeStandsIn() || stoodIn || modelHeld()) return {}
    throw e
  }) as unknown as Partial<ModelsList>
  stoodIn = !data.models?.length && pwCodeStandsIn()
  // A new pw code chat with no model takes no message: the package keeps its
  // box closed while none is listed. pw code's own picker lists them still.
  if (holdModels((data.models ?? []) as ModelsList['models'])) return { models: [], unreachableSessions: [], providerIssues: [] }
  if (stoodIn) return { models: [PWCODE_MODEL] as ModelsList['models'], unreachableSessions: [], providerIssues: [] }
  // The server marks models whose most recent call failed (an expired
  // provider key fails at call time while listing fine). The picker
  // component is upstream, so the signal rides the display name; it
  // disappears on the first successful call.
  // A model kept while its list cannot be read says so the same way.
  // A model whose provider refused the test request is marked on its id as
  // well; it is listed by its own id, the mark in its name, so a chat on it
  // keeps it and a message still goes to it.
  const models = (data.models ?? []).map(m => {
    const mark = availabilityMark(m.id)
    if (mark) {
      const id = unmarkedModelId(m.id)
      return { ...m, id, name: m.name && availabilityMark(m.name) ? m.name : `${m.name || id}${mark}` }
    }
    return (m as { notAnswering?: boolean }).notAnswering ? { ...m, name: `${m.name || m.id} · not answering now` }
      : (m as { callable?: boolean }).callable === false ? { ...m, name: `${m.name || m.id} · last call failed` } : m
  })
  setListingPartial(!!(data as { partial?: string }).partial)
  // A session whose models are kept (marked as not answering) is shown by
  // them, under its own heading: the picker's "Not responding" heading for
  // it as well would name it twice, the first with nothing under it.
  const kept = new Set((data.models ?? []).filter(m => (m as { notAnswering?: boolean }).notAnswering)
    .map(m => /^session:([^/]+)\//.exec(m.id)?.[1]).filter(Boolean))
  const unreachableSessions = (data.unreachableSessions ?? []).filter(s => {
    const x = s as { owner?: unknown; name?: unknown }
    return !kept.has(`${String(x.owner)}:${String(x.name)}`)
  })
  return { models, unreachableSessions, providerIssues: data.providerIssues ?? [] }
}

/** Stream one completion from the server's tool-loop endpoint over SSE. */
const CUT_OFF = 'The reply was cut off before it arrived, for example by a restart of the Studio. Retry sends the message again.'
/** The same, after some of the reply had come. */
const CUT_SHORT = 'The reply was cut off before it ended, for example by a restart of the Studio. Retry sends the message again.'
/** The connection dropped and the Studio did not answer since: whether the
 *  reply runs on is not known, so nothing says Retry sends it. */
const STUDIO_LOST = 'The connection to the Studio was lost. Open this chat again to see the reply.'
/** How long a cut reply asks the Studio whether it still writes it, once a
 *  second, before it says the connection was lost. */
const ASK_AGAIN_MS = 20_000
/** The connection dropped while the reply runs on in the Studio. */
const RUNS_ON = 'The connection to the reply was lost, but the Studio is still writing it. Open this chat again to follow it.'
/** A reply the chat stores, as a stream's end gives it. */
interface StoredReply { content: string; messageId: string; finishReason: string | null; model: string | null; reasoning: string }

/** The chat's stored reply to message `to` that this stream wrote: one
 *  stored at or after `since`, the second the Studio answered the stream
 *  (its Date header), since an older reply to the same message was stored
 *  before it. Without that second, one that goes on from `shown`, what the
 *  page had shown of it. Null where there is none, or the chat was not read. */
async function storedReply(id: string, to: string | undefined, since: number, shown: string): Promise<StoredReply | null> {
  if (!to) return null
  const dated = Number.isFinite(since)
  if (!dated && !shown) return null
  const c = await fetch(`/api/chat/conversations/${encodeURIComponent(id)}`).then(r => (r.ok ? r.json() : null)).catch(() => null) as { messages?: { id?: string; role?: string; parentId?: string | null; content?: string | null; finishReason?: string; model?: string | null; reasoning?: string; timestamp?: string }[] } | null
  const ours = (x: { content?: string | null; timestamp?: string }) => dated
    ? Date.parse(x.timestamp ?? '') >= since
    : typeof x.content === 'string' && x.content.startsWith(shown)
  const m = [...(c?.messages ?? [])].reverse().find(x => x.role === 'assistant' && x.parentId === to && ours(x))
  if (!m?.id) return null
  window.dispatchEvent(new CustomEvent('ade:chat-answered', { detail: { conversationId: id } }))
  return { content: m.content ?? '', messageId: m.id, finishReason: m.finishReason || 'stop', model: m.model ?? null, reasoning: m.reasoning ?? '' }
}

/** A piko message whose start ended without a session (server-go chat,
 *  pwcodestarting.go): it is kept unsent, and Retry sends it. */
const PIKO_NOT_TAKEN = 'piko did not take the message. Retry sends it again.'

/** The page's connection to a new piko chat's first message dropped while
 *  the Studio still sends it (server-go chat, pwcodestarting.go): the
 *  chat waits for its session, as the stream would have said it, and then
 *  shows it and piko at work, as when the stream stays. Ends with an abort
 *  (no error card) once it is there, with PIKO_NOT_TAKEN where the start
 *  ended without one. */
async function pikoTakesOver(id: string, signal?: AbortSignal): Promise<never> {
  const until = Date.now() + 10 * 60_000
  while (Date.now() < until) {
    if (signal?.aborted) break
    const c = await fetch(`/api/chat/conversations/${encodeURIComponent(id)}`).then(r => (r.ok ? r.json() : null)).catch(() => null) as { pwcode?: { session?: string; url?: string; model?: string; endpoint?: string } } | null
    const link = c?.pwcode
    if (link?.session) {
      pwcodeAnswers(id)
      window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: id, session: link.session, url: link.url, model: link.model, ...(link.endpoint ? { endpoint: link.endpoint } : {}) } }))
      window.dispatchEvent(new CustomEvent('ade:chat-answered', { detail: { conversationId: id } }))
      break
    }
    if (!(await replyRunning(id).catch(() => ({ piko: true })))) {
      window.dispatchEvent(new CustomEvent('ade:chat-answered', { detail: { conversationId: id } }))
      throw new Error(PIKO_NOT_TAKEN)
    }
    await new Promise(r => setTimeout(r, 500))
  }
  throw new DOMException('piko answers in its session', 'AbortError')
}

/** The conversation's effort; a conversation without one yet (a new
 *  chat's first turn) takes the last one chosen and keeps it from then on. */
function effortFor(conversationId: string | undefined): string {
  const e = getEffort(conversationId)
  if (conversationId && !hasEffort(conversationId)) setEffort(e, conversationId)
  return e
}

/** fromStart: the first message of a chat made from the start screen,
 *  whose words are the chat's once the stream opens (chat/startDraft.ts). */
const readReply = async (req: Parameters<StreamCompletion>[0], handlers: Parameters<StreamCompletion>[1], signal?: AbortSignal, fromStart = false): ReturnType<StreamCompletion> => {
  setUnsent(req.conversationId, '')
  const heard = (phase: ModelWait['phase'], piko = false) => { if (req.conversationId) modelHeard(req.conversationId, phase, piko) }
  const res = await fetch('/api/chat/stream', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      // pw code standing in for a model is none of the Studio's.
      model: req.model === PWCODE_MODEL.id ? '' : req.model,
      messages: req.messages,
      conversationId: req.conversationId,
      userMessageId: req.userMessageId,
      parentMessageId: req.parentMessageId ?? null,
      // The failed message a Retry at the end of the chat stands for.
      retryOf: req.retryOf ?? null,
      allocation: req.allocation ?? null,
      labelScope: getLabelScope(),
      library: getChatLibrary(),
      agent: getPersona(),
      effort: effortFor(req.conversationId) || null,
      // What answers is the conversation's, which the server keeps; the
      // last choice made here is for a chat nothing has answered yet.
      newChatEngine: getLastEngine() || null,
      // What answers this chat as the page knows it: the Studio reads it
      // only for a chat no longer there, whose message a new chat keeps.
      chatEngine: knownEngine(req.conversationId) || null,
      // A chat started from the Library is pw code's, or says why not.
      ...askedEngine(req.conversationId),
      // The way an outside harness works in this chat, where one answers.
      ...askedAgent(req.conversationId),
      // The model a new pw code chat was set to before its first message;
      // the server uses it only when this message makes the session.
      ...firstMessagePick(req.conversationId),
      // Where it was set to start, the same way.
      ...firstMessageStart(req.conversationId),
      // The session's view runs the command a chat starts with.
      opensSession: true,
      tools: req.tools,
      // The user's answer to a call held for approval; the server runs what
      // it held for that call, never what the request says to run.
      ...(req.resume ? { resume: req.resume } : {}),
    }),
    signal,
  })
  // The second the Studio answered: a reply to this message stored at or
  // after it is this stream's (storedReply).
  const since = Date.parse(res.headers?.get('Date') ?? '')
  if (!res.ok || !res.body) throw new Error(await streamRefusal(res, req.conversationId))
  // The Studio keeps the message from here, sent or not.
  if (fromStart) {
    const last = [...req.messages].reverse().find(m => m.role === 'user')
    if (typeof last?.content === 'string') keptFromStart(last.content)
  }

  let content = ''
  let reasoning = ''
  let finishReason: string | null = null
  let model: string | null = null
  let messageId = `local-${Date.now()}`
  let errorMessage: string | null = null
  // The Studio answered in piko's place because piko is not installed.
  let notInstalled = false
  // Set once pw code answers: Stop then interrupts its turn as well.
  let pwcodeSession = ''
  // The outside harness that answers, once it does.
  let harness = ''
  const interruptPWCode = () => {
    if (pwcodeSession && req.conversationId) {
      void fetch(`/api/chat/pwcode/${encodeURIComponent(req.conversationId)}/interrupt`, { method: 'POST' }).catch(() => {})
    }
  }
  signal?.addEventListener('abort', interruptPWCode, { once: true })
  // A failed step a later call recovers is settled when that call ends.
  const recovery = recoveryTracker()

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  const handleBlock = (block: string) => {
    let event = 'message'
    let data = ''
    for (const line of block.split('\n')) {
      if (line.startsWith('event:')) event = line.slice(6).trim()
      else if (line.startsWith('data:')) data += line.slice(5).trim()
    }
    if (!data) return
    let payload: any
    try { payload = JSON.parse(data) } catch { return }
    switch (event) {
      case 'content':
        content += payload.text
        if (pwcodeSession) heard('writes')
        handlers.onContent(payload.text)
        break
      case 'reasoning':
        reasoning += payload.text
        if (pwcodeSession) heard('thinks')
        handlers.onReasoning?.(payload.text)
        break
      case 'model':
        // What the Studio waits for, where the reply shows nothing (modelWait.ts).
        heard(payload.phase)
        break
      case 'tool':
        if (pwcodeSession) heard('writes')
        // Tool activity streams as structured part deltas; the package
        // renders them as tool blocks (running → resolved) in the thread.
        if (payload.phase === 'call') {
          recovery.start(payload.id ?? payload.name, payload.name, payload.args ?? '')
          handlers.onPart?.({
            type: 'tool_start',
            id: payload.id ?? payload.name,
            name: payload.name,
            args: payload.args ?? '',
          })
        } else if (payload.phase === 'wait') {
          // Held for the user's approval; an approval event follows.
          handlers.onPart?.({ type: 'tool_wait', id: payload.id })
        } else {
          // The GUFI commands the call ran and the folder it listed, which
          // the package's part does not carry; the tool's block reads them
          // by the call's id.
          if (payload.id && Array.isArray(payload.gufi)) rememberToolCommands(payload.id, payload.gufi)
          if (payload.id && Array.isArray(payload.listing?.entries)) rememberToolListing(payload.id, payload.listing)
          if (payload.id && Array.isArray(payload.hits?.entries)) rememberToolHits(payload.id, payload.hits)
          handlers.onPart?.({
            type: 'tool_end',
            id: payload.id ?? payload.name,
            result: payload.summary ?? '',
            isError: !!payload.error,
          })
          for (const r of recovery.end(payload.id ?? payload.name, payload.summary ?? '', !!payload.error)) {
            handlers.onPart?.({ type: 'tool_end', id: r.id, result: r.result, isError: false })
          }
        }
        break
      case 'approval':
        // A call the server holds until the user answers it; the package
        // draws the request and sends the answer back as req.resume.
        if (payload.approval?.id) handlers.onPart?.({ type: 'approval_request', approval: payload.approval })
        break
      case 'pwcode':
        // pw code answers: its session, and where PW Code on the web shows it.
        pwcodeSession = String(payload.session ?? '')
        heard('asked', true)
        clearRefused(ofChat(req.conversationId))
        if (req.conversationId) pwcodeAnswers(req.conversationId)
        window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: req.conversationId, ...payload } }))
        break
      case 'harness':
        // An outside harness answers: the chat is its from here on.
        harness = String(payload.id ?? '')
        if (req.conversationId && harness) knowEngine(req.conversationId, harness)
        break
      case 'pwcode_first':
        // The session is there, and the message is its view's to run.
        if (req.conversationId) handFirstMessage(req.conversationId, { text: String(payload.text ?? ''), refused: String(payload.refused ?? '') })
        break
      case 'pwcode_approval':
      case 'pwcode_approval_resolved':
        // pw code asks before a command; the chat's approval bar answers.
        window.dispatchEvent(new CustomEvent(event === 'pwcode_approval' ? 'ade-pwcode-approval' : 'ade-pwcode-approval-resolved', { detail: payload }))
        break
      case 'pwcode_fallback':
        // The Studio answered, and the chat goes on with it.
        if (req.conversationId) knowEngine(req.conversationId, 'studio')
        // pw code could not reach the Studio's tools, so the Studio
        // answers this message; the chat says why.
        window.dispatchEvent(new CustomEvent('ade-pwcode-fallback', { detail: payload }))
        break
      case 'engine_fallback':
        // pw code is not for this person here: the Studio answers,
        // and the chat is its own from this reply on. The server stores a
        // note after the reply, which the chat reads once the reply ends.
        if (req.conversationId) knowEngine(req.conversationId, 'studio')
        window.dispatchEvent(new CustomEvent('ade:engine-fallback', { detail: { conversationId: req.conversationId, note: payload.note } }))
        // piko not installed here: Install piko at the top of the chat (pikoMissing.tsx).
        if (payload.install === true) { notInstalled = true; setPikoMissing(req.conversationId, true) }
        break
      case 'steer':
        // The running reply took a message queued during it (SteerBridge).
        window.dispatchEvent(new CustomEvent('ade-steer-applied', { detail: String(payload.id ?? '') }))
        break
      case 'steer_refused':
        // The running reply did not take one, which goes after it as its
        // own message (SteerBridge), with why.
        window.dispatchEvent(new CustomEvent('ade-steer-refused', { detail: { id: String(payload.id ?? ''), why: String(payload.why ?? '') } }))
        break
      case 'done':
        finishReason = payload.finishReason ?? 'stop'
        // A reply pw code or an outside harness did not give is the Studio's.
        if (req.conversationId && !pwcodeSession && !harness && !errorMessage) knowEngine(req.conversationId, 'studio')
        if (!errorMessage) { clearRefused(ofChat(req.conversationId)); if (!notInstalled) setPikoMissing(req.conversationId, false) }
        if (req.conversationId) window.dispatchEvent(new CustomEvent('ade:chat-answered', { detail: { conversationId: req.conversationId } }))
        model = payload.model ?? null
        if (payload.messageId) { messageId = payload.messageId; handlers.onMessageId?.(payload.messageId) }
        break
      case 'pwcode_endpoint_key':
        // piko has no key for the chat's endpoint: the way to give it again
        // is over the composer (EndpointStopNotice).
        if (payload.name) setEndpointStop(req.conversationId, { kind: 'noKey', name: String(payload.name), ours: !!payload.ours, message: String(payload.message ?? ''), ...(payload.refused ? { refused: true } : {}), ...(payload.older ? { older: true } : {}) })
        break
      case 'pwcode_signin':
        // pw code there is not signed in to ACTIVATE: the chat says what to
        // do, with Check again (PWCodeSignInNotice).
        window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: req.conversationId, signIn: payload.signIn } }))
        break
      case 'error':
        errorMessage = payload.message ?? 'stream error'
        // piko gone from this computer: the chat's line says it (pikoGone.tsx).
        if (saysPikoGone(payload)) markPikoGone({ conversation: req.conversationId })
        // piko not installed here: Install piko at the top of the chat (pikoMissing.tsx).
        if (payload.install === true) setPikoMissing(req.conversationId, true, true)
        // What ssh said of a machine that took no connection.
        if (payload.detail) setUnsent(req.conversationId, String(payload.detail))
        if (payload.signIn) {
          // Not sent: pw code there is not signed in. The steps are over
          // the composer; the error says it in a line.
          errorMessage = String(payload.message ?? '').split(/\n\s*\n/)[0] || errorMessage
          window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: req.conversationId, signIn: payload.signIn } }))
        }
        {
          // Not sent: the chat's endpoint moved in piko's list, or its
          // daemon found a sign-in (EndpointStopNotice).
          const stop = endpointStopOf(payload)
          if (stop) setEndpointStop(req.conversationId, stop)
        }
        if (payload.platform) {
          // Not sent: pw code there is not on this Studio's platform. The
          // restart is over the composer (PWCodePlatformNotice).
          const platform = payload.platform as PWCodePlatform
          setRefused(ofChat(req.conversationId), platform)
          if (canRestart(platform)) errorMessage = `${errorMessage} Restart piko below, then try again.`
        }
        // Not sent: a mode above piko's limit on this computer as piko gave
        // it then. The list narrows to it at once (pikoLimit.ts).
        if ('pikoLimit' in payload) limitRefused(payload.pikoLimit)
        if (payload.kind === 'credential') {
          window.dispatchEvent(new CustomEvent('ade-credential-error', { detail: errorMessage }))
        }
        break
    }
  }
  // The connection ended before the reply did. The Studio is asked whether
  // it still writes it, again for a while where it does not answer (the
  // network itself dropped), and only one that answers that nothing runs
  // gives the message Retry. A reply that runs on is followed (piko's,
  // until its session is there) or said to run on; one stored already
  // (it ended while the page was away) is the reply.
  const cutOff = async (): Promise<StoredReply> => {
    const id = req.conversationId
    if (!id) throw new Error(content ? CUT_SHORT : CUT_OFF)
    heard('none')
    const until = Date.now() + ASK_AGAIN_MS
    let running: Awaited<ReturnType<typeof replyRunning>> | undefined
    for (;;) {
      if (signal?.aborted) throw new DOMException('stopped', 'AbortError')
      running = await replyRunning(id).catch(() => undefined)
      if (running !== undefined || Date.now() >= until) break
      await new Promise(r => setTimeout(r, 1000))
    }
    if (running === undefined) throw new Error(STUDIO_LOST)
    if (running?.piko) return pikoTakesOver(id, signal)
    if (running) throw new Error(RUNS_ON)
    // Stored meanwhile, shown in part or not at all (a laptop closed while
    // a long tool step ran): the reply, with no Retry.
    const stored = await storedReply(id, req.userMessageId, since, content)
    if (stored) return stored
    throw new Error(content ? CUT_SHORT : CUT_OFF)
  }
  let cut: StoredReply | null = null
  // The server keeps the person's message before the stream's first word.
  let turned = false
  for (;;) {
    let chunk: ReadableStreamReadResult<Uint8Array>
    try { chunk = await reader.read() } catch (e) {
      // Stop aborts the read; anything else is the connection dropping,
      // which after the stream's last word (done or error) ends nothing.
      if (signal?.aborted) throw e
      if (finishReason || errorMessage) break
      cut = await cutOff()
      break
    }
    const { done, value } = chunk
    if (req.conversationId) linkHeard(req.conversationId)
    if (!turned && req.conversationId) { turned = true; chatTurned(req.conversationId) }
    if (done) break
    buf += decoder.decode(value, { stream: true })
    let sep
    while ((sep = buf.indexOf('\n\n')) >= 0) {
      handleBlock(buf.slice(0, sep))
      buf = buf.slice(sep + 2)
    }
  }
  if (!cut && buf.trim()) handleBlock(buf)
  if (errorMessage && !content) throw new Error(errorMessage)
  // The server ends every turn with done or error. A stream that closed with
  // neither was cut off (the Studio restarted, the network dropped), however
  // much of the reply came: the Linux app's WebKitGTK ends the read cleanly
  // where the connection dropped mid-body, as other browsers fail it. An
  // error here gives the message the chat's Retry button.
  if (!cut && !finishReason && !errorMessage && !signal?.aborted) cut = await cutOff()
  if (cut) {
    // The stored reply, with no error card.
    content = cut.content
    messageId = cut.messageId
    finishReason = cut.finishReason
    model = cut.model
    reasoning = cut.reasoning || reasoning
    handlers.onMessageId?.(messageId)
  }
  // Stopped from another page (or past the Studio's limit) before a word:
  // as on the page that pressed Stop, nothing more is said of it.
  if (finishReason === 'stopped' && !content) throw new DOMException('stopped', 'AbortError')
  // The package labels a reply with the picker's model when that model
  // takes the Responses API, and with the model the stream reports
  // otherwise. A reply pw code wrote is labelled with pw code's model, as
  // it is stored ("pw code · claude-code/haiku"), so the request is told
  // it did not use the Responses API, which it never does here. An
  // outside harness's reply is labelled the same way.
  if ((pwcodeSession || harness) && model) req.useResponses = false

  return {
    content,
    messageId,
    toolCalls: [],
    finishReason,
    model,
    reasoning,
    responsesOutput: [],
  }
}

/** A reply, with its chat marked as being answered until it ends. */
const streamFromServer: StreamCompletion = async (req, handlers, signal) => {
  const id = req.conversationId
  const fromStart = firstFromStart(id)
  if (id) setReplying(id, true)
  const ended = id ? replyBegan(id) : undefined
  try {
    return await readReply(req, handlers, signal, fromStart)
  } finally {
    if (id) setReplying(id, false)
    ended?.()
    refreshNotices()
    if (fromStart) forgetSoon()
  }
}

async function json<T>(res: Response): Promise<T> {
  if (!res.ok) throw chatRequestError(res.status, await res.text())
  return res.json()
}

/** Chat-rail ownership filter. In a shared deployment every user sees the
 *  same server-side history; the rail can show all of it or only the
 *  viewer's own (and one with no owner that is theirs to change). Module state so
 *  the adapter's list() can consult it without prop plumbing. */
// Defaults to 'mine': the rail is personal working space, so the default
// hides the chats that are not the viewer's to change; the pill widens the
// view.
let chatFilter: 'all' | 'mine' = (localStorage.getItem('ade-chat-filter') as 'all' | 'mine') || 'mine'
let viewerUsername = ''
export function setChatListFilter(f: 'all' | 'mine'): void {
  chatFilter = f
  // A storage that is full or off keeps the choice for this page only.
  try { localStorage.setItem('ade-chat-filter', f) } catch { /* full or off */ }
}
export function getChatListFilter(): 'all' | 'mine' { return chatFilter }
export function setViewerUsername(u: string): void {
  viewerUsername = u
  setCacheViewer(u)
}

interface OwnedSummary { id: string; title?: string; owner?: string | null; isOwner?: boolean }
function decorateConversations<T extends OwnedSummary>(rows: T[]): T[] {
  return rows
    .filter(c => chatFilter === 'all' || isOwnConversation(c))
    .map(c => c.owner && viewerUsername && c.owner !== viewerUsername
      ? { ...c, title: `${c.title ?? 'Untitled'} (${c.owner})` }
      : c)
}

/** Whether the viewer may delete a conversation: their own, or one with no
 *  owner that the server says is theirs to change (an administrator's, with
 *  sign-in). The server applies the same rule. */
export function isOwnConversation(c: { owner?: string | null; isOwner?: boolean }): boolean {
  if (!c.owner) return c.isOwner !== false
  return !viewerUsername || c.owner === viewerUsername
}

/** Deletes many conversations in one request; ids the viewer may not
 *  delete come back as skipped. */
export async function deleteConversations(ids: string[]): Promise<{ deleted: string[]; skipped: string[] }> {
  return fetch('/api/chat/conversations/delete', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids }),
  }).then(r => json<{ deleted: string[]; skipped: string[] }>(r))
}

interface NoteMessage { id: string; role?: string; error?: string; install?: boolean; content?: string | null; finishReason?: string; stopped?: boolean; parts?: { kind?: string; id?: string; name?: string; args?: string; status?: string; result?: string }[] }

/** The note that opens a chat continued from a pw code session says where
 *  it came from; it is not a reply, so it has nothing to regenerate. The
 *  chat shows Regenerate on every assistant message, so its link to the
 *  Code page is marked here (the Code page reads only machine and session) and
 *  styles.css hides Regenerate in the message holding that link. Notes
 *  saved before this are marked too. */
export const CONTINUED_NOTE_MARK = 'note=continued'
// It also marks a stored call that failed as failed, a piko step by
// piko's words (pwcode/stepFailed.ts), settles the failed steps a later
// call recovered (recoveredSteps.ts),
// and marks a reply ended by Stop as stopped.
export function markNotes<T extends { id?: string; messages?: NoteMessage[] }>(c: T): T {
  for (const m of c.messages ?? []) {
    if (Array.isArray(m.parts)) m.parts = foldRecovered(failedByResult(withStepOutcomes(m.parts)))
    // A reply ended by Stop is stored so; the chat marks it Stopped.
    if (m.finishReason === 'stopped') m.stopped = true
    if (m.id.startsWith('note-continued-') && m.content && !m.content.includes(CONTINUED_NOTE_MARK)) {
      m.content = m.content.replace('](#view=code?', `](#view=code?${CONTINUED_NOTE_MARK}&`)
    }
    // Where its messages go follows what answers the chat (chatLinks.tsx).
    if (m.id.startsWith('note-continued-') && c.id && m.content?.includes(` ${GOES_TO_SESSION}`) && !m.content.includes(GOES_TO)) {
      m.content = m.content.replace(` ${GOES_TO_SESSION}`, ` [${GOES_TO_SESSION}](${GOES_TO}${c.id})`)
    }
  }
  return c
}

/** A chat read again whose message was refused for piko not being on this
 *  computer (server-go conversations WithUnanswered, install): Install piko
 *  at the top of the chat again, as when it was refused (pikoMissing.tsx). */
function installAsked<T extends { messages?: NoteMessage[] }>(id: string, c: T): T {
  if (c.messages?.some(m => m.role === 'user' && !!m.error && m.install === true)) setPikoMissing(id, true, true)
  return c
}

/** The Studio's reply running in a conversation, as far as it
 *  has got: a reply runs on when its page goes (a closed tab, a reload),
 *  and the chat follows it from here until it ends. null when none runs.
 *  piko: a piko message on its way or its turn, which has no words here
 *  (the session's view shows them). */
export async function replyRunning(id: string): Promise<(GeneratingReply & { piko?: boolean }) | null> {
  const res = await fetch(`/api/chat/conversations/${encodeURIComponent(id)}/generating`)
  if (res.status === 404) { noneRuns(id); return null }
  const reply = await json<(GeneratingReply & { piko?: boolean; model?: GeneratingModel }) | null>(res)
  if (reply) modelFound(id, reply.model)
  else noneRuns(id)
  return reply
}

/** What a Stop that did not stop a reply says first (server-go chat
 *  stopFailed): the reply runs on, and Stop may be pressed again. */
export const STOP_FAILED = 'The reply was not stopped and may still be running. Press Stop again.'

/** Stops the reply running in a conversation: the only way it ends early,
 *  as closing the page leaves it running. A Stop that fails says so, and
 *  why; the chat then reads the reply again, which still runs with its
 *  Stop. A reply that had ended needed no Stop, and that is no error. */
async function stopReply(id: string): Promise<void> {
  let res: Response
  try {
    res = await fetch(`/api/chat/conversations/${encodeURIComponent(id)}/stop`, { method: 'POST' })
  } catch {
    toast.error(`${STOP_FAILED} The Studio did not answer.`)
    throw new Error('The Studio did not answer.')
  }
  if (res.ok) return
  const text = await res.text().catch(() => '')
  let said = text.trim()
  try {
    const body = JSON.parse(text) as { error?: unknown; message?: unknown; detail?: unknown }
    for (const v of [body.error, body.detail, body.message]) if (typeof v === 'string' && v) { said = v; break }
  } catch { /* not JSON: its text */ }
  if (!said) said = `${res.status} ${res.statusText}`.trim()
  toast.error(said.startsWith(STOP_FAILED) ? said : `${STOP_FAILED} The Studio said: ${said}`)
  throw new Error(said)
}

/** Why an allocation cannot bill new usage, as the picker says it. */
const ALLOCATION_PROBLEM: Record<PwCodeAllocationProblem, string> = {
  notRatedInUsd: 'Not rated in USD',
  noBudget: 'No budget set',
  noActivePeriod: 'No active period',
  budgetSpent: 'Budget used up',
  noAccess: 'Not shared with you to bill',
  budgetExceeded: 'Budget exceeded',
}

/** An allocation as the platform lists it, the parts the picker reads. */
type PlatformAllocation = Allocation & Parameters<typeof aiAllocations>[0][number] & Parameters<typeof allocationProblem>[0]

/** The person's allocations for the composer's picker, which shows beside
 *  an organization's shared model: those AI usage can bill, as piko and the
 *  platform's own chat offer them, one that cannot bill now listed but
 *  disabled, saying why. The Studio asks the platform for them. */
async function listAllocations(): Promise<Allocation[]> {
  const { allocations } = await fetch('/api/chat/allocations').then(r => json<{ allocations?: PlatformAllocation[] }>(r))
  return aiAllocations(allocations ?? []).map(a => {
    const problem = allocationProblem(a, false)
    return {
      name: a.name,
      total: a.total,
      ...(a.used !== undefined ? { used: a.used } : {}),
      ...(problem ? { description: ALLOCATION_PROBLEM[problem] } : {}),
      disabled: problem !== null,
    }
  })
}

export function createStudioAdapter(): ChatAdapter {
  return {
    allocations: { list: listAllocations },
    // Conversations live server-side beside the index; browser storage is
    // partitioned inside the platform iframe and loses history.
    conversations: {
      list: () => fetch('/api/chat/conversations').then(r => json<OwnedSummary[]>(r)).then(decorateConversations) as ReturnType<ChatAdapter['conversations']['list']>,
      // One read with the chat page's other parts (chatRecord.ts), or the
      // one started when the pointer came to the chat in the list; the
      // thread gets its own copy, since it changes what it is given.
      // A reply still running in it comes with it, so the chat shows it
      // being written and follows it to its end.
      get: id => Promise.all([
        (takeReadAhead(id) ?? readChat(id)).then(c => installAsked(id, markNotes(structuredClone(c) as { messages?: NoteMessage[] }))),
        replyRunning(id).catch(() => null),
      ]).then(([c, generating]) => (generating ? { ...c, generating } : c)) as ReturnType<ChatAdapter['conversations']['get']>,
      generating: replyRunning,
      stop: stopReply,
      create: title => fetch('/api/chat/conversations', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title }),
      }).then(async r => {
        // The chat page asks a visitor to sign in, with the way there.
        if (r.status === 401) {
          window.dispatchEvent(new Event(SIGN_IN_TO_CHAT))
          throw new Error('Sign in to chat.')
        }
        return json<Awaited<ReturnType<ChatAdapter['conversations']['create']>>>(r)
      }).then(c => {
        if (c?.id) { newConversation(c.id); chatMade(c.id); madeFromStart(c.id) }
        return c
      }),
      // A linked file by its name, not as the link is written (chatTitle.ts).
      titleFor: chatTitleFor,
      rename: async (id, title) => {
        forgetChat(id)
        try {
          await fetch(`/api/chat/conversations/${id}`, {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ title }),
          }).then(r => json<{ sessionKeeps?: string }>(r)).then(a => { if (a.sessionKeeps) toast.warning(a.sessionKeeps) })
        } catch (e) {
          // A chat no longer there: said once, its dialog closes, and the
          // list is read again, without it.
          if (!(e instanceof Error && e.message === CHAT_GONE)) throw e
          chatGoneFromList()
        }
      },
      remove: async id => { forgetChat(id); await fetch(`/api/chat/conversations/${id}`, { method: 'DELETE' }).then(r => r.status === 404 ? undefined : json(r)) },
    },
    models: { list: listModels },
    // The composer's Tools menu: one switch per kind of tool the server
    // offers. The package remembers the reader's choice and sends the ids
    // left on as req.tools.
    tools: {
      list: async () => {
        const res = await fetch('/api/chat/tool-options')
        if (!res.ok) throw new Error(`tool options: ${res.status}`)
        return ((await res.json()) as { tools?: { id: string; label: string; description?: string }[] }).tools ?? []
      },
    },
    streamCompletion: streamFromServer,
    // onOpen is part of the package's adapter surface as of 0.1.0; it was
    // AttachmentsAdapter type, hence the cast. Attachments live in the KB
    // under uploads/chat/; the id is the base64url rel path, so a tile
    // click opens the file in the Library via the #open deep link. A pw
    // code session's images, drawn in the same chat, have ids of their own
    // and open in the image viewer (chatAttachments.tsx).
    attachments: {
      onOpen: openAttachment,
      // ai-chat 0.5 pages by an opaque cursor and asks whether there is
      // more; the server pages by offset, so the cursor is the next offset.
      list: async ({ limit, cursor }: { limit: number; cursor?: string }) => {
        const offset = Number(cursor) || 0
        const res = await fetch(`/api/chat/attachments?limit=${limit}&offset=${offset}`)
        if (!res.ok) throw new Error(`attachments: ${res.status}`)
        const page = await res.json() as { attachments: unknown[]; total: number }
        const next = offset + (page.attachments?.length ?? 0)
        const hasMore = next < (page.total ?? 0)
        return { ...page, hasMore, ...(hasMore ? { nextCursor: String(next) } : {}) }
      },
      upload: async (file, _conversationId) => {
        const fd = new FormData()
        fd.append('file', file, file.name)
        const res = await fetch('/api/chat/attachments', { method: 'POST', body: fd })
        if (!res.ok) {
          // The Studio's reason when it gives one, such as a person with no
          // My library on a Studio with sign-in, where theirs go.
          const text = await res.text()
          let why = ''
          try { why = (JSON.parse(text) as { error?: unknown }).error as string } catch { /* not JSON */ }
          throw new Error(typeof why === 'string' && why ? why : `upload: ${res.status} ${text}`)
        }
        return res.json()
      },
      remove: async id => {
        const res = await fetch(`/api/chat/attachments/${id}`, { method: 'DELETE' })
        if (!res.ok) throw new Error(`remove: ${res.status}`)
      },
      downloadUrl: attachmentDownloadUrl,
    } as ChatAdapter['attachments'],
  }
}

export { KEPT_IN_EVENT, type KeptIn } from './chatGone'

/** What a stream the Studio did not open says: a refusal by the shared
 *  library's folder permissions in its own words, which say what to do; a
 *  message to a chat no longer there, kept in a new chat, in the Studio's
 *  words, said with KEPT_IN_EVENT so the page opens that chat; anything
 *  else as it always did. */
async function streamRefusal(res: Response, conversationId?: string): Promise<string> {
  const text = await res.text().catch(() => '')
  try {
    const b = JSON.parse(text) as { error?: unknown; folderPermissions?: unknown; keptIn?: unknown } | null
    if (b?.folderPermissions === true && typeof b.error === 'string' && b.error) return b.error
    if (res.status === 404 && typeof b?.keptIn === 'string' && b.keptIn && typeof b.error === 'string' && b.error) {
      const detail: KeptIn = { from: conversationId, to: b.keptIn, said: b.error }
      window.dispatchEvent(new CustomEvent(KEPT_IN_EVENT, { detail }))
      return b.error
    }
  } catch { /* not JSON */ }
  return `chat stream: ${res.status} ${text}`
}
