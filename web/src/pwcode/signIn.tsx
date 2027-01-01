import { Fragment, type ReactNode, useCallback, useEffect, useLayoutEffect, useState, useSyncExternalStore } from 'react'
import { Button, Callout } from '@parallelworks/ui'

/**
 * Whether pw code on a machine is signed in to ACTIVATE (server-go
 * pwcode/signin.go). The Studio says it where a machine is picked, before
 * a first message there, and in place of the error a turn there fails
 * with; Check again asks the machine afresh. The words, steps included,
 * come from the server, which keeps them in one place (SignInMessage).
 */
export interface SignIn {
  state: 'signed_in' | 'signed_out' | 'expired' | 'unknown' | 'checking'
  machine: string
  /** The id Check again names it by: "studio" for the Studio's own. */
  machineId?: string
  user?: string
  /** The platform host pw auth takes. */
  host?: string
  /** A few words for a row: "pw code not signed in to ACTIVATE". */
  label?: string
  /** What to do, with numbered steps. */
  message?: string
  detail?: string
  /** The machine did not answer at all, so this is not about a sign-in. */
  unreached?: boolean
  checkedAt?: string
}

/** Whether pw code there cannot answer for want of a sign-in. */
export const signInBlocks = (s: SignIn | undefined): boolean => !!s && (s.state === 'signed_out' || s.state === 'expired')

/** The machine id Check again names: the Studio's own is "studio". */
export async function checkSignIn(machine: string, conversation?: string | null): Promise<SignIn> {
  const res = await fetch('/api/chat/pwcode/signin/check', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ machine, ...(conversation ? { conversation } : {}) }),
  })
  const out = await res.json().catch(() => ({})) as SignIn & { error?: string; detail?: string }
  if (!res.ok) throw new Error(out.error ?? out.detail ?? `The Studio answered ${res.status}.`)
  return out
}

/** `code` in the message as code. */
function inline(text: string): ReactNode {
  return text.split(/(`[^`]+`)/).map((part, i) =>
    part.startsWith('`') && part.endsWith('`') && part.length > 1 ? <code key={i}>{part.slice(1, -1)}</code> : <Fragment key={i}>{part}</Fragment>)
}

/** The message as the server wrote it: paragraphs, and its numbered steps
 *  as a list. skipFirst leaves out its first paragraph, which a title
 *  over it already says. offer (Sign pw code in) goes after what is
 *  wrong, and the steps by hand fold under it. waiting: a code waits for
 *  approval, which is the one step there is, so the others are left out. */
export function SignInMessage({ text, skipFirst = false, offer, waiting = false }: { text: string; skipFirst?: boolean; offer?: ReactNode; waiting?: boolean }) {
  const all = text.split(/\n\s*\n/).map(b => b.trim()).filter(Boolean)
  const block = (b: string, i: number) => {
    const lines = b.split('\n')
    return lines.every(l => /^\d+\.\s/.test(l))
      ? <ol key={i}>{lines.map((l, j) => <li key={j}>{inline(l.replace(/^\d+\.\s+/, ''))}</li>)}</ol>
      : <p key={i}>{inline(b)}</p>
  }
  // With the offer: what is wrong, the offer and what it does, and the
  // steps by hand folded under their own line ("Or sign it in by hand:").
  const byHand = offer ? all.findIndex(b => /^Or sign it in by hand/i.test(b)) : -1
  if (offer && byHand >= 2) {
    return (
      <div className="machine-signin-message" data-testid="machine-signin-message">
        {!skipFirst && block(all[0], 0)}
        {offer}
        {!waiting && all.slice(1, byHand).map((b, i) => <p key={`o${i}`} className="muted">{inline(b)}</p>)}
        {!waiting && <details className="machine-signin-byhand">
          <summary>{all[byHand].replace(/:\s*$/, '')}</summary>
          {all.slice(byHand + 1).map((b, i) => block(b, i))}
        </details>}
      </div>
    )
  }
  const blocks = all.slice(skipFirst ? 1 : 0)
  return (
    <div className="machine-signin-message" data-testid="machine-signin-message">
      {blocks.map((b, i) => (i === 0 && offer ? <Fragment key={i}>{block(b, i)}{offer}</Fragment> : block(b, i)))}
    </div>
  )
}

/** Check again, and what it found. onChecked hears the machine's answer. */
export function CheckAgain({ machine, conversation, onChecked }: { machine: string; conversation?: string | null; onChecked: (s: SignIn) => void }) {
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  const run = useCallback(async () => {
    setBusy(true)
    setSaid('')
    try {
      const s = await checkSignIn(machine, conversation)
      // Whatever else shows this machine's sign-in hears it too.
      window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { signIn: { ...s, machineId: s.machineId || machine } } }))
      if (signInBlocks(s)) setSaid(`Still ${s.state === 'expired' ? 'expired' : 'not signed in'}.`)
      else if (s.unreached) setSaid('Still not reached.')
      else if (s.state === 'unknown') setSaid(s.detail || 'The Studio could not ask the machine. Try again in a moment.')
      onChecked(s)
    } catch (e) {
      setSaid((e as Error).message)
    } finally {
      setBusy(false)
    }
  }, [machine, conversation, onChecked])
  return (
    <span className="machine-signin-recheck">
      <Button variant="secondary" size="sm" onClick={() => { void run() }} disabled={busy} data-testid="pwcode-signin-check">{busy ? 'Checking…' : 'Check again'}</Button>
      {said && <span className="muted" role="status" data-testid="pwcode-signin-checked">{said}</span>}
    </span>
  )
}

/** The mark a machine row carries while pw code there is not signed in. */
export function SignInMark() {
  return <span className="machine-signin-mark" data-testid="pwcode-signin-mark" aria-hidden>!</span>
}

/** Fired with a SignIn when one is found: a chat's turn (with its
 *  conversationId), or Check again (with none). */
export const SIGNIN_EVENT = 'ade-pwcode-signin'

// Whether the new chat's row over the composer shows the steps
// (NewChatTarget), so the chat's notice does not show them twice.
let rowShows = 0
const rowListeners = new Set<() => void>()
const rowChanged = () => { for (const l of rowListeners) l() }
/** The row shows the steps while the component calling this is mounted. Told
 *  as they come and go, not after: a send in between would not be held. */
export function useRowShowsSignIn(on: boolean): void {
  useLayoutEffect(() => {
    if (!on) return
    rowShows++
    rowChanged()
    return () => { rowShows--; rowChanged() }
  }, [on])
}
const useRowShowing = () => useSyncExternalStore(l => { rowListeners.add(l); return () => rowListeners.delete(l) }, () => rowShows > 0)

/** Whether a new chat's row asks for a sign-in, which goes before anything
 *  else the page asks for. */
export const useSignInFirst = useRowShowing
/** Asks the row to look again (RowAsks). */
const ASK_EVENT = 'ade-pwcode-signin-ask'

/** The send the row held last: its composer and words, and when. */
let heldSend: { composer: Element; words: string; at: number } | null = null
/** How soon after a held send the row's going lets it go (letHeldSendGo). */
export const HELD_LET_GO_MS = 5_000

/** A send while the row asks for a sign-in: not sent, its words stay in the
 *  box. One made meanwhile at the machine's terminal is looked for, and the
 *  step is put under the person's hands. Whether the send was held. target
 *  is what the send was pressed on, in its composer. */
export function holdForSignIn(root: ParentNode | null, target?: EventTarget | null): boolean {
  if (rowShows === 0) return false
  const composer = target instanceof Element ? target.closest('.chat-composer') : null
  const words = composer?.querySelector('textarea')?.value
  heldSend = composer && words ? { composer, words, at: Date.now() } : null
  window.dispatchEvent(new CustomEvent(ASK_EVENT))
  focusSignIn(root)
  return true
}

/** The send the row held a moment ago, where the row then went as piko
 *  turned out not to be offered there: it goes on, as one made then would,
 *  so the chat says why, not nothing. Only with the same words in the same
 *  composer, and no row asking for a sign-in now. */
export function letHeldSendGo(): void {
  const h = heldSend
  heldSend = null
  if (!h || rowShows > 0 || Date.now() - h.at > HELD_LET_GO_MS || !h.composer.isConnected) return
  if (h.composer.querySelector('textarea')?.value !== h.words) return
  h.composer.querySelector<HTMLButtonElement>('button[aria-label^="Send"]')?.click()
}

/** Puts the focus on the sign-in's next button. */
export function focusSignIn(root: ParentNode | null): void {
  (root ?? document).querySelector<HTMLElement>('[data-testid="pwcode-device-open"], [data-testid="pwcode-device-start"]')?.focus()
}

/** How pw code on a machine stands as the page opens, and the device
 *  sign-in that waits there: GET /api/chat/pwcode/signin/now answers at
 *  once, and is asked again while the machine is being checked. */
export function useSignInNow(machine: string, on = true): { signIn?: SignIn; device?: DeviceSignInState; offered?: boolean } {
  const [now, setNow] = useState<{ of: string; signIn?: SignIn; device?: DeviceSignInState; offered?: boolean }>({ of: '' })
  useEffect(() => {
    if (!on || !machine) return
    let gone = false
    let timer = 0
    const read = () => {
      fetch(`/api/chat/pwcode/signin/now?machine=${encodeURIComponent(machine)}`)
        .then(r => (r.ok ? r.json() as Promise<{ signIn?: SignIn | null; device?: DeviceSignInState | null; offered?: boolean }> : null))
        .then(d => {
          if (gone || !d) return
          setNow({ of: machine, signIn: d.signIn ?? undefined, device: d.device ?? undefined, offered: !!d.offered })
          if (d.signIn?.state === 'checking') timer = window.setTimeout(read, 1000)
        })
        .catch(() => {})
    }
    const ask = () => {
      checkSignIn(machine).then(s => {
        if (!gone) window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { signIn: { ...s, machineId: s.machineId || machine } } }))
      }, () => {})
    }
    read()
    window.addEventListener(ASK_EVENT, ask)
    return () => { gone = true; window.clearTimeout(timer); window.removeEventListener(ASK_EVENT, ask) }
  }, [machine, on])
  return now.of === machine ? now : {}
}

/** Whether a device sign-in waits for approval on machine. It asks the
 *  Studio alone, which runs it. */
export const signInWaits = (machine: string): Promise<boolean> =>
  deviceCall('GET', '/api/chat/pwcode/signin/device', machine).then(deviceLive, () => false)

/** A chat with a session on machine, opened while pw code there is not
 *  signed in: its notice (PWCodeSignInNotice) shows from the start, not
 *  only once a message fails. */
export function SignInAtOpen({ conversationId, machine }: { conversationId: string; machine: string }) {
  const { signIn, device } = useSignInNow(machine)
  const waits = deviceLive(device ?? null) && signIn?.state !== 'signed_in'
  useEffect(() => {
    if (!signIn || !(signInBlocks(signIn) || waits)) return
    window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId, signIn: signInBlocks(signIn) ? signIn : { ...signIn, state: 'signed_out' } } }))
  }, [conversationId, signIn, waits])
  return null
}

/** What is wrong and the one next step: sign pw code in there, or, while a
 *  code waits for approval, that code alone. */
export function SignInSteps({ signIn, device, machine, name, conversation, skipFirst = false, onChecked }: { signIn: SignIn; device?: DeviceSignInState; machine: string; name: string; conversation?: string | null; skipFirst?: boolean; onChecked: (s: SignIn) => void }) {
  const [waiting, setWaiting] = useState(() => deviceLive(device ?? null))
  const offer = <DeviceSignIn machine={machine} name={name} device={device} onLive={setWaiting} />
  return (
    <>
      {signIn.message && signInBlocks(signIn)
        ? <SignInMessage text={signIn.message} skipFirst={skipFirst} offer={offer} waiting={waiting} />
        : <>{!skipFirst && <p>piko on {name} is not signed in to ACTIVATE.</p>}{offer}</>}
      {!waiting && <CheckAgain machine={machine} conversation={conversation} onChecked={onChecked} />}
    </>
  )
}

/**
 * Over the chat's composer, after a message pw code could not answer for
 * want of a sign-in: the steps and Check again, until it is signed in, pw
 * code answers there, or the person closes it.
 */
export function PWCodeSignInNotice({ conversationId }: { conversationId: string | null }) {
  const [notes, setNotes] = useState<Record<string, SignIn>>({})
  useEffect(() => {
    const on = (e: Event) => {
      const d = (e as CustomEvent).detail as { conversationId?: string; signIn?: SignIn }
      if (!d?.signIn) return
      const s = d.signIn
      if (!d.conversationId) {
        // Check again elsewhere found the machine signed in.
        if (!signInBlocks(s)) setNotes(n => Object.fromEntries(Object.entries(n).filter(([, v]) => signInMachineId(v) !== s.machineId)))
        return
      }
      const id = d.conversationId
      setNotes(n => {
        if (signInBlocks(s)) return { ...n, [id]: s }
        const { [id]: _, ...rest } = n
        return rest
      })
    }
    const answered = (e: Event) => {
      const id = (e as CustomEvent).detail?.conversationId as string | undefined
      if (id) setNotes(n => { const { [id]: _, ...rest } = n; return rest })
    }
    window.addEventListener(SIGNIN_EVENT, on)
    window.addEventListener('ade:chat-answered', answered)
    return () => {
      window.removeEventListener(SIGNIN_EVENT, on)
      window.removeEventListener('ade:chat-answered', answered)
    }
  }, [])
  const row = useRowShowing()
  const note = conversationId ? notes[conversationId] : undefined
  if (!note || !conversationId || row) return null
  const close = () => setNotes(n => { const { [conversationId]: _, ...rest } = n; return rest })
  const checked = (s: SignIn) => { if (!signInBlocks(s)) close() }
  return (
    <div className="cred-banner pwcode-notice" data-testid="pwcode-signin-notice">
      <Callout variant="bar" tone="warning" title={`piko on ${note.machine} is not signed in to ACTIVATE`}
        action={<Button variant="ghost" size="sm" onClick={close}>Dismiss</Button>}>
        <SignInSteps signIn={note} machine={signInMachineId(note)} name={note.machine} conversation={conversationId} skipFirst onChecked={checked} />
      </Callout>
    </div>
  )
}

/** The id Check again names for a sign-in a chat reported: its listing id
 *  when the server gave one, the Studio's own machine otherwise. */
export function signInMachineId(s: SignIn): string {
  return s.machineId || 'studio'
}

/** GET /api/chat/pwcode/signin: the sign-ins the Studio knows of. */
export function useSignIns(on: boolean): SignIn[] | null {
  const [list, setList] = useState<SignIn[] | null>(null)
  useEffect(() => {
    if (!on) return
    let gone = false
    const read = () => {
      fetch('/api/chat/pwcode/signin')
        .then(r => (r.ok ? r.json() as Promise<{ machines?: SignIn[] }> : null))
        .then(d => { if (!gone && d) setList(d.machines ?? []) })
        .catch(() => {})
    }
    read()
    window.addEventListener(SIGNIN_EVENT, read)
    return () => { gone = true; window.removeEventListener(SIGNIN_EVENT, read) }
  }, [on])
  return list
}

/** A device sign-in the Studio runs on a machine (server-go
 *  pwcode/devicesignin.go): pw there prints a code, the viewer approves it
 *  in their browser, and pw saves the sign-in in their home there. */
export interface DeviceSignInState {
  state: 'none' | 'starting' | 'waiting' | 'done' | 'expired' | 'canceled' | 'failed'
  machine?: string
  url?: string
  code?: string
  user?: string
  message?: string
  expiresAt?: string
}

const deviceLive = (s: DeviceSignInState | null) => !!s && (s.state === 'starting' || s.state === 'waiting')

async function deviceCall(method: 'GET' | 'POST', path: string, machine: string): Promise<DeviceSignInState> {
  const res = method === 'GET'
    ? await fetch(`${path}?machine=${encodeURIComponent(machine)}`)
    : await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ machine }) })
  const out = await res.json().catch(() => ({})) as DeviceSignInState & { error?: string; detail?: string }
  if (!res.ok) throw new Error(out.error ?? out.detail ?? `The Studio answered ${res.status}.`)
  return out
}

/**
 * Sign pw code in on <machine>: the Studio runs the sign-in there and shows
 * the code to approve, with Open, Copy and Cancel, until it is approved,
 * the code expires or the person cancels. A sign-in already running for
 * this person and machine (from another tab) is picked up.
 */
export function DeviceSignIn({ machine, name, device, onLive }: { machine: string; name: string; device?: DeviceSignInState; onLive?: (live: boolean) => void }) {
  const [st, setSt] = useState<DeviceSignInState | null>(device ?? null)
  const [err, setErr] = useState('')
  const [copied, setCopied] = useState(false)
  const [busy, setBusy] = useState(false)
  const apply = useCallback((s: DeviceSignInState) => {
    setSt(s)
    if (s.state === 'done') {
      window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { signIn: { state: 'signed_in', machine: name, machineId: machine, user: s.user } satisfies SignIn } }))
    }
  }, [machine, name])
  // One already running, from another tab.
  useEffect(() => {
    let gone = false
    deviceCall('GET', '/api/chat/pwcode/signin/device', machine).then(s => { if (!gone && deviceLive(s)) setSt(s) }).catch(() => {})
    return () => { gone = true }
  }, [machine])
  const live = deviceLive(st)
  useEffect(() => { onLive?.(live) }, [live, onLive])
  useEffect(() => {
    if (!live) return
    const t = window.setInterval(() => {
      deviceCall('GET', '/api/chat/pwcode/signin/device', machine).then(apply).catch(() => {})
    }, 2000)
    return () => window.clearInterval(t)
  }, [live, machine, apply])
  const start = async () => {
    setBusy(true); setErr(''); setCopied(false)
    try { apply(await deviceCall('POST', '/api/chat/pwcode/signin/device', machine)) } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  const cancel = async () => {
    try { apply(await deviceCall('POST', '/api/chat/pwcode/signin/device/cancel', machine)) } catch (e) { setErr((e as Error).message) }
  }
  const copy = () => {
    if (!st?.code) return
    void navigator.clipboard?.writeText(st.code).then(() => setCopied(true), () => {})
  }
  const label = `Sign piko in on ${name}`
  return (
    <div className="machine-signin-device" data-testid="pwcode-device-signin">
      {!live && st?.state !== 'done' && (
        <Button variant="primary" size="sm" onClick={() => { void start() }} disabled={busy} data-testid="pwcode-device-start">
          {busy ? 'Starting…' : st && st.state !== 'none' ? `${label} again` : label}
        </Button>
      )}
      {st?.state === 'starting' && <p className="muted" role="status">Starting the sign-in on {name}…</p>}
      {st?.state === 'waiting' && st.url && st.code && (
        <div className="machine-signin-code" role="status" data-testid="pwcode-device-code">
          <p>Open <a href={st.url} target="_blank" rel="noreferrer">{st.url}</a> and approve this code as yourself:</p>
          <p><code className="machine-signin-codevalue">{st.code}</code></p>
          <span className="machine-signin-recheck">
            <Button variant="primary" size="sm" onClick={() => window.open(st.url, '_blank', 'noopener')} data-testid="pwcode-device-open">Open</Button>
            <Button variant="secondary" size="sm" onClick={copy} data-testid="pwcode-device-copy">{copied ? 'Copied' : 'Copy code'}</Button>
            <Button variant="ghost" size="sm" onClick={() => { void cancel() }} data-testid="pwcode-device-cancel">Cancel</Button>
            <span className="muted">Waiting for approval…</span>
          </span>
        </div>
      )}
      {st && !live && st.state !== 'none' && st.message && (
        <p className={st.state === 'done' ? 'machine-signin-done' : 'muted'} role="status" data-testid="pwcode-device-said">{st.message}</p>
      )}
      {err && <p className="muted" role="status" data-testid="pwcode-device-said">{err}</p>}
    </div>
  )
}
