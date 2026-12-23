import { useEffect, useState, useSyncExternalStore } from 'react'
import type { PwCodeModelGroup } from '@parallelworks/piko'
import { Button, Callout } from '@parallelworks/ui'
import { PIKO_OFFER_EVENT } from './pikoOffer'

/**
 * A pw code chat on an endpoint of piko's own list (server-go
 * pwcode/endpointdaemon.go): its models, by the endpoint's host, for the
 * pickers; the move of a chat to another model's owner, which says what it
 * sends first; and the notices a send on an endpoint can stop at.
 */

/** One model of piko's list (GET /api/piko/models). */
export interface EndpointModel { id: string; model: string; endpoint: string; host: string }

const PREFIX = 'inference-server/'

/** The endpoint a model is on, '' for one that is on none. */
export function endpointOf(model: string | null | undefined): string {
  if (!model?.startsWith(PREFIX)) return ''
  const name = model.slice(PREFIX.length).split('/')[0] ?? ''
  return model.length > PREFIX.length + name.length + 1 ? name : ''
}

let models: EndpointModel[] = []
let reading: Promise<void> | null = null
const listeners = new Set<() => void>()

function read(): Promise<void> {
  reading ??= fetch('/api/piko/models')
    .then(r => (r.ok ? r.json() : { models: [] }))
    .then((d: { models?: EndpointModel[] }) => { models = d.models ?? []; for (const l of [...listeners]) l() })
    .catch(() => {})
    .finally(() => { reading = null })
  return reading
}

/** The models of piko's list, read again when piko's state may have
 *  changed (an endpoint handed over, removed) and when the page is back in
 *  front, as a terminal may have changed the list. */
export function useEndpointModels(): readonly EndpointModel[] {
  const list = useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => models)
  useEffect(() => {
    void read()
    const again = () => { void read() }
    const back = () => { if (document.visibilityState === 'visible') void read() }
    window.addEventListener(PIKO_OFFER_EVENT, again)
    document.addEventListener('visibilitychange', back)
    return () => { window.removeEventListener(PIKO_OFFER_EVENT, again); document.removeEventListener('visibilitychange', back) }
  }, [])
  return list
}

/** The picker's groups of endpoint models: one per host, below ACTIVATE's. */
export function endpointGroups(list: readonly EndpointModel[]): PwCodeModelGroup[] {
  const byHost = new Map<string, PwCodeModelGroup>()
  for (const m of list) {
    const g = byHost.get(m.host) ?? { label: m.host, description: `Your endpoint ${m.endpoint}`, items: [] }
    g.items.push({ value: m.id, label: m.model })
    byHost.set(m.host, g)
  }
  return [...byHost.values()]
}

/** A model's name as the chip shows it, with its endpoint's host. */
export function endpointLabel(list: readonly EndpointModel[], model: string): string | undefined {
  const m = list.find(x => x.id === model)
  return m ? `${m.model} · ${m.host}` : undefined
}

/** POST /api/chat/pwcode/{id}/move: unconfirmed, the sentence it would
 *  say; confirmed, the move. */
export async function moveChat(conversationId: string, model: string, confirmed: boolean): Promise<{ sentence?: string; moved?: boolean; error?: string }> {
  const r = await fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/move`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ model, confirmed }),
  })
  const d = (await r.json().catch(() => ({}))) as { error?: string; move?: { sentence?: string }; moved?: boolean }
  if (r.ok) return { moved: !!d.moved }
  if (r.status === 409 && d.move?.sentence) return { sentence: d.move.sentence }
  return { error: d.error ?? `The Studio answered ${r.status}.` }
}

/** What a send on an endpoint stopped at: its address changed in piko's
 *  list (moved), or a sign-in left in the endpoint daemon's empty folder. */
export type EndpointStop =
  | { kind: 'moved'; session?: string; name: string; was: string; now: string; message: string }
  | { kind: 'signIn'; message: string }

const stops = new Map<string, EndpointStop>()
const stopListeners = new Set<() => void>()
const tellStops = () => { for (const l of [...stopListeners]) l() }

export function setEndpointStop(conversationId: string | null | undefined, stop: EndpointStop): void {
  if (!conversationId) return
  stops.set(conversationId, stop)
  tellStops()
}

export function clearEndpointStop(conversationId: string | null | undefined): void {
  if (conversationId && stops.delete(conversationId)) tellStops()
}

/** A stop met by a session's own view, which knows its session, not its
 *  chat: kept under the session, and shown by the chat that has it. */
export const sessionKey = (session: string) => `session:${session}`

export function useEndpointStop(conversationId: string | null | undefined, sessionId?: string): EndpointStop | undefined {
  return useSyncExternalStore(l => { stopListeners.add(l); return () => { stopListeners.delete(l) } },
    () => (conversationId ? stops.get(conversationId) : undefined) ?? (sessionId ? stops.get(sessionKey(sessionId)) : undefined))
}

/** The stop an answer from the Studio carries, if any: a stream's error
 *  event or a session route's 409. */
export function endpointStopOf(payload: { message?: string; error?: string; endpoint?: { session?: string; name?: string; was?: string; now?: string }; endpointDaemon?: { signIn?: boolean } } | null | undefined): EndpointStop | undefined {
  const message = String(payload?.message ?? payload?.error ?? '')
  if (payload?.endpoint?.name) {
    const e = payload.endpoint
    return { kind: 'moved', name: e.name ?? '', was: e.was ?? '', now: e.now ?? '', message, ...(e.session ? { session: e.session } : {}) }
  }
  if (payload?.endpointDaemon?.signIn) return { kind: 'signIn', message }
  return undefined
}

/** Over the composer of a chat whose send on its endpoint stopped: at a new
 *  address, Continue goes on there and Not now leaves it; an endpoint gone
 *  from piko's list says so; a sign-in in the endpoint daemon's folder
 *  starts piko again with a new, empty one. */
export function EndpointStopNotice({ conversationId, sessionId }: { conversationId: string | null | undefined; sessionId?: string }) {
  const stop = useEndpointStop(conversationId, sessionId)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => { setError('') }, [stop])
  if (!stop || !conversationId) return null
  const clear = () => { clearEndpointStop(conversationId); if (sessionId) clearEndpointStop(sessionKey(sessionId)) }
  const run = async (url: string, after: () => void) => {
    setBusy(true); setError('')
    try {
      const r = await fetch(url, { method: 'POST' })
      const d = (await r.json().catch(() => ({}))) as { error?: string }
      if (!r.ok) throw new Error(d.error ?? `The Studio answered ${r.status}.`)
      after()
      clear()
    } catch (e) { setError(String((e as Error).message ?? e)) } finally { setBusy(false) }
  }
  if (stop.kind === 'signIn') {
    return (
      <div className="cred-banner pwcode-notice" data-testid="pwcode-endpoint-signin">
        <Callout variant="bar" tone="warning" title="piko for your endpoint found a sign-in">
          <p>{stop.message} Starting it again sets that folder aside and gives piko a new, empty one; this chat&apos;s session is not in it.</p>
          <span className="pwcode-restart">
            <Button variant="secondary" size="sm" disabled={busy} onClick={() => void run('/api/chat/pwcode/endpoint/start-again', () => {})}>{busy ? 'Starting…' : 'Start piko again'}</Button>
            {error && <span className="muted" role="alert">{error}</span>}
          </span>
        </Callout>
      </div>
    )
  }
  return (
    <div className="cred-banner pwcode-notice" data-testid="pwcode-endpoint-moved">
      <Callout variant="bar" tone="warning" title={stop.now ? `Your endpoint ${stop.name} has a new address` : `piko's list has no endpoint ${stop.name}`}>
        <p>{stop.now
          ? <>This chat was sent to {stop.was}. piko&apos;s list now sends {stop.name} to <strong>{stop.now}</strong>: nothing was sent there.</>
          : <>Nothing was sent. Add {stop.name} to piko&apos;s list again, or pick another model for this chat.</>}</p>
        <span className="pwcode-restart">
          {stop.now && <Button variant="secondary" size="sm" disabled={busy}
            onClick={() => void run(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/endpoint/continue`, () => {})}>{busy ? 'Continuing…' : `Continue on ${stop.now}`}</Button>}
          <Button variant="ghost" size="sm" disabled={busy} onClick={clear}>Not now</Button>
          {error && <span className="muted" role="alert">{error}</span>}
        </span>
      </Callout>
    </div>
  )
}

/** The chat's link read again: after a move, its session is none until the
 *  next message makes one on the model picked. */
export function chatMoved(conversationId: string): void {
  window.dispatchEvent(new CustomEvent('ade:chat-answered', { detail: { conversationId } }))
}

/** A pick in a chat with a session: one on the same owner (the same
 *  endpoint, or none) is the session's to take; one that
 *  crosses moves the chat, and says first what that sends. */
export function useMovePick(conversationId: string | null | undefined, current: string | null | undefined) {
  const [asked, setAsked] = useState<{ model: string; sentence: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const onPick = (model: string): boolean => {
    if (!conversationId || !model || endpointOf(model) === endpointOf(current)) return false
    setError('')
    void moveChat(conversationId, model, false).then(r => {
      if (r.sentence) setAsked({ model, sentence: r.sentence })
      else if (r.error) setError(r.error)
    })
    return true
  }
  const confirm = async () => {
    if (!conversationId || !asked) return
    setBusy(true); setError('')
    const r = await moveChat(conversationId, asked.model, true).finally(() => setBusy(false))
    if (r.error) { setError(r.error); return }
    setAsked(null)
    chatMoved(conversationId)
  }
  const notice = (asked || error) ? (
    <div className="cred-banner pwcode-notice" data-testid="pwcode-move">
      <Callout variant="bar" tone={asked ? 'info' : 'warning'} title={asked ? 'Move this chat?' : 'The chat was not moved'}>
        <p>{asked ? asked.sentence : error}</p>
        {asked && (
          <span className="pwcode-restart">
            <Button variant="secondary" size="sm" disabled={busy} onClick={() => void confirm()}>{busy ? 'Moving…' : 'Move the chat'}</Button>
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => { setAsked(null); setError('') }}>Cancel</Button>
            {error && <span className="muted" role="alert">{error}</span>}
          </span>
        )}
      </Callout>
    </div>
  ) : null
  return { onPick, notice }
}
