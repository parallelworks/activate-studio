import { useRef, useState, useSyncExternalStore } from 'react'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { Button, Callout } from '@parallelworks/ui'
import { accountsHref } from '../accounts'
import { openModelPicker } from './ownModel'
import { type GoneContext, goneWords, modelOf } from './modelGone'

/** The session's last reply, where it failed because the endpoint does not
 *  serve its model: its id, the model's name, and the words of the message
 *  it answered, which Retry sends again. */
export interface GoneReply { id: string; model: string; entry: string; retry: string }

/** The last reply of list as goneWords tells it, with the message before. */
export function goneReplyOf(list: readonly ChatMessage[] | undefined, ctx: GoneContext | undefined): GoneReply | undefined {
  const last = list?.at(-1)
  if (!last || last.role === 'user' || !ctx) return undefined
  // Its error, with nothing after it but piko's lines (the model picked
  // since is one: "Model: <id>").
  const parts = last.parts ?? []
  let at = parts.length - 1
  while (at >= 0 && parts[at]!.kind === 'notice') at--
  const end = parts[at]
  if (!end || end.kind !== 'error') return undefined
  const gone = goneWords(end.text, ctx)
  if (!gone) return undefined
  const asked = [...(list ?? [])].reverse().find(m => m.role === 'user')
  const retry = !asked ? '' : typeof asked.content === 'string' && asked.content ? asked.content : (asked.parts ?? []).map(p => (p.kind === 'text' ? p.text : '')).join('')
  return { id: last.id, model: gone.model, entry: modelOf(ctx.id).entry, retry }
}

// Replies whose notice was put away (Not now), or whose message was sent
// again: for as long as the page is open.
const putAway = new Set<string>()
const listeners = new Set<() => void>()
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }
function putAwayReply(id: string): void {
  putAway.add(id)
  for (const l of [...listeners]) l()
}

/** Forgets the notices put away (tests). */
export function forgetPutAway(): void { putAway.clear() }

/**
 * Over the message box of a session whose last reply failed because the
 * endpoint does not serve its model (the reply's card says so): Pick
 * another model opens the box's picker, and on the Studio's own entry with
 * a fixed list Open Settings, Accounts goes where the list is changed.
 * Once another model is picked, Retry sends the message again on it.
 * Not now puts it away; the next reply takes it away.
 */
export function ModelGoneNotice({ reply, current, ours, onRetry }: {
  reply: GoneReply | undefined
  /** The session's model now (an id). */
  current: string | null | undefined
  /** The Studio made the entry and its list is fixed in Settings. */
  ours?: boolean
  /** Sends a message again, as the composer does: whether the session took it. */
  onRetry?: (text: string) => Promise<boolean>
}) {
  const away = useSyncExternalStore(subscribe, () => (reply ? putAway.has(reply.id) : false))
  const [busy, setBusy] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  if (!reply || away) return null
  const now = modelOf(current)
  const picked = !!current && !(now.entry === reply.entry && now.model === reply.model)
  const pick = () => {
    // The message box this notice is over holds the picker.
    let el = box.current?.parentElement ?? null
    while (el && !el.querySelector('[data-testid="agents-model-chip"]')) el = el.parentElement
    openModelPicker(el)
  }
  const retry = async () => {
    if (!onRetry || !reply.retry.trim()) return
    setBusy(true)
    const took = await onRetry(reply.retry).catch(() => false)
    setBusy(false)
    if (took) putAwayReply(reply.id)
  }
  const nowName = now.model || current || ''
  return (
    <div ref={box} className="pwcode-notice pwcode-notice-flow" data-testid="pwcode-model-gone">
      <Callout variant="bar" tone={picked ? 'info' : 'warning'}
        title={picked ? `Send your message again on ${nowName}?` : `${reply.model} is no longer served by ${reply.entry}`}>
        <span className="pwcode-restart">
          {picked
            ? onRetry && reply.retry.trim() && <Button variant="secondary" size="sm" disabled={busy} onClick={() => void retry()}>{busy ? 'Sending…' : 'Retry'}</Button>
            : <Button variant="secondary" size="sm" onClick={pick}>Pick another model</Button>}
          {!picked && ours && <Button variant="ghost" size="sm" onClick={() => { location.hash = accountsHref('endpoint') }}>Open Settings, Accounts</Button>}
          <Button variant="ghost" size="sm" disabled={busy} onClick={() => putAwayReply(reply.id)}>Not now</Button>
        </span>
      </Callout>
    </div>
  )
}
