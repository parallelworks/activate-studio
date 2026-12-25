import { useEffect, useMemo, useRef } from 'react'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { clearKeyStop, setEndpointStop, type EndpointStop } from './endpoints'
import { type GoneContext, goneParts, goneWords } from './modelGone'

type Part = NonNullable<ChatMessage['parts']>[number]

/** The entry of piko's list a session's model is on, and whether the Studio
 *  made it (then the Studio gives its key again); older: piko holds an
 *  older key for it than the one saved in Settings, Accounts. */
export interface KeyOwner {
  name: string; ours: boolean; older?: boolean
  /** What the page knows of a reply's model, by the reply's id, where a
   *  failure may be its endpoint not serving it (modelGone.ts). */
  gone?: (replyId: string) => GoneContext | undefined
}

/** What a chat says where the endpoint refused the key of an entry the
 *  Studio handed piko (pikoinstall.Refused). piko's own advice, its
 *  `inference-servers auth` command, is for an entry the person made. The
 *  Studio gives piko the key saved in Settings, Accounts whenever it
 *  changes, so that key is the one refused: the notice beside says the same. */
export const REFUSED = 'The endpoint refused the key. Put the right key in Settings, Accounts.'

/** The same where piko holds an older key than the one saved (a change
 *  that did not reach it): the notice's button gives it again
 *  (pikoinstall.RefusedOlder). */
export const REFUSED_OLDER = 'The endpoint refused the key piko has, an older one than the key saved in Settings, Accounts. Press Give it the key again in the notice on this chat.'

/** What a failed turn's key line says once a later reply was answered: the
 *  key works again, so the line is no longer an alarm. */
export const REFUSED_THEN = 'The endpoint refused the key for this message. It has taken the key since.'
export const noKeyThen = (name: string) => `piko had no key for ${name} for this message. It has one since.`

/** piko could not read the key of the entry (pikoinstall.KeyUnread). */
export function keyUnread(text: string): boolean {
  const low = text.toLowerCase()
  return low.includes('inference server credential is unavailable') || low.includes('could not read the inference server token')
    || low.includes('could not read the inference server credential')
}

/** The endpoint refused the key piko sent it (pikoinstall.KeyRefused). */
export function keyRefused(text: string): boolean {
  return text.toLowerCase().includes('rejected its credential')
}

/** piko has no key for entry name now, and the way out (pikoinstall.NoKey). */
export function noKeySentence(name: string, ours: boolean): string {
  return ours
    ? `piko has no key for ${name} on this computer now. Press Give it the key again in the notice on this chat.`
    : `piko has no key for ${name} on this computer now. Run pw piko inference-servers auth ${name}`
}

/** What the session view says, once, while piko cannot reach the endpoint
 *  of a reply and tries again by itself; piko's own line is its detail. */
export const ENDPOINT_AWAY = 'The endpoint cannot be reached. piko tries again by itself. Stop ends the turn.'

/** The same in a reply that is over with nothing after piko's tries (its
 *  daemon ended during them): nobody tries again, and there is no Stop. */
export const ENDPOINT_WAS_AWAY = 'The endpoint could not be reached.'

/** piko's tries again ending a reply that is over, on a model that is not
 *  an endpoint's or for a call that reached it. */
export const TRIES_ENDED = 'The reply ended while piko was trying the model again.'

/** A line piko writes before it tries a model call again: a notice for
 *  each of its first tries, a warning for each after them, with no end. */
const RETRY = /Retrying in about [^\n]*\(attempt \d+\/\d+\)\s*$/i
const RETRY_ON = /Trying again in about [^\n]*Stop the turn to cancel\.?\s*$/i

const isRetry = (p: Part | undefined): p is Part & { kind: 'notice' | 'warning'; text: string } =>
  (p?.kind === 'notice' && RETRY.test(p.text)) || (p?.kind === 'warning' && RETRY_ON.test(p.text))

/** A try again for a model call that did not reach its server at all. */
const unreached = (text: string) => /^\s*Connection interrupted \(/i.test(text)

/** An error part's text as the chat says it: the Studio's words for a key
 *  piko could not read, or one the endpoint refused on an entry the Studio
 *  made; piko's own otherwise. */
function said(text: string, owner: KeyOwner | undefined): string {
  if (!owner?.name) return text
  if (keyUnread(text)) return noKeySentence(owner.name, owner.ours)
  if (keyRefused(text) && owner.ours) return owner.older ? REFUSED_OLDER : REFUSED
  return text
}

/**
 * A reply's parts as the session view draws them: a failed turn says what
 * failed once (piko writes the same words as a line and as an error; the
 * error stays), in the Studio's words where the key is the matter or the
 * endpoint does not serve the model (modelGone.ts). piko's
 * lines before each try again are one line, replaced and not stacked,
 * while they end the reply, with piko's latest line as its detail. In the
 * reply running now (live), on a session of an endpoint, a call that did
 * not reach it says ENDPOINT_AWAY, else piko's latest line is drawn as it
 * is. In a reply that is over they are what was so: ENDPOINT_WAS_AWAY, or
 * TRIES_ENDED, as no one tries again; none where its end is said apart
 * (told). Once anything comes after them (the reply, or the turn's end)
 * they are not drawn. The parts themselves where nothing changes.
 */
export function shownParts(parts: readonly Part[], owner?: KeyOwner, { live = false, told = false, id = '' }: Shown = {}): readonly Part[] {
  const errors = new Set(parts.filter(p => p.kind === 'error').map(p => (p as { text: string }).text.trim()))
  let changed = false
  const out: Part[] = []
  parts.forEach((p, i) => {
    if (p.kind === 'notice' && errors.has(p.text.trim())) { changed = true; return }
    if (isRetry(p)) {
      let end = i + 1
      while (isRetry(parts[end])) end++
      // Not the latest line of its run, or a run something came after.
      if (end < parts.length || end > i + 1) { changed = true; return }
      const away = !!owner?.name && unreached(p.text)
      if (live && !away) { out.push(p); return }
      changed = true
      if (!live && told) return
      out.push({ kind: 'notice', text: live ? ENDPOINT_AWAY : away ? ENDPOINT_WAS_AWAY : TRIES_ENDED, detail: p.text })
      return
    }
    if (p.kind === 'error') {
      // The endpoint does not serve the reply's model: said first, with
      // what the endpoint answered under Details as it came.
      const gone = goneWords(p.text, owner?.gone?.(id))
      if (gone) { changed = true; out.push(...goneParts(p.text, gone)); return }
      const text = said(p.text, owner)
      if (text !== p.text) { changed = true; out.push({ ...p, text }); return }
    }
    out.push(p)
  })
  return changed ? out : parts
}

/** How a reply is drawn: live, the reply running now (the view's
 *  streaming message); told, a reply that is over whose end the view says
 *  apart (the line over the message box of a turn piko's daemon ended);
 *  id, the reply's. */
export interface Shown { live?: boolean; told?: boolean; id?: string }

const TOLD: Shown = { told: true }

/** A message as the session view draws it (shownParts). */
export function shownMessage<M extends ChatMessage | null | undefined>(m: M, owner?: KeyOwner, shown?: Shown): M {
  if (!m || m.role === 'user' || !m.parts?.length) return m
  const parts = shownParts(m.parts, owner, { ...shown, id: m.id })
  return (parts === m.parts ? m : { ...m, parts }) as M
}

/** A session's messages as its view draws them, all of them replies that
 *  are over (the one running is the view's streaming message); the list
 *  itself when none changed. lastTold: the view says apart why the last
 *  reply did not finish. A reply that failed on its key, followed by one
 *  answered, says so as a quiet line: the key works again. */
export function shownMessages<L extends readonly ChatMessage[] | undefined>(list: L, owner?: KeyOwner, lastTold = false): L {
  if (!list) return list
  let changed = false
  const out = list.map((m, i) => { const s = shownMessage(m, owner, lastTold && i === list.length - 1 ? TOLD : undefined); if (s !== m) changed = true; return s })
  const keyLine = (p: Part): p is Part & { kind: 'error'; text: string } =>
    p.kind === 'error' && !!owner?.name && (p.text === REFUSED || p.text === REFUSED_OLDER || p.text === noKeySentence(owner.name, owner.ours))
  let answered = -1
  out.forEach((m, i) => { if (m.role !== 'user' && !m.parts?.some(p => p.kind === 'error')) answered = i })
  for (let i = 0; i < answered; i++) {
    const m = out[i]!
    if (m.role === 'user' || !m.parts?.some(keyLine)) continue
    out[i] = { ...m, parts: m.parts.map(p => (keyLine(p) ? { kind: 'notice' as const, text: p.text === REFUSED || p.text === REFUSED_OLDER ? REFUSED_THEN : noKeyThen(owner!.name) } : p)) }
    changed = true
  }
  return (changed ? out : list) as L
}

/** The way out over the composer where the session's last reply failed on
 *  its key: a key piko could not read, or one the endpoint refused on an
 *  entry the Studio made (EndpointStopNotice), with the reply's id. */
export function keyStopOf(list: readonly ChatMessage[] | undefined, owner?: KeyOwner): { id: string; stop: EndpointStop } | undefined {
  const last = list?.at(-1)
  if (!last || last.role === 'user' || !owner?.name) return undefined
  const end = last.parts?.at(-1)
  if (!end || end.kind !== 'error') return undefined
  if (keyUnread(end.text)) return { id: last.id, stop: { kind: 'noKey', name: owner.name, ours: owner.ours, message: noKeySentence(owner.name, owner.ours) } }
  if (keyRefused(end.text) && owner.ours) {
    const retry = wordsOf([...(list ?? [])].reverse().find(m => m.role === 'user'))
    return { id: last.id, stop: { kind: 'noKey', name: owner.name, ours: true, refused: true, message: owner.older ? REFUSED_OLDER : REFUSED, ...(owner.older ? { older: true } : {}), ...(retry.trim() ? { retry } : {}) } }
  }
  return undefined
}

/** A message's words: its content, else its text parts. */
function wordsOf(m: ChatMessage | undefined): string {
  if (!m) return ''
  if (typeof m.content === 'string' && m.content) return m.content
  return (m.parts ?? []).map(p => (p.kind === 'text' ? p.text : '')).join('')
}

/** Tells the key's way out over the composer (setEndpointStop under key)
 *  for a reply that failed while the chat is open: never for one already
 *  in the first list read once loaded, so a chat opened again after the
 *  key was given again, or Not now, says nothing. Its last message then is
 *  what was there, whoever the entry's owner turns out to be. A reply that
 *  comes after it and does not fail on the key takes it away: the key
 *  works. */
export function useKeyStopTold(key: string, loaded: boolean, list: readonly ChatMessage[] | undefined, owner?: KeyOwner): void {
  const stop = useMemo(() => (loaded ? keyStopOf(list, owner) : undefined), [loaded, list, owner])
  const seen = useRef<{ key: string; id: string } | null>(null)
  const lastId = list?.at(-1)?.id ?? ''
  const lastIsReply = !!list?.length && list.at(-1)?.role !== 'user'
  useEffect(() => {
    if (!loaded) return
    if (seen.current?.key !== key) { seen.current = { key, id: lastId }; return }
    if (!stop && lastIsReply && seen.current.id !== lastId) {
      seen.current = { key, id: lastId }
      clearKeyStop(key)
      return
    }
    if (!stop || seen.current.id === stop.id) return
    seen.current = { key, id: stop.id }
    setEndpointStop(key, stop.stop)
  }, [key, loaded, lastId, lastIsReply, stop])
}
