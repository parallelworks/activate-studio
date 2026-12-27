import { useEffect, useState } from 'react'
import { switchEngine } from '../chatEngine'

/**
 * Whether piko can answer here, and the one next step where it cannot,
 * as the server reads it (GET /api/piko/offer). Every place that offers
 * piko (the chat's menu of what answers, Settings' piko part, the
 * checklist's step) shows this one state, so they never disagree. It holds
 * no secret: an endpoint is named by its host only.
 *
 *  - hidden: nothing is offered (AI features off, the offer turned off, or
 *    a Studio several people use, for anyone not an administrator).
 *  - missing: piko is not on this computer.
 *  - endpoint: piko is here, nothing answers it yet, and the Studio has an
 *    endpoint piko can use.
 *  - no-model: piko is here and nothing answers it.
 *  - ready: piko answers, as it does today.
 */
export type PikoState = 'hidden' | 'missing' | 'endpoint' | 'no-model' | 'ready'

/** How piko answers once ready: the pw CLI's ACTIVATE sign-in, or an
 *  endpoint handed to piko. One field, so another way can join them. */
export type PikoSignIn = 'pw' | 'endpoint'

/** A program running the pw Remove would take; studio: this Studio's own. */
export interface PikoUse { what: string; studio?: boolean }

export interface PikoOffer {
  state: PikoState
  signIn?: PikoSignIn | null
  /** The Studio's endpoint, by host. carries is false where it uses a
   *  setting piko cannot take, and why says which. */
  endpoint?: {
    host: string; carries: boolean; why?: string
    /** Where piko keeps the key it is given ('keychain' on a Mac, else
     *  'file'), and whether the Studio itself keeps it on this computer. */
    keeps?: 'keychain' | 'file'; kept?: boolean
    /** The person's own MCP servers by name, which piko connects too. */
    mcp?: string[]
  } | null
  /** The piko here: pw's (pw piko) or a standalone one. */
  installed?: { version: string; pikoVersion?: string; path: string; kind: 'pw' | 'piko' } | null
  /** What Install puts here, from where, to where. */
  install?: { version: string; pikoVersion?: string; size: number; from: string; to: string; kind: 'pw' | 'piko'; note?: string; sha256?: string; signedBy?: string } | null
  /** Making piko work in a new terminal: the line, the file it goes in,
   *  and whether the folder is on the login shell's PATH already. Where
   *  the file is a link or not writable, copy is the line to give. */
  /** The PATH line: file is "" for a shell whose start file the Studio
   *  does not write, and copy is set wherever it writes none. */
  path?: { line: string; file?: string; shell?: string; onPath: boolean; copy?: boolean; added?: boolean } | null
  /** Another pw on this Studio's platform (`pw upgrade`), looked for at most
   *  every six hours: a newer one, or an older one (older) where the
   *  platform went back. why is set where this pw is not ours to update,
   *  and command is then what to run, as whoever can. */
  update?: { version: string; pikoVersion?: string; notes?: string; why?: string; command?: string; older?: boolean
    /** The pw it replaces was chosen in Program: the press names the file first. */
    chosen?: boolean } | null
  /** The pw in use is the one the Studio installed, which it may remove. */
  ours?: boolean
  /** What Remove would take with it (read with the page's look): this
   *  Studio's way to clusters and its sign-in (studio), the endpoints the
   *  person added, which stay (kept), and the programs running that pw. */
  removal?: { studio?: boolean; kept?: number; inUse?: PikoUse[] } | null
  /** Another program called piko that comes first on the PATH. */
  otherPiko?: string | null
  /** Installing by hand on this computer's system: the one command, and
   *  the release page; on Windows, `official` where the command runs the
   *  platform's own installer (install.ps1). */
  byHand?: { command: string; page?: string; official?: boolean } | null
  /** Why Install cannot run here, where it cannot. */
  reason?: string
  /** reason is the platform not read now (not reached, say), which a
   *  second look may find otherwise: the dialog offers Try again. */
  again?: boolean
  /** What the network said, where reason says it in a sentence: under the
   *  dialog's Details. */
  detail?: string
  /** On this computer (Windows) only an ACTIVATE sign-in lets piko answer
   *  for now: nothing is installed, and no endpoint offered. */
  activateOnly?: boolean
  /** installed is a pw.exe the Studio does not run until it is chosen in
   *  Settings, Accounts, pw CLI (Windows, in the documented folder). */
  notUsed?: boolean
  /** Why piko for endpoints cannot start here, where pw is installed. */
  notStarted?: string
}

/** Where an install has got to (GET /api/piko/install). */
export interface PikoInstallProgress {
  phase: 'idle' | 'download' | 'verify' | 'install' | 'path' | 'endpoint' | 'start' | 'done' | 'failed'
  done?: number
  total?: number
  error?: string
  /** The phase a failed install failed in. */
  step?: string
  /** A failed install left nothing behind. */
  clean?: boolean
  /** The failed step meets the same however often it is tried (no folder
   *  with room for piko's socket): no Try again. */
  same?: boolean
  /** The release being installed: the platform's when Install was pressed. */
  version?: string
  /** What did not happen as asked, by phase. */
  notes?: { phase: string; text: string }[]
  /** The login file (~/.profile and the like) a login shell reads where,
   *  with the line in ~/.bashrc, it still does not find piko. */
  loginFile?: string
  /** piko has the Studio's endpoint and its list gives none of its models
   *  (its key refused, say): the way out is Settings, Accounts, not Try
   *  again. */
  accounts?: boolean
  /** The model the open chat answers on once piko has the Studio's
   *  endpoint. */
  model?: string
}

/** Sent when the state may have changed: an install, an endpoint saved. */
export const PIKO_OFFER_EVENT = 'ade:piko-offer-changed'

let last: PikoOffer | null = null
/** The offer as last read on this page, or null before any read. */
export const lastPikoOffer = (): PikoOffer | null => last

// Each offer read, numbered as it is asked, so what the server says of a
// chat after it (pikoGoneMark.ts) wins over an offer asked before.
let reads = 0
const readAt = new WeakMap<PikoOffer, number>()
/** How many offer reads this page has begun. */
export const pikoOfferReads = (): number => reads
/** Which read gave this offer (0 for none). */
export const pikoOfferReadAt = (o: PikoOffer | null): number => (o && readAt.get(o)) || 0

// The offer read again for every place that shows it, once at a time.
const told = new Set<(o: PikoOffer) => void>()
let again: Promise<PikoOffer> | null = null
/** Reads the offer again and gives it to every usePikoOffer: one read,
 *  however often it is asked for while it runs. */
export function readPikoOfferAgain(): Promise<PikoOffer> {
  again ??= readPikoOffer().then(o => { again = null; for (const t of [...told]) t(o); return o })
  return again
}

export async function readPikoOffer(withInstall = false, look = false): Promise<PikoOffer> {
  const n = ++reads
  try {
    // The platform is asked what it would install only for the dialog, and
    // for a newer pw only while Settings' piko page or the menu is open.
    const q = [withInstall && 'install=1', look && 'look=1'].filter(Boolean).join('&')
    const r = await fetch(q ? `/api/piko/offer?${q}` : '/api/piko/offer')
    if (!r.ok) return { state: 'hidden' }
    const o = await r.json() as PikoOffer
    last = o
    readAt.set(o, n)
    return o
  } catch {
    return { state: 'hidden' }
  }
}

/** The state, read when mounted and again whenever it may have changed. */
export function usePikoOffer(): PikoOffer | null {
  const [offer, setOffer] = useState<PikoOffer | null>(null)
  useEffect(() => {
    let gone = false
    const read = () => { void readPikoOffer().then(o => { if (!gone) setOffer(o) }) }
    // Back in front, the Studio looks again: piko may have been installed
    // in a terminal meanwhile.
    const back = () => { if (document.visibilityState === 'visible') read() }
    const given = (o: PikoOffer) => { if (!gone) setOffer(o) }
    read()
    told.add(given)
    window.addEventListener(PIKO_OFFER_EVENT, read)
    window.addEventListener('ade:model-access-changed', read)
    window.addEventListener('focus', read)
    document.addEventListener('visibilitychange', back)
    return () => {
      gone = true
      told.delete(given)
      window.removeEventListener(PIKO_OFFER_EVENT, read); window.removeEventListener('ade:model-access-changed', read)
      window.removeEventListener('focus', read); document.removeEventListener('visibilitychange', back)
    }
  }, [])
  return offer
}

/** What piko is, in the same words everywhere it is offered. */
export const PIKO_WHAT = 'An agent that reads and edits your files and runs the commands you approve.'

/** What the row says on Windows, where only an ACTIVATE sign-in lets piko
 *  answer: with pw that the Studio runs, and where pw is missing. */
export const WINDOWS = 'With an ACTIVATE sign-in piko answers here now. piko for an endpoint of yours is not on Windows yet.'
export const WINDOWS_NO_PW = 'piko comes with pw, which is not on this computer. With pw and an ACTIVATE sign-in piko answers here now; piko for an endpoint of yours is not on Windows yet.'
/** Where pw.exe is in the documented folder and the Studio does not run it. */
export const windowsNotUsed = (path: string) => `pw is at ${path}, which this Studio does not run until you choose it under Settings, Accounts, pw CLI. With it and an ACTIVATE sign-in piko answers here now; piko for an endpoint of yours is not on Windows yet.`

/** What the greyed row says for a state that is not ready. */
export function offerLine(o: PikoOffer): string {
  if (o.activateOnly) return o.state === 'missing' ? WINDOWS_NO_PW : o.notUsed && o.installed ? windowsNotUsed(o.installed.path) : WINDOWS
  switch (o.state) {
    case 'missing': return PIKO_WHAT
    case 'endpoint': return `Ready to use with ${o.endpoint?.host ?? 'your endpoint'}.`
    case 'no-model': return 'Needs a model.'
    default: return ''
  }
}

/** Whether piko is offered but cannot answer yet. */
export function offered(o: PikoOffer | null): o is PikoOffer {
  return !!o && (o.state === 'missing' || o.state === 'endpoint' || o.state === 'no-model')
}

/** piko's repository, and its documentation and release notes at a
 *  version ("0.14.0"). */
export const PIKO_REPO = 'https://github.com/parallelworks/piko'
export function pikoLinks(version?: string): { docs: string; release?: string } {
  const tag = version ? `v${version.replace(/^v/, '')}` : ''
  return tag
    ? { docs: `${PIKO_REPO}/tree/${tag}/docs`, release: `${PIKO_REPO}/releases/tag/${tag}` }
    : { docs: `${PIKO_REPO}/tree/main/docs` }
}

/** Opens the setup dialog wherever the page mounts it. */
export const PIKO_SETUP_EVENT = 'ade:piko-setup'
export function openPikoSetup(): void { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) }
/** Sent as the setup dialog closes, by Done, Escape or its X. */
export const PIKO_SETUP_CLOSED_EVENT = 'ade:piko-setup-closed'

/** Install and use is done: the open chat answers with piko, on model, the
 *  entry the Studio handed it. The first listener (the chat's engine
 *  button) takes it and marks it handled. Where none does (Settings, with
 *  no chat open), new chats start with piko all the same. */
export const PIKO_USE_ENDPOINT_EVENT = 'ade:piko-use-endpoint'
export interface PikoUseEndpoint { model?: string; handled?: boolean }
export function choosePikoEndpoint(model?: string): void {
  const detail: PikoUseEndpoint = { model }
  window.dispatchEvent(new CustomEvent<PikoUseEndpoint>(PIKO_USE_ENDPOINT_EVENT, { detail }))
  if (!detail.handled) switchEngine('pwcode', null).catch(() => { /* the menu still offers it */ })
}
