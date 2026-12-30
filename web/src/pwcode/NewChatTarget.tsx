import { Fragment, type ReactNode, type RefObject, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'
import createClient from 'openapi-fetch'
import { createPwCodeApi, type PwCodePaths, useStartLocation } from '@parallelworks/piko'
import { useChat } from '@parallelworks/ui/ai'
import { useTranslations } from 'use-intl'
import { type Machine, MachineChip, machineMenuEntries } from '../code/CodeStart'
import { Loader, type MenuEntry, menuDivider } from '@parallelworks/ui'
import { DirectoryPicker } from '../code/DirectoryPicker'
import { asksTools, ToolsChoice, ToolsMarkButton, useMachineTools } from '../code/machineTools'
import type { PageSession } from '../code/api'
import { VIEWER_CACHES_CLEARED } from '../viewerCache'
import { useAppConfig } from '../config'
import { NewChatMode, useAnsweredByPWCode } from './NewChatModel'
import { hereWords } from './session/ContextRow'
import { HELD_SAY, useModelHeld } from './ownModel'
import { clearModelPick, pickedModel } from './newChatPick'
import { hasStart, lastStart, type MachineFacts, modeOf, type NewChatStart, onStart, rememberStart, setDeployedMode, setMachineLimits, setStart, startOf, STUDIO_MACHINE } from './newChatStart'
import { PwCodeWords } from './PWCodeSession'
import { runsThere } from './useNewChatModel'
import { MachineLabel } from '../components/MachineLabel'
import { useLibraryShortcuts } from './libraryShortcuts'
import { CheckAgain, letHeldSendGo, SIGNIN_EVENT, type SignIn, signInBlocks, SignInSteps, useRowShowsSignIn, useSignInNow } from './signIn'
import { dockedComposers } from '../chat/composerBox'

/** Lists a machine's folders as the Studio reads them for this chat: on its
 *  own pw code machine as the person, on another through ACTIVATE. */
export const startApi = createPwCodeApi(createClient<PwCodePaths>({
  baseUrl: typeof location === 'undefined' ? '' : location.origin,
  fetch: (request: Request) => {
    const url = new URL(request.url)
    url.pathname = url.pathname.replace(/^\/api\/code\//, '/api/chat/pwcode/start/')
    return fetch(url, { method: request.method, headers: request.headers, signal: request.signal, credentials: 'same-origin' })
  },
}), { hidden: () => document.hidden })

/** GET /api/chat/pwcode/start: where a new pw code chat may start. */
interface StartListing {
  available: boolean
  /** Why piko is not offered, where it is not. */
  reason?: string
  /** The reason is piko on this computer not answering yet (its daemons
   *  take requests and answer none): asked again by itself. */
  stalled?: boolean
  machines: Machine[]
  /** The folders sessions worked in lately. */
  sessions: PageSession[]
  /** Where it starts by default. */
  machine?: string
  folder?: string
  /** The platform was asked for the person's other machines. */
  remote?: boolean
  /** Why the platform did not list them. */
  remoteError?: string
  /** The Studio's own machine alone (machines=own), before the others. */
  partial?: boolean
  /** The mode Settings starts new chats in, where it names one. */
  permissionMode?: string
}

const isOwn = (m: { id: string }) => m.id === STUDIO_MACHINE

const REREAD_MS = 5_000
/** How often, and how many times, the Studio's own machine is read again
 *  while its record names no limits (piko just installed, or slow to start):
 *  until then the mode list is not shown and no mode is sent. */
export const OWN_AGAIN_MS = 3_000
export const OWN_TRIES = 6
/** How often the Studio's own machine is read while piko there is not
 *  answering: the Studio answers that at once, and asks piko again itself
 *  every 10 s behind such a read. While piko answers it is asked afresh as
 *  often, since the Studio holds that it answers for a minute: a piko that
 *  stops answering is said within that. */
export const QUIET_AGAIN_MS = 10_000
/** How recent an answer that piko answers lets a first message's Send go
 *  at once, asking nothing: the row asks every QUIET_AGAIN_MS while shown,
 *  and the Studio may take 5 s over it where piko has just stopped. */
export const SEND_FRESH_MS = 15_000
/** How long a first message's Send waits for its ask of piko: past it, the
 *  Send goes as where the Studio does not answer the ask. An answering piko
 *  answers in milliseconds, one just started in under a second; a piko that
 *  has just stopped is known as such once the Studio's own wait for it ends,
 *  in 5 s, so this is a little longer: a shorter one would send into it. */
export const SEND_ASK_MS = 6_000

/** piko on the Studio's own machine is not answering now. */
export const ownQuiet = (d: { machines: { id: string; notAnswering?: boolean }[] }) => !!d.machines.find(isOwn)?.notAnswering

/** What the row says of piko on this computer not answering: chats on the
 *  endpoint go on only where its daemon answers. */
export const quietSay = (m: { endpointAnswers?: boolean }) =>
  `piko on this computer is not answering.${m.endpointAnswers ? ' Chats on your endpoint go on.' : ''}`

/** piko is not offered as piko on this computer is not answering yet. */
export const startStalled = (d: StartListing | null | undefined) => !!d && !d.available && !!d.stalled

/** What the row says then: the words stay in the box, and Send asks again. */
export const STALLED_SAY = 'piko on this computer is not answering, so nothing is sent yet. Your words stay in the box; Send asks piko again.'
/** And where the Studio's own assistant can answer: as its menu names it. */
export const STUDIO_GOES_ON = 'To go on now, choose Studio under What answers this conversation.'

/** The Studio's own machine's record names no limits: piko did not answer. */
export const limitsUnread = (d: { machines: { id: string; remoteMaxPermissionMode?: string | null; permissionModes?: readonly string[] | null }[] }) => {
  const own = d.machines.find(isOwn)
  return !!own && !own.remoteMaxPermissionMode && !own.permissionModes?.length
}

/** The person's other machines, as the picker says them: still on their
 *  way, not to be had (with why), or here, however many. */
export type RemoteState = { state: 'loading' } | { state: 'failed'; why: string } | { state: 'done' }

export interface StartRead {
  listing: StartListing | null
  remote: RemoteState
  /** Asks for the whole listing again. */
  retry: () => void
  /** Asks afresh whether piko on this computer answers (a Send), and takes
   *  what the Studio says: null where it did not answer. */
  askNow: () => Promise<StartListing | null>
  /** The Studio's last answer of this computer: when it came, and whether
   *  it said piko answers. */
  heard: () => Heard
}

export interface Heard { at: number; answers: boolean }

const startUrl = (persona: string | null, own: boolean, check = false) => {
  const q = new URLSearchParams()
  if (persona) q.set('persona', persona)
  if (own) q.set('machines', 'own')
  // Whether piko answers, asked afresh (server-go chat/pwcodestart.go).
  if (check) q.set('check', '1')
  const s = q.toString()
  return `/api/chat/pwcode/start${s ? `?${s}` : ''}`
}

/** The listing, in two reads at once: the Studio's own machine, which the
 *  Studio answers without the platform, so it can be chosen at once, and
 *  the whole listing, which waits on the platform and may be slow. */
export function useStartListing(persona: string | null): StartRead {
  const [listing, setListing] = useState<StartListing | null>(null)
  const [remote, setRemote] = useState<RemoteState>({ state: 'loading' })
  const [tries, setTries] = useState(0)
  const askRef = useRef<() => Promise<StartListing | null>>(async () => null)
  const heardRef = useRef<Heard>({ at: 0, answers: false })
  useEffect(() => {
    const hear = (d: StartListing) => { heardRef.current = { at: Date.now(), answers: d.available && !startStalled(d) } }
    // offered: what the listing shown says of piko being offered.
    let gone = false, at = 0, whole = false, offered = true
    // The Studio's own machine, read again while it names no limits, a few
    // times; while piko there is not answering, every QUIET_AGAIN_MS, which
    // asks nothing of piko itself.
    let asked = 0
    let again: ReturnType<typeof setTimeout> | undefined
    // watch: the next read asks afresh whether piko answers.
    let watch = false
    const later = (ms: number, fresh = false) => {
      if (gone || again) return
      watch = fresh
      again = setTimeout(askOwn, ms)
    }
    // Each answer of the Studio's own machine: where piko was not offered
    // or now is, it is the listing (the others read again once it is back).
    const took = (d: StartListing) => {
      if (!d.available || !offered) {
        const back = d.available && !offered
        offered = d.available
        setListing(d)
        if (back) { whole = false; read(false) }
        return
      }
      const own = d.machines.find(isOwn)
      if (own) setListing(l => (l ? { ...l, machines: l.machines.map(m => (isOwn(m) ? own : m)) } : d))
    }
    const soon = (d?: StartListing) => {
      if (d && (ownQuiet(d) || startStalled(d))) return later(QUIET_AGAIN_MS)
      if ((!d || limitsUnread(d)) && !gone && !again && asked < OWN_TRIES) {
        asked++
        return later(OWN_AGAIN_MS)
      }
      // piko answers: asked afresh now and then all the same, so the row
      // learns by itself that it stopped (the Studio holds an answer of
      // piko's for a minute, and the chat bar asks only once it knows).
      if (d?.available) later(QUIET_AGAIN_MS, true)
    }
    // While piko there is not answering, each read asks afresh: the
    // Studio's mark of a silent piko answers it at once.
    let quiet = false
    const askOwn = () => {
      again = undefined
      // A hidden page asks nothing; it reads again once shown (back).
      if (watch && document.hidden) return later(QUIET_AGAIN_MS, true)
      fetch(startUrl(persona, true, quiet || watch))
        .then(r => (r.ok ? r.json() as Promise<StartListing> : null))
        .then(d => {
          if (gone || !d) return
          hear(d)
          quiet = ownQuiet(d) || startStalled(d)
          took(d)
          soon(d)
        })
        .catch(() => soon())
    }
    askRef.current = async () => {
      const d = await fetch(startUrl(persona, true, true)).then(r => (r.ok ? r.json() as Promise<StartListing> : null)).catch(() => null)
      if (gone || !d) return d
      hear(d)
      quiet = ownQuiet(d) || startStalled(d)
      took(d)
      return d
    }
    const read = (first: boolean) => {
      at = Date.now()
      if (first) {
        fetch(startUrl(persona, true))
          .then(r => (r.ok ? r.json() as Promise<StartListing> : null))
          .then(d => {
            if (gone || !d || whole) return
            hear(d)
            quiet = ownQuiet(d) || startStalled(d)
            offered = d.available
            setListing(d)
            soon(d)
          })
          .catch(() => {})
      }
      fetch(startUrl(persona, false))
        .then(async r => {
          if (!r.ok) throw new Error(`The Studio answered ${r.status}.`)
          return r.json() as Promise<StartListing>
        })
        .then(d => {
          if (gone) return
          whole = true
          hear(d)
          quiet = ownQuiet(d) || startStalled(d)
          offered = d.available
          setListing(d)
          setRemote(d.remoteError ? { state: 'failed', why: d.remoteError } : { state: 'done' })
          soon(d)
        })
        .catch((e: Error) => {
          if (gone || whole) return
          setRemote({ state: 'failed', why: e.message.startsWith('The Studio') ? e.message : 'The Studio could not be reached.' })
        })
    }
    read(true)
    // A machine may have come on while the person was away from the tab.
    const back = () => { if (!document.hidden && Date.now() - at > REREAD_MS) read(false) }
    const changed = () => { whole = false; setListing(null); setRemote({ state: 'loading' }); read(true) }
    document.addEventListener('visibilitychange', back)
    window.addEventListener(VIEWER_CACHES_CLEARED, changed)
    return () => {
      gone = true
      clearTimeout(again)
      document.removeEventListener('visibilitychange', back)
      window.removeEventListener(VIEWER_CACHES_CLEARED, changed)
    }
  }, [persona, tries])
  const retry = useCallback(() => { setRemote({ state: 'loading' }); setTries(n => n + 1) }, [])
  const askNow = useCallback(() => askRef.current(), [])
  const heard = useCallback(() => heardRef.current, [])
  return { listing, remote, retry, askNow, heard }
}

/** What the machine menu says of the person's other machines, after the
 *  Studio's own: that they are loading, that they could not be listed
 *  (with Retry), or that there are none. Nothing where the platform is not
 *  asked for them. */
export function remoteEntries(read: StartRead): MenuEntry[] {
  const { listing, remote, retry } = read
  const none = () => {}
  if (remote.state === 'loading') {
    return [{ label: 'Loading clusters…', icon: <Loader inline decorative size={12} />, disabled: true, onClick: none }]
  }
  if (remote.state === 'failed') {
    return [
      { label: 'Could not list your clusters', description: remote.why, disabled: true, onClick: none },
      { label: 'Retry', onClick: retry },
    ]
  }
  if (listing?.remote && !listing.machines.some(m => m.id !== STUDIO_MACHINE)) {
    return [{ label: 'No clusters', description: 'None of your clusters takes new sessions from ACTIVATE now.', disabled: true, onClick: none }]
  }
  return []
}

/** entries with the remote ones after the Studio's own machine, before what
 *  can be done with the one chosen. */
function withRemote(entries: MenuEntry[], extra: MenuEntry[]): MenuEntry[] {
  if (!extra.length) return entries
  const at = entries.indexOf(menuDivider)
  return at < 0 ? [...entries, ...extra] : [...entries.slice(0, at), ...extra, ...entries.slice(at)]
}

/** What a start keeps of the machine it is on. */
const factsOf = ({ id, name, claudeCodeAllowed, claudeInstalled }: MachineFacts & { id: string }) => ({ id, name, claudeCodeAllowed, claudeInstalled })

/**
 * Where a new pw code chat starts, on the line under its composer until its
 * first message: the folder and the machine, with the Code page's own
 * controls, then what piko may do there without asking (NewChatMode). What
 * keeps it from starting, such as a sign-in, is said over the composer.
 * They start at the machine chosen last, where it still takes sessions, else
 * at what the Studio does by default, and the first message carries a choice
 * (newChatStart.ts). The mode is held to what the machine here takes, whose
 * limits this keeps from the listing. From then on the session's own
 * composer names them.
 */
export function NewChatTarget({ conversationId, persona, over }: {
  conversationId: string | null
  persona: string | null
  /** The place over the composer for what it says; without one, it is said
   *  with the controls. */
  over?: HTMLElement
}) {
  const { signIn } = useAppConfig()
  const t = useTranslations('agents')
  const { isStreaming, models } = useChat()
  const read = useStartListing(persona)
  const { listing, remote } = read
  // The Studio's own assistant has a model to answer with.
  const studioCan = (models?.length ?? 0) > 0
  // A first message asks piko afresh before it goes, piko answering or
  // not as the listing last said: the Studio may hold an answer of piko's
  // that is no longer so.
  useSendWhenAnswering(!!listing && (listing.available || startStalled(listing)), startStalled(listing), read.askNow, read.heard, conversationId)
  const start = useSyncExternalStore(onStart, () => startOf(conversationId))
  // What Check again found since the listing was read, by machine id.
  const [checked, setChecked] = useState<Record<string, SignIn>>({})
  // A sign-in found elsewhere (a message not sent, Check again in the chat)
  // is this row's too.
  useEffect(() => {
    const on = (e: Event) => {
      const s = (e as CustomEvent).detail?.signIn as SignIn | undefined
      if (s?.machineId) setChecked(c => ({ ...c, [s.machineId as string]: s }))
    }
    window.addEventListener(SIGNIN_EVENT, on)
    return () => window.removeEventListener(SIGNIN_EVENT, on)
  }, [])
  const machines = useMemo(() => (listing?.machines ?? []).map(m => (checked[m.id] ? { ...m, signIn: checked[m.id] } : m)), [listing, checked])
  const sessions = useMemo(() => listing?.sessions ?? [], [listing])
  // The machine chosen last is where this chat starts too, until the person
  // chooses here. Not with a persona, which only the Studio's own machine has.
  const set = useSyncExternalStore(onStart, () => hasStart(conversationId))
  useLayoutEffect(() => {
    const last = set || persona ? undefined : lastStart()
    if (last) setStart(conversationId, last)
  }, [set, persona, conversationId])
  const pickMachine = useCallback((id: string) => {
    const m = machines.find(x => x.id === id)
    const next: NewChatStart = m && id !== STUDIO_MACHINE ? { machine: factsOf(m) } : {}
    // A model picked stays with the chat where the machine runs it too.
    const model = pickedModel(conversationId)?.model
    if (model && id !== (startOf(conversationId).machine?.id ?? STUDIO_MACHINE) && !runsThere(model, next.machine ?? m ?? {})) clearModelPick(conversationId)
    setStart(conversationId, next)
    rememberStart(next)
  }, [conversationId, machines])
  const at = useStartLocation(machines, sessions, { saved: start.machine?.id ?? STUDIO_MACHINE, remember: () => {} })
  const machine = at.machine
  const other = !!machine && machine.id !== STUDIO_MACHINE
  const mode = useSyncExternalStore(onStart, () => modeOf(conversationId))
  const deployedMode = listing?.permissionMode
  useEffect(() => {
    if (listing) setDeployedMode(deployedMode)
    setMachineLimits(machines)
  }, [machines, listing, deployedMode])
  const waits = useModelHeld()
  const tools = useMachineTools(isOwn)
  const toolsThere = tools.view(machine)
  const asks = asksTools(toolsThere, machine)
  const ticked = start.tools ?? true
  // The person's libraries there, found beside the folder listing.
  const shortcuts = useLibraryShortcuts(listing?.available && machine ? machine.id : '')
  // The steps show here, so the chat's notice need not (signIn.tsx).
  // How pw code there stands is asked as the row opens, ahead of the
  // listing, which may be slow: a page never looks ready before it is known.
  const chosenId = machine?.id ?? start.machine?.id ?? STUDIO_MACHINE
  const now = useSignInNow(chosenId, !listing || listing.available)
  const stands = checked[chosenId] ?? now.signIn ?? machine?.signIn
  const codeWaits = !!now.device && stands?.state !== 'signed_in'
  const unsigned = signInBlocks(stands) || codeWaits
  const asking = !unsigned && (stands?.state === 'checking' || !!stands?.unreached)
  useRowShowsSignIn((!listing || listing.available) && unsigned)
  // piko turned out not to be offered (for one, the Studio finds its daemon
  // there signed out a moment after the row said so): a send the row held
  // just before goes on, so the chat says why.
  const notOffered = !!listing && !listing.available && !startStalled(listing)
  useEffect(() => { if (notOffered) letHeldSendGo() }, [notOffered])
  const standsAt = stands?.machine || machine?.name || 'the machine'
  const signInNote = unsigned && stands
    ? (
      <div className="pwcode-start-note warn machine-signin-note" role="status" data-testid="pwcode-start-signin">
        <SignInSteps key={chosenId} signIn={stands} device={now.device} machine={chosenId} name={standsAt} onChecked={() => {}} />
      </div>
    )
    : stands?.state === 'checking'
      ? <p className="pwcode-start-note" role="status" data-testid="pwcode-start-checking">Checking whether piko on {standsAt} is signed in to ACTIVATE…</p>
      : stands?.unreached
        ? (
          <div className="pwcode-start-note warn machine-signin-note" role="status" data-testid="pwcode-start-unreached">
            <p>{stands.message || `The Studio cannot reach ${standsAt} now.`}</p>
            {stands.detail && <details className="machine-signin-byhand"><summary>Details</summary><code>{stands.detail}</code></details>}
            <CheckAgain machine={chosenId} onChecked={() => {}} />
          </div>
        )
        : null

  // The machine chosen is no longer there to start on: back to the default,
  // as the row shows it. Not while the whole listing is on its way; one that
  // failed leaves the Studio's own to start on.
  const listed = remote.state !== 'loading'
  useEffect(() => {
    if (listed && listing && start.machine && !start.library && machine?.id !== start.machine.id) setStart(conversationId, {})
  }, [listed, listing, start.machine, start.library, machine?.id, conversationId])
  // A machine of the person's chosen already, as from the Library, that the
  // whole listing has yet to bring: the chip waits for it.
  const waiting = !!start.machine && remote.state === 'loading' && machine?.id !== start.machine.id

  // On another machine nothing is the default: the folder used there last,
  // else the home folder where it lists its folders.
  const recent = at.directories[0]?.path ?? ''
  const [home, setHome] = useState<{ id: string; path: string } | null>(null)
  const wantsHome = other && !start.folder && !recent && machine.directories === true ? machine.id : ''
  useEffect(() => {
    if (!wantsHome || home?.id === wantsHome) return
    let gone = false
    void startApi.listDirectories(wantsHome, '').then(({ data }) => {
      const path = data?.home ?? data?.path
      if (!gone && path) setHome({ id: wantsHome, path })
    }).catch(() => {})
    return () => { gone = true }
  }, [wantsHome, home])
  const folder = other
    ? start.folder || recent || (home?.id === machine.id ? home.path : '')
    : start.folder || listing?.folder || ''
  // What the row shows on another machine is what the message carries.
  useEffect(() => {
    if (!other || start.machine?.id !== machine.id) return
    // As listed now: one remembered may have gained Claude Code since.
    const facts = factsOf(machine)
    setStart(conversationId, { machine: facts, ...(start.library ? { library: start.library } : {}), ...(folder ? { folder } : {}), ...(asks ? { tools: ticked } : {}) })
    // The folder is kept with the machine, for a message sent before the
    // listing is back; one found for the Library is that chat's alone.
    if (!start.library && lastStart()?.machine?.id === machine.id) rememberStart({ machine: facts, folder })
  }, [other, machine, start.machine, start.library, folder, asks, ticked, conversationId])

  const said = (notes: ReactNode) => (over ? createPortal(<div className="pwcode-start">{notes}</div>, over) : notes)
  if (!listing) {
    // Until the Studio says where a chat may start, the chip says it is
    // looking, so the line does not appear out of nothing.
    return (
      <fieldset className="chat-line pwcode-start" data-testid="pwcode-start" aria-label="Where this chat starts" aria-busy="true">
        {signInNote && said(signInNote)}
        <MachineChip finding machine={undefined} items={[]} t={t} />
      </fieldset>
    )
  }
  if (!listing.available) {
    // piko not answering yet: said over the box, and the first message
    // waits in it (useSendWhenAnswering).
    if (!listing.stalled) return null
    return (
      <fieldset className="chat-line pwcode-start" data-testid="pwcode-start" aria-label="Where this chat starts">
        {said(
          <p className="pwcode-start-note warn" role="status" data-testid="pwcode-start-stalled">
            {STALLED_SAY}{studioCan && <> {STUDIO_GOES_ON}</>}
          </p>,
        )}
      </fieldset>
    )
  }
  const location = { ...at, pickMachine, directory: folder }
  // The machine that holds the Library's folder is not there to start on:
  // the chat says so, and takes the place of neither by itself.
  const lost = !waiting && !!start.library && (start.machine ? machine?.id !== start.machine.id : other)
  const placed = !!machine && !lost && !waiting
  const pickFolder = (path: string) => {
    if (other) setStart(conversationId, { ...start, library: undefined, folder: path })
    else setStart(conversationId, path === listing.folder ? {} : { folder: path })
  }
  const notes = [
    other && persona && (
      <p key="persona" className="pwcode-start-note warn" role="status" data-testid="pwcode-start-persona">
        The {persona} persona works only on this Studio's own piko machine: a session on {machine.name} has no way to take it from the Studio. Choose Default under Persona, or the Studio's machine.
      </p>
    ),
    lost && (
      <p key="lost" className="pwcode-start-note warn" role="status" data-testid="pwcode-start-lost">
        {start.folder} is on {start.library?.machineName ? <MachineLabel machine={{ id: start.machine?.id, name: start.library.machineName }} /> : 'another machine'}, which takes no new sessions now. Start this chat again from the Library once it does, or choose another machine here.
      </p>
    ),
    !lost && !waiting && signInNote && <Fragment key="signin">{signInNote}</Fragment>,
    !lost && !waiting && !other && machine?.notAnswering && (
      <p key="quiet" className="pwcode-start-note warn" role="status" data-testid="pwcode-start-quiet">{quietSay(machine)}</p>
    ),
    waits && conversationId && !unsigned && !asking && (
      <p key="held" className="pwcode-start-note" role="status">{HELD_SAY}</p>
    ),
    asks && toolsThere?.tools && <ToolsChoice key="tools" tools={toolsThere.tools} checked={ticked} disabled={isStreaming} onChange={on => setStart(conversationId, { ...start, tools: on })} />,
  ].filter(Boolean)
  return (
    <fieldset className="chat-line pwcode-start" data-testid="pwcode-start" disabled={isStreaming} aria-label="Where this chat starts">
      {notes.length > 0 && said(notes)}
      <span className="chat-line-where">
        {placed && <DirectoryPicker key={machine.id} api={startApi} machine={machine} directory={folder} recents={at.directories} shortcuts={shortcuts} onPick={pickFolder} />}
        {placed && <span className="chat-line-on">on</span>}
        <MachineChip finding={waiting} machine={lost || waiting ? undefined : machine} items={withRemote(machineMenuEntries(location, t, tools), remoteEntries(read))} t={t} here={hereWords(signIn)} />
        {placed && <ToolsMarkButton machine={machine} control={tools} mode={mode} />}
      </span>
      <NewChatMode conversationId={conversationId} machine={chosenId} machineName={machine?.name} />
      {tools.dialog}
    </fieldset>
  )
}

/** The new chat's composer: the chat package's, not a session's. */
const newComposer = (el: EventTarget | null) => {
  const c = el instanceof Element ? el.closest('.chat-composer') : null
  return c && !c.closest('.pwcode-session') ? c : null
}
const sendButtonOf = (composer: Element) => composer.querySelector<HTMLButtonElement>('button[aria-label^="Send"]')

/** Puts text in a composer's box as typing would, so the composer's own
 *  state takes it. */
function setBox(box: HTMLTextAreaElement, text: string): void {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(box, text)
  box.dispatchEvent(new Event('input', { bubbles: true }))
}

/**
 * A first message's Send (the button or Enter) goes at once where the
 * Studio said within SEND_FRESH_MS that piko on this computer answers, as
 * before. Else (piko said not to answer, or nothing heard of it lately, as
 * after the page was hidden) the Send is taken here first and asks afresh,
 * waiting at most SEND_ASK_MS. Where piko does not answer (stalled), or the
 * Studio did not answer the ask and piko was said not to answer, nothing is
 * sent and the words stay in the box; the row says why. Otherwise (piko
 * answers, or the Studio gives another reason, which the chat then says)
 * the same Send goes on.
 *
 * The Send goes on only as it was pressed: this chat's target still shown
 * (Studio chosen under What answers, or another chat opened, takes it
 * away), its composer still in the page, and its words still first in the
 * box. What was typed after them while the ask was out stays in the box as
 * text of its own: after the words that went, or, where they stay, on a
 * line below them. The listing becoming available ends the listeners, not
 * a Send under way.
 */
function useSendWhenAnswering(on: boolean, stalled: boolean, askNow: () => Promise<StartListing | null>, heard: () => Heard, chat: string | null): void {
  const stalledNow = useRef(stalled)
  stalledNow.current = stalled
  const shown = useRef(false)
  useLayoutEffect(() => { shown.current = true; return () => { shown.current = false } }, [])
  const chatNow = useRef(chat)
  chatNow.current = chat
  // On as the row that says piko does not answer is committed, before the
  // page is painted: a Send pressed as soon as the row shows is taken here,
  // never the plain way.
  useLayoutEffect(() => {
    if (!on) return
    let asking = false, passing = false
    // piko said to answer a moment ago: the Send goes as it is.
    const answersNow = () => {
      const h = heard()
      return h.answers && !stalledNow.current && Date.now() - h.at < SEND_FRESH_MS
    }
    const take = (e: Event, composer: Element) => {
      if (!asking && answersNow()) return
      e.preventDefault()
      e.stopPropagation()
      if (asking) return
      asking = true
      const box = () => composer.querySelector('textarea')
      const words = box()?.value ?? ''
      const pressedIn = chatNow.current
      const silentThen = stalledNow.current
      let timer = 0
      const late = new Promise<null>(r => { timer = window.setTimeout(() => r(null), SEND_ASK_MS) })
      void Promise.race([askNow(), late]).then(d => {
        window.clearTimeout(timer)
        asking = false
        const b = box()
        const now = b?.value ?? ''
        // What was typed after the words while the ask was out.
        const after = now !== words && now.startsWith(words) ? now.slice(words.length) : ''
        if (d ? startStalled(d) : silentThen) {
          // The words stay; what came after them goes on a line of its own.
          if (b && after && !after.startsWith('\n')) setBox(b, `${words}\n${after}`)
          return
        }
        if (!shown.current || chatNow.current !== pressedIn || !composer.isConnected || !b || (now !== words && !after)) return
        // The person's Send goes on, once, with the words pressed; what was
        // typed after them stays in the box.
        const button = sendButtonOf(composer)
        if (!button) return
        if (after) setBox(b, words)
        passing = true
        try { button.click() } finally { passing = false }
        if (!after) return
        // Back once the composer has emptied its box for the words sent, as
        // if typed then; where it keeps them, on a line below.
        let tries = 0
        const put = () => {
          const left = composer.isConnected ? box() : null
          if (!left) return
          if (left.value === words && ++tries < 20) { window.setTimeout(put, 10); return }
          setBox(left, left.value ? `${left.value}\n${after.replace(/^\n+/, '')}` : after)
        }
        put()
      })
    }
    const onKey = (e: KeyboardEvent) => {
      if (passing || e.key !== 'Enter' || e.shiftKey || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return
      const composer = e.target instanceof HTMLTextAreaElement ? newComposer(e.target) : null
      if (composer && e.target instanceof HTMLTextAreaElement && e.target.value.trim()) take(e, composer)
    }
    const onClick = (e: MouseEvent) => {
      if (passing) return
      const button = e.target instanceof Element ? e.target.closest('button') : null
      const composer = button && newComposer(button)
      if (composer && button === sendButtonOf(composer) && !button.disabled) take(e, composer)
    }
    document.addEventListener('keydown', onKey, true)
    document.addEventListener('click', onClick, true)
    return () => {
      document.removeEventListener('keydown', onKey, true)
      document.removeEventListener('click', onClick, true)
    }
  }, [on, askNow, heard])
}

/** The place over the open chat's composer, or the line under it, as a
 *  portal's host: the package has no slot for either. */
export function useByComposer(canvas: RefObject<HTMLElement | null>, on: boolean, where: 'over' | 'under'): HTMLElement {
  const [host] = useState(() => {
    const el = document.createElement('div')
    el.className = where === 'over' ? 'pwcode-start-host' : 'chat-line-host'
    return el
  })
  useEffect(() => {
    const root = canvas.current
    if (!on || !root) { host.remove(); return }
    const place = () => {
      const box = dockedComposers(root).find(e => !e.closest('.pwcode-session'))?.parentElement
      if (!box?.parentElement) { host.remove(); return }
      // On its side of the box, wherever among what else is there: another
      // part's host may be next to it, and two that each insisted on the
      // place beside the box would move each other without end.
      const side = where === 'over' ? Node.DOCUMENT_POSITION_FOLLOWING : Node.DOCUMENT_POSITION_PRECEDING
      if (host.parentElement === box.parentElement && host.compareDocumentPosition(box) & side) return
      if (where === 'over') box.before(host)
      else box.after(host)
    }
    place()
    const mo = new MutationObserver(place)
    mo.observe(root, { childList: true, subtree: true })
    return () => { mo.disconnect(); host.remove() }
  }, [canvas, on, host, where])
  return host
}

/** The line, where it belongs: a pw code chat with no session yet. */
export function NewChatTargetSlot({ conversationId, hasSession, persona, canvas }: {
  conversationId: string | null
  hasSession: boolean
  persona: string | null
  canvas: RefObject<HTMLElement | null>
}) {
  const on = useAnsweredByPWCode() && !hasSession
  const over = useByComposer(canvas, on, 'over')
  const under = useByComposer(canvas, on, 'under')
  return on ? createPortal(<PwCodeWords><NewChatTarget key={conversationId ?? ''} conversationId={conversationId} persona={persona} over={over} /></PwCodeWords>, under) : null
}
