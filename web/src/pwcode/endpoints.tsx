import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { PwCodeModelGroup } from '@parallelworks/piko'
import { Button, Callout } from '@parallelworks/ui'
import { readNow, watch } from '../live'
import { accountsHref } from '../accounts'
import { PIKO_OFFER_EVENT, type PikoOffer, usePikoOffer } from './pikoOffer'
import type { FixedList } from './modelGone'

/**
 * A pw code chat on an endpoint of piko's own list (server-go
 * pwcode/endpointdaemon.go): its models, by the endpoint's host, for the
 * pickers; the move of a chat to another model's owner, which says what it
 * sends first; and the notices a send on an endpoint can stop at.
 */

/** One model of piko's list (GET /api/piko/models). */
/** ours: an entry the Studio made, whose key the Studio gives again;
 *  olderKey: piko holds an older key for it than the one saved in Settings,
 *  Accounts (pikoinstall OlderKey). */
export interface EndpointModel { id: string; model: string; endpoint: string; host: string; ours?: boolean; olderKey?: boolean }

const PREFIX = 'inference-server/'

/** The endpoint a model is on, '' for one that is on none. */
export function endpointOf(model: string | null | undefined): string {
  if (!model?.startsWith(PREFIX)) return ''
  const name = model.slice(PREFIX.length).split('/')[0] ?? ''
  return model.length > PREFIX.length + name.length + 1 ? name : ''
}

/** Whether a new chat's first message on model goes to the Studio's piko
 *  for endpoints, as the Studio decides it (server-go chat,
 *  endpointDaemonFor): on an entry the Studio made, whatever the ACTIVATE
 *  sign-in, or where no sign-in lets the account's piko answer. A chat on
 *  an entry the person made, signed in, is the account's piko's, as before
 *  the Studio had one for endpoints. */
export function endpointDaemonFor(model: string | null | undefined, models: EndpointModel[], offer: PikoOffer | null | undefined): boolean {
  const name = endpointOf(model)
  if (!name) return false
  return models.some(m => m.endpoint === name && m.ours) || (offer?.state === 'ready' && offer.signIn === 'endpoint')
}

/** endpointDaemonFor with piko's list and offer as the page has them. */
export function useEndpointDaemonFor(model: string | null | undefined): boolean {
  const { models } = useEndpointModels()
  return endpointDaemonFor(model, models, usePikoOffer())
}

/** An endpoint of piko's list that did not list its models. */
export interface EndpointFailure { endpoint: string; host: string; error: string; olderKey?: boolean }

/** Of an entry of piko's list (pikoinstall.EntryNote): read, its models
 *  were read from its endpoint just now and it listed some, so a model of
 *  it missing from them is not served; fixed, the line a reply on a model
 *  it does not serve says, where its list of models is fixed. */
export interface EntryNote { endpoint: string; read?: boolean; fixed?: FixedList }

/** What piko's list gave: its models, the endpoints that did not answer,
 *  and a note of each entry. */
export interface EndpointModels { models: EndpointModel[]; failed: EndpointFailure[]; entries?: EntryNote[] }

const NONE: EndpointModels = { models: [], failed: [], entries: [] }
let known: EndpointModels = NONE
let readAt = 0
let reading: Promise<void> | null = null
const listeners = new Set<() => void>()

/** How long an answer is kept: piko's list asks every endpoint without
 *  fixed models each time. */
export const KEEP_MS = 60_000
/** How long a read is waited for; the picker never waits for it. */
const READ_MS = 12_000

function read(force = false): Promise<void> {
  if (!force && readAt && Date.now() - readAt < KEEP_MS) return Promise.resolve()
  reading ??= fetch('/api/piko/models', { signal: AbortSignal.timeout(READ_MS) })
    .then(r => (r.ok ? r.json() : NONE))
    .then((d: Partial<EndpointModels>) => {
      known = { models: d.models ?? [], failed: d.failed ?? [], entries: d.entries ?? [] }
      readAt = Date.now()
      for (const l of [...listeners]) l()
    })
    .catch(() => {})
    .finally(() => { reading = null })
  return reading
}

/** Whether piko's list has been read, to an answer or to none. */
export function endpointModelsRead(list: EndpointModels): boolean { return list !== NONE }

/** Forgets the kept answer (tests). */
export function forgetEndpointModels(): void { known = NONE; readAt = 0; seenChanges = null }

/** Reads piko's list again now: Refresh models in a picker. */
export function refreshEndpointModels(): Promise<void> { return read(true) }

/** How often the count of the Studio's changes to piko's list is followed
 *  (GET /api/piko/changes, over the live socket: a few bytes where it says
 *  the same). */
const CHANGES_MS = 5_000
let seenChanges: number | null = null

/** A new count: the Studio changed piko's list (a key put right in
 *  Settings, Accounts or through the API reached piko), so what shows it
 *  is read again, piko's offer and the chat's listing too. */
function onChanges(v: { changes?: number } | null): void {
  const n = v?.changes
  if (typeof n !== 'number') return
  const was = seenChanges
  seenChanges = n
  if (was !== null && n !== was) window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT))
}

/** The models of piko's list, read again when piko's state may have
 *  changed (an endpoint handed over, removed), and when the page is back in
 *  front once the kept answer is a minute old, as a terminal may have
 *  changed the list. */
export function useEndpointModels(): EndpointModels {
  const list = useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => known)
  useEffect(() => {
    void read()
    const again = () => { void read(true) }
    const back = () => { if (document.visibilityState === 'visible') void read() }
    window.addEventListener(PIKO_OFFER_EVENT, again)
    // A key changed in Settings: piko's entry follows it, and the count
    // says when that is done; read now too.
    window.addEventListener('ade:model-access-changed', again)
    document.addEventListener('visibilitychange', back)
    const changes = watch<{ changes?: number }>('/api/piko/changes', CHANGES_MS, onChanges, () => {})
    return () => {
      changes.stop()
      window.removeEventListener(PIKO_OFFER_EVENT, again)
      window.removeEventListener('ade:model-access-changed', again)
      document.removeEventListener('visibilitychange', back)
    }
  }, [])
  return list
}

/** The picker's groups of endpoint models: one per host, below ACTIVATE's.
 *  An endpoint that did not list its models has its group too, which says
 *  why, with nothing to pick in it. */
export function endpointGroups(list: readonly EndpointModel[], failed: readonly EndpointFailure[] = []): PwCodeModelGroup[] {
  const byHost = new Map<string, PwCodeModelGroup>()
  for (const m of list) {
    // An entry called endpoint is not said twice.
    const g = byHost.get(m.host) ?? { label: m.host, description: /^endpoint$/i.test(m.endpoint) ? 'Your endpoint' : `Your endpoint ${m.endpoint}`, items: [] }
    g.items.push({ value: m.id, label: m.model })
    byHost.set(m.host, g)
  }
  for (const f of failed) {
    const g = byHost.get(f.host) ?? { label: f.host, items: [] }
    g.description = f.error
    if (!g.items.length) g.items.push({ value: `inference-server/${f.endpoint}/`, label: 'No models listed', disabled: true })
    byHost.set(f.host, g)
  }
  return [...byHost.values()]
}

/** Whether a chat's endpoint model is one its endpoint does not serve, as
 *  piko's list read it just now: its entry's models were read from the
 *  endpoint, which listed some, and not that one. A list that could not be
 *  read, or a fixed one, says nothing of it. */
export function notServed(list: EndpointModels | undefined, model: string | null | undefined): boolean {
  const name = endpointOf(model)
  if (!name || !list) return false
  return !!list.entries?.some(e => e.endpoint === name && e.read) && !list.models.some(m => m.id === model)
}

/** How entry name's fixed list of models is changed, for the line of a
 *  reply on a model it does not serve; undefined where its models are read
 *  from the endpoint, or the page has no word of the entry. */
export function fixedOf(list: EndpointModels | undefined, name: string): FixedList | undefined {
  return list?.entries?.find(x => x.endpoint === name)?.fixed
}

/** A model's name as the chip shows it: with its endpoint's host in the
 *  Studio's piko for endpoints (onEndpoint), where the chat's text goes;
 *  in the account's piko, by its entry's name (`<name>/<model>`), as v1.236
 *  named it. */
export function endpointLabel(list: readonly EndpointModel[], model: string, onEndpoint = true): string | undefined {
  if (!onEndpoint) return endpointOf(model) ? model.slice(PREFIX.length) : undefined
  const m = list.find(x => x.id === model)
  return m ? `${m.model} · ${m.host}` : undefined
}

/** POST /api/chat/pwcode/{id}/move: unconfirmed, the sentence it would
 *  say and the place it names (to); confirmed for that place, the move. A
 *  place that is another by then answers the new sentence, and nothing
 *  moves. */
export async function moveChat(conversationId: string, model: string, to?: string): Promise<{ sentence?: string; to?: string; moved?: boolean; error?: string }> {
  const r = await fetch(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/move`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(to === undefined ? { model, confirmed: false } : { model, confirmed: true, to }),
  })
  const d = (await r.json().catch(() => ({}))) as { error?: string; move?: { sentence?: string; to?: string }; moved?: boolean }
  if (r.ok) return { moved: !!d.moved }
  if (r.status === 409 && d.move?.sentence) return { sentence: d.move.sentence, to: d.move.to ?? '' }
  return { error: d.error ?? `The Studio answered ${r.status}.` }
}

/** What a send on an endpoint stopped at: its address changed in piko's
 *  list (moved), or a sign-in left in the endpoint daemon's empty folder. */
export type EndpointStop =
  | { kind: 'moved'; session?: string; name: string; wasName?: string; was: string; now: string; to: string; message: string }
  | { kind: 'signIn'; message: string }
  // retry: the words of the message the endpoint refused, which Retry
  // sends again; older: piko holds an older key than the one saved in
  // Settings, Accounts, so giving it again mends it.
  | { kind: 'noKey'; name: string; ours: boolean; message: string; refused?: boolean; older?: boolean; retry?: string }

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

/** A key's way out taken away (a reply answered since): other stops stay. */
export function clearKeyStop(key: string): void {
  if (stops.get(key)?.kind === 'noKey') clearEndpointStop(key)
}

/** The key works again: the model's state under Status and in the corner
 *  is asked for afresh, and piko's models and the chat's listing read
 *  again (PIKO_OFFER_EVENT), so none still says the key is refused. */
function keyWorks(): void {
  void fetch('/api/ai/health?fresh=1').catch(() => {}).finally(() => { readNow('/api/ai/health').catch(() => {}) })
  window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT))
}

/** A stop met by a session's own view, which knows its session, not its
 *  chat: kept under the session, and shown by the chat that has it. */
export const sessionKey = (session: string) => `session:${session}`

export function useEndpointStop(conversationId: string | null | undefined, sessionId?: string): EndpointStop | undefined {
  return useSyncExternalStore(l => { stopListeners.add(l); return () => { stopListeners.delete(l) } },
    () => (conversationId ? stops.get(conversationId) : undefined) ?? (sessionId ? stops.get(sessionKey(sessionId)) : undefined))
}

/** Whether a session's notice text is what the stop's notice says already
 *  (the Studio's sentence for it): that notice says it once, with its way
 *  out, and the session's own card is left out. */
export function saidByStop(text: unknown, stop: EndpointStop | undefined): boolean {
  return !!stop?.message && typeof text === 'string' && text.includes(stop.message)
}

/** The stop an answer from the Studio carries, if any: a stream's error
 *  event or a session route's 409. */
export function endpointStopOf(payload: { message?: string; error?: string; endpoint?: { session?: string; name?: string; wasName?: string; was?: string; now?: string; to?: string }; endpointDaemon?: { signIn?: boolean } } | null | undefined): EndpointStop | undefined {
  const message = String(payload?.message ?? payload?.error ?? '')
  if (payload?.endpoint?.name) {
    const e = payload.endpoint
    return {
      kind: 'moved', name: e.name ?? '', was: e.was ?? '', now: e.now ?? '', to: e.to ?? '', message,
      ...(e.wasName && e.wasName !== e.name ? { wasName: e.wasName } : {}), ...(e.session ? { session: e.session } : {}),
    }
  }
  if (payload?.endpointDaemon?.signIn) return { kind: 'signIn', message }
  return undefined
}

/** A notice in a session's composer stands in its flow, above the message
 *  box and as wide as it, and pushes the messages up; over the chat view
 *  it is a banner at the top, which the thread starts below. */
const IN_COMPOSER = 'pwcode-notice pwcode-notice-flow'

/** A chat whose send on its endpoint stopped: at a new address, Continue
 *  goes on there and Not now leaves it; an endpoint gone from piko's list
 *  says so; a sign-in in the endpoint daemon's folder starts piko again
 *  with a new, empty one. In a session's view it is in the composer
 *  (inComposer); in the chat view, over the thread. */
export function EndpointStopNotice({ conversationId, sessionId, inComposer, onRetry }: {
  conversationId: string | null | undefined; sessionId?: string; inComposer?: boolean
  /** Sends a message again, as the composer does: whether the session took it. */
  onRetry?: (text: string) => Promise<boolean>
}) {
  const stop = useEndpointStop(conversationId, sessionId)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // The Studio's answer named Settings, Accounts as the way out.
  const [accounts, setAccounts] = useState(false)
  // The key given again and taken: the refused message may be sent again.
  const [given, setGiven] = useState(false)
  const retried = useRef(false)
  useEffect(() => { setError(''); setAccounts(false); setGiven(false); retried.current = false }, [stop])
  if (!stop || !conversationId) return null
  const box = inComposer ? IN_COMPOSER : 'cred-banner pwcode-notice'
  const clear = () => { clearEndpointStop(conversationId); if (sessionId) clearEndpointStop(sessionKey(sessionId)) }
  const run = async (url: string, body: unknown, after: () => void, keep = false) => {
    setBusy(true); setError(''); setAccounts(false)
    try {
      const r = await fetch(url, { method: 'POST', ...(body ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {}) })
      const d = (await r.json().catch(() => ({}))) as Parameters<typeof endpointStopOf>[0] & { error?: string; accounts?: boolean }
      // The list has another address by now: that one is said, and asked.
      const again = r.status === 409 ? endpointStopOf(d) : undefined
      if (again) { setEndpointStop(conversationId, again); return }
      if (!r.ok) { setAccounts(!!d?.accounts); throw new Error(d?.error ?? `The Studio answered ${r.status}.`) }
      after()
      if (keep) setGiven(true)
      else clear()
    } catch (e) { setError(String((e as Error).message ?? e)) } finally { setBusy(false) }
  }
  // Sends the refused message again, once: the notice goes when the
  // session takes it.
  const retry = async (text: string) => {
    if (!onRetry || retried.current) return
    retried.current = true
    setBusy(true)
    const took = await onRetry(text).catch(() => false)
    setBusy(false)
    if (took) clear()
    else retried.current = false
  }
  if (stop.kind === 'noKey') {
    // piko could not read the endpoint's key (its Keychain item removed by
    // hand), or the endpoint refused an older key than the one saved in
    // Settings, Accounts (older: a change that did not reach piko): the
    // Studio gives it again where it handed it over, and says it worked
    // only once the endpoint lists its models with it ("check"); an entry
    // the person added is piko's own command's. The endpoint refused the
    // key saved in Settings, Accounts, which piko has: that is where it is
    // put right, as the line above says. The refused message is sent again
    // by Retry, once.
    const again = stop.refused && stop.retry && onRetry ? stop.retry : ''
    const giveAgain = stop.ours && (!stop.refused || !!stop.older)
    return (
      <div className={box} data-testid="pwcode-endpoint-nokey">
        <Callout variant="bar" tone={given ? 'success' : 'warning'} title={given ? `piko has the key for ${stop.name} again` : stop.refused ? `${stop.name} refused piko's key` : `piko has no key for ${stop.name}`}>
          {stop.refused || stop.ours
            // The title and the reply above say it; here is only the way
            // out, which for an entry of piko's own is its command.
            ? null
            : <p>piko has no key for {stop.name} on this computer now. Run <code>pw piko inference-servers auth {stop.name}</code></p>}
          {error && <p role="alert">{error}</p>}
          <span className="pwcode-restart">
            {giveAgain && !given && <Button variant="secondary" size="sm" disabled={busy}
              onClick={() => void run('/api/piko/endpoints', { use: 'studio', name: stop.name, check: true }, keyWorks, !!again)}>{busy ? 'Giving it…' : 'Give it the key again'}</Button>}
            {(accounts || (stop.refused && !stop.older)) && <Button variant="secondary" size="sm" onClick={() => { location.hash = accountsHref('endpoint') }}>Open Settings, Accounts</Button>}
            {again && <Button variant={given ? 'secondary' : 'ghost'} size="sm" disabled={busy} onClick={() => void retry(again)}>Retry</Button>}
            <Button variant="ghost" size="sm" disabled={busy} onClick={clear}>Not now</Button>
          </span>
        </Callout>
      </div>
    )
  }
  if (stop.kind === 'signIn') {
    return (
      <div className={box} data-testid="pwcode-endpoint-signin">
        <Callout variant="bar" tone="warning" title="piko for your endpoint found a sign-in">
          <p>{stop.message} Starting it again sets that folder aside and gives piko a new, empty one; this chat&apos;s session is not in it.</p>
          <span className="pwcode-restart">
            <Button variant="secondary" size="sm" disabled={busy} onClick={() => void run('/api/chat/pwcode/endpoint/start-again', null, () => {})}>{busy ? 'Starting…' : 'Start piko again'}</Button>
            {error && <span className="muted" role="alert">{error}</span>}
          </span>
        </Callout>
      </div>
    )
  }
  return (
    <div className={box} data-testid="pwcode-endpoint-moved">
      <Callout variant="bar" tone="warning" title={!stop.now ? `piko's list has no endpoint ${stop.name}` : stop.wasName ? `This chat's session is on your endpoint ${stop.name} now` : `Your endpoint ${stop.name} has a new address`}>
        <p>{!stop.now
          ? <>Nothing was sent. Add {stop.name} to piko&apos;s list again, or pick another model for this chat.</>
          : stop.wasName
            ? <>This chat was on your endpoint {stop.wasName}{stop.was ? <> ({stop.was})</> : null}. Its session is on {stop.name} at <strong>{stop.now}</strong> now: nothing was sent there.</>
            : stop.was
              ? <>This chat was sent to {stop.was}. piko&apos;s list now sends {stop.name} to <strong>{stop.now}</strong>: nothing was sent there.</>
              : <>The Studio does not know where this chat was sent before. piko&apos;s list sends {stop.name} to <strong>{stop.now}</strong>: nothing was sent there.</>}</p>
        <span className="pwcode-restart">
          {stop.now && <Button variant="secondary" size="sm" disabled={busy}
            onClick={() => void run(`/api/chat/pwcode/${encodeURIComponent(conversationId)}/endpoint/continue`, { to: stop.to }, () => {})}>{busy ? 'Continuing…' : `Continue on ${stop.now}`}</Button>}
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

/** A pick in a chat with a session (its notice in the composer): one the
 *  session's daemon takes is the session's to take; one that crosses to
 *  the other daemon moves the chat, and says first what that sends. In the
 *  Studio's piko for endpoints (onEndpoint) a session takes models of its
 *  own endpoint; in the account's, every model but one of an entry the
 *  Studio made (ours in models, piko's list), which only the Studio's
 *  piko for endpoints answers. */
export function useMovePick(conversationId: string | null | undefined, current: string | null | undefined, onEndpoint: boolean, models: readonly EndpointModel[]) {
  const [asked, setAsked] = useState<{ model: string; sentence: string; to: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const crosses = (model: string) => onEndpoint
    ? endpointOf(model) !== endpointOf(current)
    : !!endpointOf(model) && models.some(m => m.endpoint === endpointOf(model) && m.ours)
  const onPick = (model: string): boolean => {
    if (!conversationId || !model || !crosses(model)) return false
    setError('')
    void moveChat(conversationId, model).then(r => {
      if (r.sentence) setAsked({ model, sentence: r.sentence, to: r.to ?? '' })
      else if (r.error) setError(r.error)
    })
    return true
  }
  const confirm = async () => {
    if (!conversationId || !asked) return
    setBusy(true); setError('')
    const r = await moveChat(conversationId, asked.model, asked.to).finally(() => setBusy(false))
    // Another place by now: its sentence is asked instead.
    if (r.sentence) { setAsked({ model: asked.model, sentence: r.sentence, to: r.to ?? '' }); return }
    if (r.error) { setError(r.error); return }
    setAsked(null)
    chatMoved(conversationId)
  }
  const notice = (asked || error) ? (
    <div className={IN_COMPOSER} data-testid="pwcode-move">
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
