import { type CSSProperties, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { needsActivate } from '../accounts'
import { Button, Callout, ExternalLink, Popover } from '@parallelworks/ui'
import { CodeIcon } from '@parallelworks/ui/icons'
import { ApprovalBlock, type ApprovalPart, type ApprovalQuestion, useChat } from '@parallelworks/ui/ai'
import { type Engine, type EngineInfo, answersNow, readEngine, REPLY_RUNNING, switchEngine, useEngine } from '../chatEngine'
import { useChatSessionHref } from '../code/chatSession'
import { hasActivate, reloadAppConfig, useAppConfig } from '../config'
import { sessionToolsSaid } from './studioTools'
import { announceModel, liveModel, onModel } from '../pwcode/liveModel'
import { pikoReply } from '../pwcode/pikoReply'
import { RestartPWCode } from '../pwcode/platform'
import { cachedChat, readChat, takeReadAhead, type ChatRecord } from '../chatRecord'
import { offered, PIKO_USE_ENDPOINT_EVENT, type PikoUseEndpoint, usePikoOffer, type PikoOffer } from '../pwcode/pikoOffer'
import { pickModel } from '../pwcode/newChatPick'
import { PikoOfferRow } from './PikoSetup'
import { PikoUpdateLine } from './PikoUpdate'
import { usePikoUpdate } from '../pwcode/pikoUpdate'
import { boxHasFocus, followBoxFocus } from '../chat/focusAfterMove'

/** How the Studio's tools stand in the conversation's pw code session. */
interface ToolsState { connected: boolean; count: number; error?: string; relay?: boolean; has?: boolean; machineHas?: boolean }

/** continued: the chat continues a session from the Code page, on the
 *  platform's machine `machine`. */
/** endpoint: the entry the session is on where it is the Studio's piko for
 *  endpoints' (server-go pwcode/endpointwho.go), none in the account's. */
export interface SessionInfo { url?: string; session?: string; model?: string; modelNote?: string; modelFrom?: string; continued?: boolean; machine?: string; machineName?: string; relay?: boolean; endpoint?: string }

/** A model id's last part, as the chat bar names it: "haiku" for
 *  claude-code/haiku, "gpt-6.2-sol" for owner:codex/gpt-6.2-sol. */
export function shortModel(id?: string): string {
  return id ? id.slice(id.lastIndexOf('/') + 1) : ''
}

/** How often the chat bar asks again while piko stalls. */
export const STALL_ASK_MS = 3000

/** How often it asks again while only the Studio's own endpoint answers
 *  (EngineInfo.activateWhy), so ACTIVATE's models come back by themselves. */
export const ACTIVATE_ASK_MS = 15_000

const ENGINES: { value: 'pwcode' | 'studio'; label: string; hint: string }[] = [
  { value: 'pwcode', label: 'piko', hint: 'The ACTIVATE agent harness: works in files, runs commands you approve, searches these libraries, and shows in piko on the web.' },
  { value: 'studio', label: 'Studio', hint: "Answers from the libraries with this Studio's own tools and the model chosen below." },
]

function sessionInfo(c: ChatRecord | undefined): SessionInfo {
  const p = c?.pwcode as Record<string, unknown> | undefined
  if (!p) return {}
  const str = (k: string) => (typeof p[k] === 'string' ? p[k] as string : undefined)
  return { url: str('url'), session: str('session'), model: str('model'), modelNote: str('modelNote'), modelFrom: str('modelFrom'), continued: !!p.continued, machine: str('machine'), machineName: str('machineName'), relay: !!p.relay, endpoint: str('endpoint') }
}

/** The pw code session a conversation has, from the conversation itself
 *  (GET /api/chat/conversations/:id) or from a reply as it streams. */
export function useSession(conversationId: string | null): SessionInfo {
  const [s, setS] = useState<SessionInfo>(() => sessionInfo(cachedChat(conversationId)))
  // The model the session runs on now (pwcode/liveModel.ts), over the one
  // the chat was linked with.
  const [live, setLive] = useState<string | undefined>(() => (conversationId ? liveModel(conversationId) : undefined))
  useEffect(() => {
    setLive(conversationId ? liveModel(conversationId) : undefined)
    return conversationId ? onModel(conversationId, setLive) : undefined
  }, [conversationId])
  const had = useRef<string | undefined>(undefined)
  had.current = s.session
  useEffect(() => {
    if (!conversationId) { setS({}); return }
    let gone = false
    // The kept record first (chatRecord.ts), then the read the chat's other
    // parts share.
    setS(sessionInfo(cachedChat(conversationId)))
    let told = false
    readChat(conversationId)
      .then(c => { if (!gone && !told && c.pwcode) setS(sessionInfo(c)) })
      .catch(() => {})
    const on = (e: Event) => {
      const d = (e as CustomEvent).detail as SessionInfo & { conversationId?: string; modelMoved?: boolean }
      // The note is the session's as the server has it now: a new session
      // has none, so an old session's note does not stay.
      if (d.conversationId !== conversationId) return
      told = told || !!d.session
      // The session moved to another model, or the chat to another session:
      // the model said last is no longer the one it runs on.
      if (d.model && (d.modelMoved || (had.current && d.session && d.session !== had.current))) announceModel(conversationId, d.model)
      // The daemon is the chat's until a move: kept where the news does not
      // say it.
      setS(prev => ({ ...prev, url: d.url, session: d.session, model: d.model, modelNote: d.modelNote, modelFrom: d.modelFrom, endpoint: 'endpoint' in d ? d.endpoint : prev.endpoint }))
    }
    window.addEventListener('ade-pwcode-session', on)
    return () => { gone = true; window.removeEventListener('ade-pwcode-session', on) }
  }, [conversationId])
  return live ? { ...s, model: live } : s
}

/**
 * The chat bar's choice of what answers this conversation: pw code, the
 * Studio, or an outside harness switched on in Settings. Someone with
 * ACTIVATE sees pw code in it always, greyed out with the reason where it
 * cannot answer; someone without never does, and with no harness has one
 * answer and nothing to choose. The links to the conversation's session
 * sit in its menu, and Open in Code beside it, once pw code has answered.
 */
export function PWCodeEngine({ conversationId }: { conversationId: string | null }) {
  // What answers, from the one place the chat's parts learn it
  // (chatEngine.ts); this reads it again when something may have changed
  // it, and never because it changed.
  const engine = useEngine(conversationId)
  const info = engine.info ?? null
  const [open, setOpen] = useState(false)
  const session = useSession(conversationId)
  const { isStreaming, loadConversation } = useChat()

  const read = useCallback(() => { void readEngine(conversationId) }, [conversationId])
  // Install and use is done (PikoSetup): this chat answers with piko from
  // here on, on the entry the Studio handed it, and one with messages
  // says so in a line of its own. Taken once, however many listen.
  const load = useRef(loadConversation)
  load.current = loadConversation
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent<PikoUseEndpoint>).detail
      if (!d || d.handled) return
      d.handled = true
      if (d.model) pickModel(conversationId, { model: d.model })
      switchEngine('pwcode', conversationId, { say: true, model: d.model }).then(noted => {
        read()
        if (noted && conversationId) { takeReadAhead(conversationId); void load.current(conversationId) }
      }, () => read())
    }
    window.addEventListener(PIKO_USE_ENDPOINT_EVENT, on)
    return () => window.removeEventListener(PIKO_USE_ENDPOINT_EVENT, on)
  }, [conversationId, read])
  useEffect(() => {
    read()
    // A sign-in (in this tab or another), or pw code failing to reach the
    // Studio's tools, changes what answers.
    window.addEventListener('ade:model-access-changed', read)
    window.addEventListener('ade-pwcode-fallback', read)
    // So does one made outside the Studio (the pw CLI at a terminal), which
    // nothing tells the page of: read again when the person comes back to
    // the tab. Shown and focused at once make one read (readEngine).
    const back = () => { if (document.visibilityState === 'visible') read() }
    document.addEventListener('visibilitychange', back)
    window.addEventListener('focus', back)
    return () => {
      window.removeEventListener('ade:model-access-changed', read)
      window.removeEventListener('ade-pwcode-fallback', read)
      document.removeEventListener('visibilitychange', back)
      window.removeEventListener('focus', back)
    }
  }, [read])
  // Read again each time the menu opens, asked afresh (a press), and when a
  // reply ends: cheap, and never stale.
  useEffect(() => { if (open) void readEngine(conversationId, true) }, [open, conversationId])
  // Its links go to other pages, and the chat stays mounted behind them: the
  // menu goes as the address changes. (App routes those clicks itself, so
  // they never reach the links.)
  useEffect(() => {
    if (!open) return
    const gone = () => setOpen(false)
    window.addEventListener('hashchange', gone)
    return () => window.removeEventListener('hashchange', gone)
  }, [open])
  useEffect(() => { if (!isStreaming) read() }, [isStreaming, read])
  // piko does not answer now (a stall): asked again every few seconds while
  // the page is shown, so the menu has it back soon after it answers. A
  // hidden page asks nothing, and reads once it is shown again (back).
  const stalled = !!info?.stalled
  useEffect(() => {
    if (!stalled) return
    const t = window.setInterval(() => { if (document.visibilityState === 'visible') read() }, STALL_ASK_MS)
    return () => window.clearInterval(t)
  }, [stalled, read])
  // Only the Studio's own endpoint answers: asked again now and then while
  // the page is shown, so ACTIVATE's models come back by themselves.
  const activateDown = !!info?.activateWhy
  useEffect(() => {
    if (!activateDown) return
    const t = window.setInterval(() => { if (document.visibilityState === 'visible') read() }, ACTIVATE_ASK_MS)
    return () => window.clearInterval(t)
  }, [activateDown, read])
  const [tools, setTools] = useState<ToolsState | null>(null)
  useEffect(() => {
    setTools(null)
    if (!open || !conversationId || !session.session) return
    let gone = false
    fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}`)
      .then(r => (r.ok ? r.json() : null))
      .then(st => { if (!gone) setTools(st?.tools ?? null) })
      .catch(() => {})
    return () => { gone = true }
  }, [open, conversationId, session.session])

  // Without ACTIVATE there is no pw code; signing in is under Settings,
  // Accounts.
  const cfg = useAppConfig()
  const none = !!info && !info.pwcode && !info.stalled && !info.onEndpoint && (needsActivate(info.reason) || (cfg.loaded && !hasActivate(cfg)))
  // A sign-in made outside the Studio, learned here first: Code and the
  // Library's New pw code chat here show with it. One after which pw code
  // still cannot answer says another reason than the sign-in.
  const late = !!info && (info.pwcode || (!!info.reason && !needsActivate(info.reason))) && cfg.loaded && !hasActivate(cfg)
  useEffect(() => { if (late) reloadAppConfig() }, [late])
  const harnesses = info?.harnesses ?? []
  // A chat with piko on this computer keeps the menu where piko cannot
  // answer any more (pw gone with the offer off, say): the Studio is the
  // way on.
  const here = !!session.session && !session.continued && !session.relay
  // piko that only stalls stays in the menu, greyed with why, on a Studio
  // with no ACTIVATE sign-in too, and so does piko on an endpoint of its
  // own that cannot answer now (its daemon did not start, say).
  const pwcode = !!info && ((info.current === 'pwcode' && here) || (!none && (info.pwcode || !!info.stalled || !!info.onEndpoint || hasActivate(cfg) || info.setting === 'pwcode' || !!session.url)))
  // piko where it cannot answer yet, greyed with its next step (pikoOffer.ts).
  const offer = usePikoOffer()
  const offerRow = !pwcode && offered(offer) ? offer : null
  const shown = pwcode || harnesses.length > 0 || !!offerRow
  const current: Exclude<Engine, ''> = answersNow(engine)
  const codeHref = useChatSessionHref()(conversationId, session)
  if (!shown || !info) return null
  return (
    <>
      {codeHref && current === 'pwcode' && (
        <a className="scope-btn open-in-code" href={codeHref} title="Open this conversation's session in Code">
          <CodeIcon width={13} height={13} aria-hidden /><span className="persona-label">Open in Code</span>
        </a>
      )}
      <EngineMenu {...{ info, current, pwcode, session, codeHref, tools, open, setOpen, conversationId, running: isStreaming, reread: read, offer: offerRow }} />
    </>
  )
}

/** The note on which model pw code runs a chat on, its setting a link and
 *  the models' full ids on hover. */
function ModelNote({ session }: { session: SessionInfo }) {
  const note = session.modelNote ?? ''
  const at = note.indexOf('Settings, External access')
  const ids = [session.modelFrom, session.model].filter(Boolean).join(' → ')
  const text = at < 0 ? <>{note}</> : <>{note.slice(0, at)}<a href="#view=settings:rag">Settings, External access</a>{note.slice(at + 'Settings, External access'.length)}</>
  return <span title={ids || undefined}>{text}</span>
}

/** The chat bar's engine button and its menu. */
function EngineMenu({ info, current, pwcode, session, codeHref, tools, open, setOpen, conversationId, running, reread, offer }: {
  info: EngineInfo; current: Exclude<Engine, ''>; pwcode: boolean; session: SessionInfo; codeHref?: string; tools: ToolsState | null; open: boolean
  setOpen: (v: boolean) => void; conversationId: string | null; running: boolean; reread: () => void; offer: PikoOffer | null
}) {
  // The canvas says what answers, so the composer's model picker, which
  // sets the Studio's model (and an outside harness's) only, is hidden
  // while pw code does.
  useEffect(() => {
    const canvas = document.querySelector('.chat-canvas')
    canvas?.setAttribute('data-engine', current)
    return () => canvas?.removeAttribute('data-engine')
  }, [current])
  const [error, setError] = useState('')
  useEffect(() => { if (!open) setError('') }, [open])
  const close = () => setOpen(false)
  // A newer pw for this computer, looked for while the menu is open.
  const pikoUpdate = usePikoUpdate(open)
  // pw code answers with its own model, which the composer's picker does
  // not set; the picker is hidden while pw code answers (styles.css).
  const pwModel = session.modelNote
    ? <ModelNote session={session} />
    : session.model ? <span title={session.model}>This chat runs on {shortModel(session.model)}.</span> : <>It runs on piko&apos;s own model, or the one Settings names.</>
  // A relayed chat moves to a new session on its machine, which has the
  // tools pw code there has now; its next message carries the chat over.
  const [starting, setStarting] = useState(false)
  const startNew = async () => {
    if (!conversationId) return
    setStarting(true); setError('')
    try {
      const res = await fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/new-session`, { method: 'POST' })
      const d = (await res.json().catch(() => ({}))) as { session?: string; url?: string; model?: string; error?: string }
      if (!res.ok) throw new Error(d.error ?? `${res.status}`)
      window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId, session: d.session, url: d.url, model: d.model } }))
      reread(); close()
    } catch (e) { setError(String((e as Error).message ?? e)) } finally { setStarting(false) }
  }
  const pick = (v: Exclude<Engine, ''>) => {
    if (v === current || running) { close(); return }
    switchEngine(v, conversationId).then(() => { reread(); close() }, e => setError(String((e as Error).message ?? e)))
  }
  const harnesses = info.harnesses ?? []
  const harness = harnesses.find(h => h.id === current)
  const label = current === 'pwcode' ? (session.model ? `piko · ${shortModel(session.model)}` : 'piko')
    : harness ? harness.name : 'Studio'
  const named = [...(pwcode || offer ? ['piko'] : []), ...harnesses.map(h => h.name), 'the Studio']
  const choices = `${named.slice(0, -1).join(', ')} or ${named[named.length - 1]}`
  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      title="What answers this conversation"
      align="end"
      className="scope-menu persona-menu engine-menu"
      trigger={
        <button className={`scope-btn engine-btn ${current === 'studio' ? '' : 'active'}`} title={`What answers this conversation: ${choices}`}>
          <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true"><path d="M5 4.5 1.5 8 5 11.5M11 4.5 14.5 8 11 11.5M9.2 3 6.8 13"/></svg>
          <span className="persona-label">{label}</span>
        </button>
      }
    >
      {ENGINES.filter(e => pwcode || e.value !== 'pwcode').map(e => {
        const off = e.value === 'pwcode' && !info.pwcode
        const busy = running && e.value !== current
        return (
          <button key={e.value} className={`persona-row ${current === e.value ? 'on' : ''}`} disabled={off || busy} aria-pressed={current === e.value} onClick={() => pick(e.value)}>
            <span className="persona-name">{e.label}{e.value === info.default && <span className="persona-shared" title="What a new chat starts with">default</span>}</span>
            <span className="muted">{off && info.reason ? info.reason : e.value === 'pwcode' ? <>{e.hint} {pwModel}</> : e.hint}</span>
          </button>
        )
      })}
      {harnesses.map(h => (
        <button key={h.id} className={`persona-row ${current === h.id ? 'on' : ''}`} disabled={!!h.reason || (running && current !== h.id)} aria-pressed={current === h.id} onClick={() => pick(h.id)}>
          <span className="persona-name">{h.name}</span>
          <span className="muted">{h.reason ?? h.hint}</span>
        </button>
      ))}
      {offer && <PikoOfferRow offer={offer} onStep={close} />}
      <PikoUpdateLine compact {...pikoUpdate} />
      {pwcode && info.platform && <p className="engine-tools engine-tools-off"><RestartPWCode platform={info.platform} conversationId={conversationId} /></p>}
      {running && <p className="engine-tools engine-tools-off">{REPLY_RUNNING}</p>}
      {error && <p className="engine-tools engine-tools-off" role="alert">{error}</p>}
      {(tools || session.continued) && current === 'pwcode' && (() => {
        const said = sessionToolsSaid({ tools, continued: !!session.continued, relay: !!session.relay || !!tools?.relay, machine: session.machineName || session.machine })
        return (
          <p className={`engine-tools ${said.ok ? '' : 'engine-tools-off'}`}>
            {said.text}
            {said.offerNew && conversationId && <>{' '}<button type="button" className="code-approval-more" disabled={running || starting} onClick={() => void startNew()}>{starting ? 'Starting…' : 'Start a new session there with them'}</button></>}
          </p>
        )
      })()}
      {!tools && !session.continued && info.toolsDown && <p className="engine-tools engine-tools-off">{info.toolsDown}</p>}
      {codeHref && (
        <p className="engine-web">
          {session.continued && 'This chat continues a piko session. '}<a href={codeHref}>Open in Code</a>
        </p>
      )}
      {session.url && !session.endpoint && (
        <p className="engine-web">
          <ExternalLink href={session.url}>Open this chat in piko on the web</ExternalLink>
        </p>
      )}
    </Popover>
  )
}

/**
 * In a chat more than one engine has answered, each reply of the Studio's
 * says so beside its model (the others' already read "pw code · model"),
 * and the replies' details stay in view, so a chat that switched reads
 * clearly.
 */
export function EngineMarks() {
  const { currentConversation } = useChat()
  const messages = (currentConversation?.messages ?? []) as { id: string; role: string; model?: string }[]
  const replies = messages.filter(m => m.role === 'assistant' && !m.id.startsWith('note-'))
  const pw = (m: { id: string; model?: string }) => m.id.startsWith('pwc-') || m.id.startsWith('pwh-') || pikoReply(m.model)
  const mixed = new Set(replies.map(m => (pw(m) ? 'pwcode' : m.id.startsWith('hns-') ? (m.model ?? '').split(' · ')[0] : 'studio'))).size > 1
  useEffect(() => {
    const canvas = document.querySelector('.chat-canvas')
    if (!canvas) return
    if (!mixed) { canvas.removeAttribute('data-engines-mixed'); return }
    canvas.setAttribute('data-engines-mixed', '')
    const mark = () => {
      for (const meta of canvas.querySelectorAll('.chat-meta')) {
        const model = meta.children[1] as HTMLElement | undefined
        if (!model || model.dataset.engineLabel !== undefined || /^\d/.test(model.textContent ?? '')) continue
        model.dataset.engineLabel = pikoReply(model.textContent) || (model.textContent ?? '').includes(' · ') ? '' : 'Studio'
      }
    }
    mark()
    const mo = new MutationObserver(mark)
    mo.observe(canvas, { childList: true, subtree: true })
    return () => { mo.disconnect(); canvas.removeAttribute('data-engines-mixed') }
  }, [mixed, currentConversation?.id])
  return null
}

/**
 * When the Studio answers a pw code chat for a person pw code is
 * not for here (no ACTIVATE sign-in of theirs, say), the server stores a
 * note after its reply saying why (engine_fallback). This reads the chat
 * again once that reply ends, so the note shows at once; the styles draw
 * it as a quiet line (its links carry ENGINE_NOTE_MARK).
 */
export function EngineNoteReader() {
  const { currentConversation, isStreaming, loadConversation } = useChat()
  const owed = useRef(new Set<string>())
  const [told, bump] = useState(0)
  const load = useRef(loadConversation)
  load.current = loadConversation
  useEffect(() => {
    const on = (e: Event) => {
      const id = (e as CustomEvent).detail?.conversationId as string | undefined
      if (id) { owed.current.add(id); bump(n => n + 1) }
    }
    window.addEventListener('ade:engine-fallback', on)
    return () => window.removeEventListener('ade:engine-fallback', on)
  }, [])
  const id = currentConversation?.id ?? null
  useEffect(() => {
    if (!id || isStreaming || !owed.current.has(id)) return
    // The chat takes a read of the conversation only once it has settled
    // the reply it streamed, a moment after the stream ends; a read made
    // ahead of an open, before the reply ended, has no note.
    const t = setTimeout(() => {
      owed.current.delete(id)
      takeReadAhead(id)
      // The box is disabled while the chat loads, and a browser drops
      // the focus: where the person was typing, it comes back after.
      if (boxHasFocus()) followBoxFocus(id)
      void load.current(id)
    }, NOTE_READ_MS)
    return () => clearTimeout(t)
  }, [id, isStreaming, told])
  return null
}

/** How long after a reply ends the chat is read again for its note. */
const NOTE_READ_MS = 1_000

/** In each link of a fallback note (EngineNoteReader), as the server
 *  writes it. */
export const ENGINE_NOTE_MARK = 'note=engine'

interface Approval { id: string; kind?: string; tool?: string; command?: string; reason?: string; plan?: string; questions?: ApprovalQuestion[] }
interface Asked { conversationId: string; url?: string; approval: Approval }

/* pw code's open requests for approval, by conversation. They live outside
   React, so a remount of the chat (a model's status changing, say) keeps
   them; a reply's events and the watcher's look at the session fill them. */
let pending: Asked[] = []
const listeners = new Set<() => void>()
const changed = () => listeners.forEach(f => f())
function ask(a: Asked) { pending = [...pending.filter(x => x.approval.id !== a.approval.id), a]; changed() }
function settle(id: string) { if (pending.some(x => x.approval.id === id)) { pending = pending.filter(x => x.approval.id !== id); changed() } }
/** The session's open requests as pw code reports them, for one conversation. */
function replacePending(conversationId: string, url: string | undefined, approvals: Approval[]) {
  pending = [...pending.filter(x => x.conversationId !== conversationId), ...approvals.map(approval => ({ conversationId, url, approval }))]
  changed()
}
window.addEventListener('ade-pwcode-approval', e => {
  const d = (e as CustomEvent).detail as Asked
  if (d?.approval?.id) ask(d)
})
window.addEventListener('ade-pwcode-approval-resolved', e => settle(String((e as CustomEvent).detail?.approvalId ?? '')))
function usePending(): Asked[] {
  const [, bump] = useState(0)
  useEffect(() => {
    const f = () => bump(n => n + 1)
    listeners.add(f)
    return () => { listeners.delete(f) }
  }, [])
  return pending
}

/** How often to look at a turn that runs on without its reply's stream. */
const WATCH_MS = 3_000

/**
 * A pw code turn runs on in its session when the page loses the reply's
 * stream (a reload, a remount, a dropped connection). While the open
 * conversation has such a turn, this looks at the session every few
 * seconds, shows what it waits to be approved, and reads the conversation
 * again when the turn has ended, so the reply shows without a reload.
 */
export function PWCodeWatcher() {
  const { currentConversation, isStreaming, loadConversation } = useChat()
  const id = currentConversation?.id ?? null
  useEffect(() => {
    if (!id || isStreaming) return
    let stop = false
    let timer: ReturnType<typeof setTimeout> | undefined
    let wasRunning = false
    const look = async () => {
      if (stop) return
      let running = false
      try {
        const res = await fetch(`/api/chat/pwcode/${encodeURIComponent(id)}`)
        if (stop || !res.ok) return
        const st = await res.json() as { status?: string; answering?: boolean; url?: string; approvals?: Approval[] }
        if (stop) return
        running = !!st.answering || st.status === 'running' || st.status === 'awaiting_approval'
        replacePending(id, st.url, st.approvals ?? [])
      } catch { return }
      if (wasRunning && !running) { void loadConversation(id); return }
      wasRunning = running
      if (running) timer = setTimeout(() => void look(), WATCH_MS)
    }
    void look()
    return () => { stop = true; if (timer) clearTimeout(timer) }
  }, [id, isStreaming, loadConversation])
  return null
}

// PLAN_FOLD is how much of a plan shows before Show all.
const PLAN_FOLD = 600

/**
 * pw code's requests for approval in this conversation (a command, a plan),
 * answered here or in PW Code on the web. Each leaves when pw code says
 * it was answered.
 */
export function PWCodeApprovals({ conversationId }: { conversationId: string | null }) {
  const asked = usePending()
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  // What to change in a plan, sent with Reject; and the long plans shown
  // whole, which Approve waits for.
  const [feedback, setFeedback] = useState<Record<string, string>>({})
  const [whole, setWhole] = useState<Record<string, boolean>>({})
  const ref = useRef<HTMLDivElement>(null)
  const [place, setPlace] = useState<CSSProperties>({})
  const mine = asked.filter(a => a.conversationId === conversationId)
  // Over the composer, as wide as it, wherever the layout puts it.
  useLayoutEffect(() => {
    if (!mine.length) return
    const measure = () => {
      const canvas = ref.current?.offsetParent as HTMLElement | null
      const input = canvas?.querySelector('textarea')
      const box = (input?.closest('form') ?? input) as HTMLElement | null
      if (!canvas || !box) return
      const c = canvas.getBoundingClientRect(), i = box.getBoundingClientRect()
      setPlace({ left: i.left - c.left + i.width / 2, width: i.width, bottom: c.bottom - i.top + 8 })
    }
    measure()
    window.addEventListener('resize', measure)
    return () => window.removeEventListener('resize', measure)
  }, [mine.length])
  if (!mine.length) return null
  const answer = async (a: Asked, allowed: boolean, extra?: Record<string, unknown>) => {
    setBusy(a.approval.id + (extra?.chat ? 'chat' : allowed)); setError('')
    const kind = a.approval.kind === 'ask' || a.approval.kind === 'plan' ? { kind: a.approval.kind } : {}
    try {
      const res = await fetch(`/api/chat/pwcode/${encodeURIComponent(a.conversationId)}/approvals/${encodeURIComponent(a.approval.id)}`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ allowed, ...kind, ...extra }),
      })
      if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error ?? `${res.status}`)
      settle(a.approval.id)
    } catch (e) {
      setError(`Could not send the answer: ${String((e as Error).message ?? e)}`)
    } finally { setBusy('') }
  }
  const a = mine[0]
  const questions = a.approval.kind === 'ask' ? a.approval.questions ?? [] : []
  // The session view's own question card, with its option previews and notes.
  const asks: ApprovalPart = { kind: 'approval', id: a.approval.id, approvalKind: 'ask', questions }
  const plan = a.approval.kind === 'plan' ? a.approval.plan ?? '' : ''
  const folded = plan.length > PLAN_FOLD && !whole[a.approval.id]
  const change = (feedback[a.approval.id] ?? '').trim()
  const what = a.approval.kind === 'plan' ? 'piko has a plan for you to approve'
    : a.approval.kind === 'ask' ? (questions.length === 1 ? 'piko asks you a question' : 'piko asks you some questions')
    : `piko asks to run ${a.approval.tool ?? 'a tool'}`
  const action = a.approval.kind === 'ask' ? undefined : a.approval.kind === 'plan' ? <>
    <Button variant="primary" size="sm" loading={busy === a.approval.id + 'true'} disabled={!!busy || folded}
      title={folded ? 'Show the whole plan to approve it' : undefined} onClick={() => void answer(a, true)}>Approve</Button>
    <Button variant="secondary" size="sm" loading={busy === a.approval.id + 'false'} disabled={!!busy}
      onClick={() => void answer(a, false, change ? { message: change } : undefined)}>Reject</Button>
  </> : <>
    <Button variant="primary" size="sm" loading={busy === a.approval.id + 'true'} disabled={!!busy} onClick={() => void answer(a, true)}>Allow</Button>
    <Button variant="secondary" size="sm" loading={busy === a.approval.id + 'false'} disabled={!!busy} onClick={() => void answer(a, false)}>Deny</Button>
  </>
  return (
    <div ref={ref} className="cred-banner pwcode-approval" style={place}>
      <Callout variant="bar" tone="warning" live title={what} action={action}>
        {questions.length > 0 && (
          <div className="pwcode-ask">
            <ApprovalBlock key={a.approval.id} part={asks} onApprovalAnswer={(_, v) => {
              if (v.kind !== 'ask') return
              return v.chat ? answer(a, false, { chat: true }) : answer(a, true, { answers: questions.map((q, i) => ({ question: q.question, ...v.answers[i] })) })
            }} />
          </div>
        )}
        {a.approval.command && <code className="pwcode-command">{a.approval.command}</code>}
        {plan && <>
          <p className={folded ? 'pwcode-plan' : 'pwcode-plan pwcode-plan-whole'}>{folded ? plan.slice(0, PLAN_FOLD) + '…' : plan}</p>
          {folded && <>
            <button type="button" className="code-approval-more" onClick={() => setWhole(w => ({ ...w, [a.approval.id]: true }))}>Show all ({plan.length} characters)</button>
            <p className="muted code-approval-why">Show the whole plan to approve it.</p>
          </>}
        </>}
        {a.approval.kind === 'plan' && (
          <input className="pwcode-answer pwcode-plan-change" type="text" aria-label="What to change in the plan" placeholder="What to change, sent with Reject"
            value={feedback[a.approval.id] ?? ''} onChange={e => setFeedback(f => ({ ...f, [a.approval.id]: e.target.value }))} />
        )}
        {a.url && <p className="muted key-note"><ExternalLink href={a.url}>See it in piko on the web</ExternalLink></p>}
        {error && <p role="alert">{error}</p>}
      </Callout>
    </div>
  )
}

/**
 * Says why the Studio answered a message pw code was to answer:
 * pw code could not reach the Studio's tools. Shown in that conversation
 * until it is dismissed or pw code answers there again.
 */
export function PWCodeNotice({ conversationId }: { conversationId: string | null }) {
  const [notes, setNotes] = useState<Record<string, string>>({})
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent).detail as { conversationId?: string; reason?: string }
      if (d?.conversationId && d.reason) setNotes(n => ({ ...n, [d.conversationId as string]: d.reason as string }))
    }
    const answered = (e: Event) => {
      const id = (e as CustomEvent).detail?.conversationId as string | undefined
      if (id) setNotes(n => { const { [id]: _, ...rest } = n; return rest })
    }
    window.addEventListener('ade-pwcode-fallback', on)
    window.addEventListener('ade-pwcode-session', answered)
    return () => {
      window.removeEventListener('ade-pwcode-fallback', on)
      window.removeEventListener('ade-pwcode-session', answered)
    }
  }, [])
  const note = conversationId ? notes[conversationId] : undefined
  if (!note || !conversationId) return null
  const close = () => setNotes(n => { const { [conversationId]: _, ...rest } = n; return rest })
  return (
    <div className="cred-banner pwcode-notice">
      <Callout variant="bar" tone="info" title="The Studio answered this message"
        action={<Button variant="ghost" size="sm" onClick={close}>Dismiss</Button>}>
        <p>{note}</p>
      </Callout>
    </div>
  )
}

/**
 * Says which model pw code runs a chat on when the Studio moved its
 * session there: pw code's own model is one the person's AI connection
 * does not offer. Shown in that conversation until it is dismissed.
 */
export function PWCodeModelNotice({ conversationId }: { conversationId: string | null }) {
  const [notes, setNotes] = useState<Record<string, { text: string; stuck: boolean }>>({})
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent).detail as { conversationId?: string; modelMoved?: boolean; modelStuck?: boolean; modelNote?: string }
      if (d?.conversationId && (d.modelMoved || d.modelStuck) && d.modelNote) setNotes(n => ({ ...n, [d.conversationId as string]: { text: d.modelNote as string, stuck: !!d.modelStuck } }))
    }
    window.addEventListener('ade-pwcode-session', on)
    return () => window.removeEventListener('ade-pwcode-session', on)
  }, [])
  const note = conversationId ? notes[conversationId] : undefined
  if (!note || !conversationId) return null
  const close = () => setNotes(n => { const { [conversationId]: _, ...rest } = n; return rest })
  return (
    <div className="cred-banner pwcode-notice">
      <Callout variant="bar" tone={note.stuck ? 'warning' : 'info'} title={note.stuck ? 'piko could not move this chat to another model' : 'piko runs this chat on another model'}
        action={<Button variant="ghost" size="sm" onClick={close}>Dismiss</Button>}>
        <p>{note.text}</p>
      </Callout>
    </div>
  )
}

/**
 * Says that a chat's pw code session was no longer on its machine (and,
 * where it was, that its folder was gone too), and where the new one works:
 * the server's one line (chat/pwcodegone.go). Where the session is not lost
 * and the chat only went on in the Studio's own pw code (`moved`), that is
 * a quiet note. Shown in that conversation until it is dismissed.
 */
export function PWCodeGoneNotice({ conversationId, said = '', moved = false }: { conversationId: string | null; said?: string; moved?: boolean }) {
  const [notes, setNotes] = useState<Record<string, { text: string; moved: boolean }>>({})
  const [closed, setClosed] = useState<Record<string, string>>({})
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent).detail as { conversationId?: string; gone?: string; moved?: boolean }
      if (d?.conversationId && d.gone) setNotes(n => ({ ...n, [d.conversationId as string]: { text: d.gone as string, moved: !!d.moved } }))
    }
    window.addEventListener('ade-pwcode-session', on)
    return () => window.removeEventListener('ade-pwcode-session', on)
  }, [])
  // What the last turn said, else what the chat's view was told.
  const note = (conversationId ? notes[conversationId] : undefined) ?? (said ? { text: said, moved } : undefined)
  if (!note || !conversationId || note.text === closed[conversationId]) return null
  const close = () => {
    setClosed(c => ({ ...c, [conversationId]: note.text }))
    setNotes(n => { const { [conversationId]: _, ...rest } = n; return rest })
  }
  return (
    <div className="cred-banner pwcode-notice">
      <Callout variant="bar" {...(note.moved ? { tone: 'default', icon: false } : { tone: 'warning', title: 'piko session gone' })}
        action={<Button variant="ghost" size="sm" onClick={close}>Dismiss</Button>}>
        <p>{note.text}</p>
      </Callout>
    </div>
  )
}
