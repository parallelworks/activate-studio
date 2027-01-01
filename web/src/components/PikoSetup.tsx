import { useEffect, useId, useRef, useState } from 'react'
import { Button, Callout, Checkbox, CopyCodeBlock, Disclosure, ExternalLink, formatBytes, Modal, ProgressBar, Radio, RadioGroup } from '@parallelworks/ui'
import { CheckIcon } from '@parallelworks/ui/icons'
import { accountsHref } from '../accounts'
import { chatModel } from './accessShared'
import { openInstallPW } from './PikoWindows'
import { choosePikoEndpoint, PIKO_WHAT,
  offerLine, openPikoSetup, PIKO_OFFER_EVENT, PIKO_REPO, PIKO_SETUP_CLOSED_EVENT, PIKO_SETUP_EVENT, pikoLinks, readPikoOffer,
  type PikoInstallProgress, type PikoOffer,
} from '../pwcode/pikoOffer'

const endpointHereOf = (o: PikoOffer) => !!o.endpoint && o.endpoint.carries

/** A failed install that left nothing behind: what failed, as a sentence,
 *  then that nothing is half installed and Install starts over. */
export const cleanFailure = (error: string | undefined) =>
  `${(error ?? 'piko was not installed.').replace(/([^.!?])\s*$/, '$1.')} Nothing was left half installed. Press Install again: it starts over.`

const goAccounts = (row: 'endpoint' | 'activate') => { location.hash = accountsHref(row) }

/** What the dialog says before piko is given the endpoint's key: piko keeps
 *  it on this computer, where the Studio may hold it only in memory. */
export function keyKeptLine(e: PikoOffer['endpoint']): string {
  if (!e) return ''
  const where = e.keeps === 'keychain' ? 'in the Keychain' : 'in a file only you can read'
  return e.kept === false
    ? `This Studio holds the key for ${e.host} only while it runs. piko keeps it on this computer, ${where}, until you remove the endpoint.`
    : `piko keeps the key on this computer, ${where}.`
}

/**
 * The one next step for a state that is not ready: Install piko where it
 * is missing; Use this endpoint where piko is here and the Studio has an
 * endpoint it can use; else Add an endpoint and Sign in with ACTIVATE.
 */
export function PikoNextStep({ offer, size = 'sm' }: { offer: PikoOffer; size?: 'sm' | 'md' }) {
  // On Windows the ACTIVATE sign-in is the way, through the pw the Studio
  // runs: one it does not run yet is chosen in the same place.
  if (offer.activateOnly) {
    if (offer.state === 'missing') return <Button size={size} variant="secondary" onClick={openInstallPW}>Install pw yourself</Button>
    if (offer.state !== 'no-model') return null
    return <Button size={size} variant="secondary" onClick={() => goAccounts('activate')}>{offer.notUsed ? 'Choose it in Settings' : 'Sign in with ACTIVATE'}</Button>
  }
  switch (offer.state) {
    case 'missing':
      return <Button size={size} variant="secondary" disabled={!!offer.reason} onClick={openPikoSetup}>Install piko</Button>
    case 'endpoint':
      return offer.endpoint?.carries === false
        ? <Button size={size} variant="secondary" onClick={() => goAccounts('endpoint')}>Change the endpoint</Button>
        : <Button size={size} variant="secondary" onClick={openPikoSetup}>Use this endpoint</Button>
    case 'no-model':
      return <span className="piko-next-pair">
        <Button size={size} variant="secondary" onClick={() => goAccounts('endpoint')}>Add an endpoint</Button>
        <Button size={size} variant="ghost" onClick={() => goAccounts('activate')}>Sign in with ACTIVATE</Button>
      </span>
    default:
      return null
  }
}

/** The line under the row: the state's sentence, and why it waits where
 *  something stands in the way. */
export function pikoOfferText(offer: PikoOffer): string {
  const why = offer.state === 'endpoint' && offer.endpoint?.carries === false ? offer.endpoint.why : offer.reason
  return why ? `${offerLine(offer)} ${why}` : offerLine(offer)
}

/** Where piko comes from: its repository, its documentation and the
 *  release notes of the version shown. */
export function PikoLinks({ version }: { version?: string }) {
  const l = pikoLinks(version)
  return (
    <p className="piko-links">
      <ExternalLink href={PIKO_REPO}>Open source, Apache 2.0</ExternalLink>
      <ExternalLink href={l.docs}>Documentation</ExternalLink>
      {l.release && <ExternalLink href={l.release}>Release notes for {version?.replace(/^v/, '')}</ExternalLink>}
    </p>
  )
}

/**
 * piko in the chat's menu of what answers, greyed, where it cannot answer
 * yet: the row is reachable and says why (aria-disabled, its sentence its
 * description), and the next step is a real button beside it.
 */
export function PikoOfferRow({ offer, onStep }: { offer: PikoOffer; onStep?: () => void }) {
  const said = useId()
  return (
    <div className="persona-row piko-offer-row" data-testid="piko-offer-row" data-state={offer.state} onClickCapture={e => { if ((e.target as HTMLElement).closest('.piko-offer-step')) onStep?.() }}>
      <span className="piko-offer-text">
        <button type="button" className="piko-offer-name" aria-disabled="true" aria-describedby={said} onClick={e => e.preventDefault()}>
          <span className="persona-name">piko</span>
          <span id={said} className="muted">{pikoOfferText(offer)}</span>
        </button>
        <ExternalLink className="piko-what" href={PIKO_REPO}>What is piko?</ExternalLink>
      </span>
      <span className="piko-offer-step"><PikoNextStep offer={offer} /></span>
    </div>
  )
}

/** The sentence that gives the PATH line to add, naming the file only
 *  where the Studio knows which one the shell reads. */
export function pathAddTo(path: NonNullable<PikoOffer['path']>): string {
  return path.file
    ? `To use piko in a new terminal, add this line to ${path.file}.`
    : `To use piko in a new terminal, add this line to your shell's start file${path.shell ? ` (${path.shell})` : ''}.`
}

const PHASES: { id: PikoInstallProgress['phase']; label: (o: PikoOffer, p?: PikoInstallProgress | null) => string }[] = [
  { id: 'download', label: (o, p) => `Download ${o.install?.kind === 'piko' ? 'piko' : 'pw'} ${p?.version ?? o.install?.version ?? ''}`.trim() },
  { id: 'verify', label: o => (o.install?.kind === 'piko' ? 'Check its SHA-256 against the one this Studio holds' : "Check it against the platform's signed list") },
  { id: 'install', label: o => `Put it in ${o.install?.to ?? 'your folder'}${o.install?.kind === 'pw' ? ', with piko beside it' : ''}` },
  { id: 'path', label: o => `Add piko to ${o.path?.file ?? 'your shell'}` },
  { id: 'endpoint', label: o => `Give piko ${o.endpoint?.host ?? 'your endpoint'}` },
  { id: 'start', label: () => 'Start piko' },
]

/**
 * Install piko, and give it the Studio's endpoint, in one dialog. It says
 * what it puts where before anything happens, shows each step as it goes,
 * and once done the open chat answers from piko next; its draft stays.
 * Opened by openPikoSetup() from anywhere on the page.
 */
export function PikoSetupDialog() {
  const [open, setOpen] = useState(false)
  const [offer, setOffer] = useState<PikoOffer | null>(null)
  // How piko gets its model, chosen before the one press: the Studio's
  // endpoint, given as a step of the install, or the ACTIVATE sign-in of
  // Settings, Accounts, opened from the done page.
  const [use, setUse] = useState<'endpoint' | 'activate'>('endpoint')
  const useEndpoint = use === 'endpoint'
  const [usePath, setUsePath] = useState(true)
  const [progress, setProgress] = useState<PikoInstallProgress | null>(null)
  // This dialog installed piko: its steps stay listed (and ticked) when a
  // later step is tried again.
  const [ranInstall, setRanInstall] = useState(false)
  // Try again is reading the platform again.
  const [looking, setLooking] = useState(false)
  const modelHead = useId()
  const poll = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => {
    const on = () => {
      setProgress(null); setUse('endpoint'); setRanInstall(false); setOpen(true)
      void readPikoOffer(true).then(setOffer)
    }
    window.addEventListener(PIKO_SETUP_EVENT, on)
    return () => { window.removeEventListener(PIKO_SETUP_EVENT, on); clearTimeout(poll.current) }
  }, [])
  // Closed, however: where it was opened from may give the focus back.
  const wasOpen = useRef(false)
  useEffect(() => {
    if (wasOpen.current && !open) window.dispatchEvent(new CustomEvent(PIKO_SETUP_CLOSED_EVENT))
    wasOpen.current = open
  }, [open])

  const follow = () => {
    clearTimeout(poll.current)
    void fetch('/api/piko/install').then(r => r.json() as Promise<PikoInstallProgress>).then(p => {
      setProgress(p)
      // piko is installed when a step after the install failed: the offer
      // is read again, so the next press does only what is left.
      // piko's list may hold the entry by then, so the offer says ready with
      // no endpoint: the one this dialog gives is kept.
      if (p.phase === 'failed' && (p.step === 'endpoint' || p.step === 'start')) void readPikoOffer(true).then(o => setOffer(was => ({ ...o, endpoint: o.endpoint ?? was?.endpoint })))
      // Install and use: the open chat answers with piko on the endpoint
      // given, as the done page says, and new chats start with piko.
      // With no model to start on (the endpoint lists none that chats),
      // the chat moves still, and asks for one as it does.
      if (p.phase === 'done' && endpointHere && useEndpoint) choosePikoEndpoint(p.model)
      if (p.phase === 'done' || p.phase === 'failed') { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)); return }
      poll.current = setTimeout(follow, 400)
    }, () => setProgress(p => ({ phase: 'failed', step: p?.phase, error: 'The Studio stopped answering while piko was being installed, so what it left is not known.' })))
  }
  const start = async () => {
    if (!offer) return
    const install = offer.state === 'missing'
    if (install) setRanInstall(true)
    setProgress(install ? { phase: 'download', done: 0, total: offer.install?.size } : { phase: 'endpoint' })
    const r = await fetch('/api/piko/install', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ install, useEndpoint: endpointHere && useEndpoint, chatModel: endpointHere && useEndpoint ? chatModel() : undefined, addPath: !!offer.path && !offer.path.onPath && !offer.path.copy && usePath }),
    }).catch(() => null)
    if (!r || !r.ok) {
      const d = r ? await r.json().catch(() => ({})) as { error?: string } : {}
      setProgress({ phase: 'failed', error: d.error ?? 'The Studio could not start the install.' }); return
    }
    follow()
  }

  // The platform was not read (not reached, say): Try again reads it again,
  // and the install is offered once it answers.
  const lookAgain = () => {
    setLooking(true)
    void readPikoOffer(true).then(setOffer).finally(() => setLooking(false))
  }
  const close = () => { if (!progress || progress.phase === 'done' || progress.phase === 'failed') setOpen(false) }
  // Until pw is put in place, Cancel stops the install; nothing is kept.
  const stoppable = progress?.phase === 'download' || progress?.phase === 'verify'
  const stop = () => { void fetch('/api/piko/install/stop', { method: 'POST' }) }
  if (!offer) return <Modal open={open} onClose={close} title="piko" size="md"><p className="muted">Reading what this computer has…</p></Modal>

  const installing = offer.state === 'missing'
  // Steps of an install: this one's, or the one before a step tried again.
  const listsInstall = installing || ranInstall
  // piko has the endpoint and lists none of its models (its key refused):
  // nothing here changes that, the endpoint's settings do.
  const toAccounts = progress?.phase === 'failed' && !!progress.accounts
  // A start that meets the same however often it is tried (no folder with
  // room for piko's socket): only Close.
  const same = progress?.phase === 'failed' && !!progress.same
  const retry = !toAccounts && !same && progress?.phase === 'failed' && offer.state !== 'missing' && endpointHereOf(offer) && use === 'endpoint' && (progress.step === 'endpoint' || progress.step === 'start')
  const endpointHere = !!offer.endpoint && offer.endpoint.carries
  const host = offer.endpoint?.host
  const running = !!progress && progress.phase !== 'done' && progress.phase !== 'failed'
  const title = listsInstall ? 'Install piko' : `Use ${host ?? 'your endpoint'} in piko`
  const pathTick = !!offer.path && !offer.path.onPath && !offer.path.copy
  const pathStep = pathTick && usePath
  const steps = PHASES.filter(p => (p.id !== 'endpoint' || (endpointHere && useEndpoint)) && (p.id !== 'path' || pathStep) && (listsInstall || p.id === 'endpoint' || p.id === 'start') && (p.id !== 'start' || (endpointHere && useEndpoint)))
  const at = progress ? steps.findIndex(s => s.id === (progress.phase === 'failed' ? progress.step : progress.phase)) : -1
  const noted = (id: string) => progress?.notes?.find(n => n.phase === id)
  const doneAll = progress?.phase === 'done'
  // Where the Studio did not put piko on a new terminal's PATH, the done
  // page gives the line: in its text where the Studio could not, under
  // Details where the person took the tick off.
  const path = installing && offer.path && !offer.path.onPath ? offer.path : null
  const pathLeft = !!path && (!!path.copy || !!noted('path'))
  const pathByChoice = !!path && pathTick && !usePath
  const pathCopy = path && <CopyCodeBlock text={path.line} label="PATH line">{path.line}</CopyCodeBlock>

  const footer = doneAll
    ? <Button variant="primary" onClick={() => setOpen(false)}>Done</Button>
    : same
    ? <Button variant="primary" onClick={close}>Close</Button>
    : toAccounts
    ? <>
      <Button variant="ghost" onClick={close}>Close</Button>
      <Button variant="primary" onClick={() => { setOpen(false); goAccounts('endpoint') }}>Open Settings, Accounts</Button>
    </>
    : <>
      <Button variant="ghost" disabled={running && !stoppable} onClick={running ? stop : close}>Cancel</Button>
      {!progress && offer.reason && offer.again
        ? <Button variant="primary" disabled={looking} onClick={lookAgain}>{looking ? 'Trying…' : 'Try again'}</Button>
        : <Button variant="primary" disabled={running || !!offer.reason} onClick={() => void start()}>
        {running ? (listsInstall ? 'Installing…' : 'Working…') : retry ? 'Try again' : installing ? (endpointHere && useEndpoint ? 'Install and use my endpoint' : 'Install') : 'Use this endpoint'}
      </Button>}
    </>

  return (
    <Modal open={open} onClose={close} title={title} size="md" footer={footer} dismissible={!running} data-testid="piko-setup-dialog">
      {!progress && <>
        <p>{installing
          ? `${PIKO_WHAT} It answers in a chat here.`
          : `piko is on this computer. It answers chats here with the model your Studio already uses at ${host}.`}</p>
        {!installing && endpointHere && <p className="muted" data-testid="piko-key-kept">{keyKeptLine(offer.endpoint)}</p>}
        {installing && offer.install && (
          <p className="piko-from">
            From {offer.install.from}: {offer.install.kind === 'pw' ? `pw ${offer.install.version}${offer.install.pikoVersion ? ` with piko ${offer.install.pikoVersion.replace(/^v/, '')}` : ', which carries piko'}` : `piko ${offer.install.version.replace(/^v/, '')}`}, {formatBytes(offer.install.size)}.
          </p>
        )}
        {installing && offer.otherPiko && <Callout tone="warning">Another program called piko comes first in a terminal here: <code>{offer.otherPiko}</code>. The Studio uses its own; in a terminal, run it by its full path.</Callout>}
        {installing && (endpointHere
          ? <div className="piko-model-choice">
            <p className="piko-section-head" id={modelHead}>Model</p>
            <RadioGroup aria-labelledby={modelHead} value={use} onValueChange={v => setUse(v === 'activate' ? 'activate' : 'endpoint')}>
              <label className="piko-choice"><Radio value="endpoint" aria-label="Use my endpoint" />
                <span className="piko-choice-text"><span>Use my endpoint, {host}, the one this Studio uses</span>
                  <span className="piko-choice-note muted" data-testid="piko-key-kept">{keyKeptLine(offer.endpoint)}</span></span></label>
              <label className="piko-choice"><Radio value="activate" aria-label="Sign in to ACTIVATE" />
                <span className="piko-choice-text"><span>Sign in to ACTIVATE</span>
                  <span className="piko-choice-note muted">Opens Settings, Accounts after the install.</span></span></label>
            </RadioGroup>
          </div>
          : <p className="muted">{offer.endpoint && !offer.endpoint.carries
            ? `${host} cannot be given to piko: ${offer.endpoint.why} piko then needs another endpoint or an ACTIVATE sign-in.`
            : 'piko then needs a model: an endpoint of yours, or an ACTIVATE sign-in.'}</p>)}
        {installing && pathTick && <label className="piko-endpoint-tick"><Checkbox checked={usePath} onCheckedChange={v => setUsePath(!!v)} /> Also use piko in a terminal</label>}
        {offer.reason && <Callout tone="warning">{offer.reason}</Callout>}
        <Disclosure className="piko-by-hand" summary="Details">
          {offer.detail && <section className="piko-details-part" data-testid="piko-reason-detail">
            <p className="piko-by-hand-head">What the network said</p>
            <p className="muted"><code>{offer.detail}</code></p>
          </section>}
          {endpointHere && useEndpoint && <section className="piko-details-part" data-testid="piko-endpoint-details">
            <p className="piko-by-hand-head">Where your chats go</p>
            <p>piko sends chats on this endpoint to {host} and nowhere else, with an ACTIVATE sign-in or without. Commands can still reach the network: piko asks before each one, except in the Auto and Bypass modes. In a terminal, piko can also read web pages, without asking.</p>
            {!!offer.endpoint?.mcp?.length && <p className="muted">Your own MCP servers connect too, when a session starts: {offer.endpoint.mcp.join(', ')}.</p>}
            <p className="muted">Commands piko runs for these chats are not signed in to ACTIVATE, so <code>pw clusters ls</code> there says you are not signed in, even where you are.</p>
          </section>}
          {installing && offer.install && <section className="piko-details-part">
          <p className="piko-by-hand-head">What it installs</p>
          <p>It goes in <code>{offer.install.to}</code>{offer.install.kind === 'pw' ? ', with piko beside it' : ''}.</p>
          {offer.path && !offer.path.onPath && (offer.path.copy
            ? <><p className="muted">{offer.path.file
                ? <>To use piko in a new terminal too, add this line to <code>{offer.path.file}</code> yourself: the Studio leaves that file as it is.</>
                : <>To use piko in a new terminal too, add this line to your shell&apos;s start file{offer.path.shell ? <> ({offer.path.shell})</> : null} yourself, so it finds <code>{offer.install?.to ?? '~/.local/bin'}</code>.</>}</p>
                <CopyCodeBlock text={offer.path.line} label="PATH line">{offer.path.line}</CopyCodeBlock></>
            : <><p className="muted">&quot;Also use piko in a terminal&quot; adds this line to <code>{offer.path.file}</code>. Remove takes it out again.</p>
                <pre className="piko-path-line">{offer.path.line}</pre></>)}
          {offer.install.sha256 && (
            <dl className="piko-facts">
              <dt>SHA-256</dt><dd><code>{offer.install.sha256}</code></dd>
              <dt>Signed</dt><dd>{offer.install.signedBy ?? (offer.install.kind === 'pw' ? "Not signed by a developer certificate yet. The Studio checks it against the platform's signed list before it runs anything." : 'Not signed by a developer certificate yet. The Studio checks the SHA-256 above before it runs anything.')}</dd>
            </dl>
          )}
          {offer.install.note && <p className="muted">{offer.install.note}</p>}
          <PikoLinks version={offer.install.pikoVersion} />
          </section>}
          {!installing && <PikoLinks version={offer.installed?.pikoVersion} />}
          {installing && offer.byHand && <section className="piko-details-part">
            <p className="piko-by-hand-head">Install it yourself</p>
            <CopyCodeBlock text={offer.byHand.command} label="Install command">{offer.byHand.command}</CopyCodeBlock>
            <p className="muted">{offer.byHand.page ? <>Or download it from <ExternalLink href={offer.byHand.page}>the release page</ExternalLink>. </> : null}The Studio finds piko once it is there, when you come back to this window.</p>
          </section>}
        </Disclosure>
      </>}
      {progress && (
        <ol className="piko-steps" aria-live="polite" aria-label={listsInstall ? 'Installing piko' : 'Setting up piko'} data-testid="piko-install-steps">
          {steps.map((s, i) => {
            const failed = progress.phase === 'failed'
            const state = noted(s.id) ? 'noted'
              : doneAll || i < at ? 'done'
              : i === at ? (failed ? 'failed' : 'now') : 'later'
            return (
              <li key={s.id} className={`piko-step ${state}`} data-phase={s.id} data-step-state={state}>
                <span className="piko-step-mark" aria-hidden="true">{state === 'done' ? <CheckIcon /> : state === 'noted' ? '!' : state === 'failed' ? '×' : i + 1}</span>
                <span>{s.label(offer, progress)}<span className="sr-only">{state === 'done' ? ': done' : state === 'now' ? ': now' : state === 'failed' ? ': failed' : state === 'noted' ? ': not done' : ''}</span></span>
                {state === 'now' && s.id === 'download' && progress.total
                  ? <span className="piko-step-bar"><ProgressBar value={progress.done ?? 0} max={progress.total} size="sm" aria-label="Downloaded" />
                    <span className="muted">{formatBytes(progress.done ?? 0)} of {formatBytes(progress.total)}</span></span>
                  : null}
                {noted(s.id) && <span className="piko-step-note">{noted(s.id)!.text}</span>}
              </li>
            )
          })}
        </ol>
      )}
      {progress?.phase === 'failed' && <Callout tone="error">{progress.clean ? cleanFailure(progress.error) : progress.error ?? 'piko was not installed.'}</Callout>}
      {doneAll && (useEndpoint && endpointHere
        ? <p>piko answers this chat next, with {host}. What you were typing is still there.</p>
        : use === 'activate' && endpointHere
        ? <><p>piko is on this computer. Sign it in to ACTIVATE next, in Settings, Accounts.</p>
          <span className="piko-done-next"><Button variant="primary" onClick={() => { setOpen(false); goAccounts('activate') }}>Sign in to ACTIVATE</Button></span></>
        : <><p>piko is on this computer. It needs a model next: an endpoint of yours, or an ACTIVATE sign-in.</p>
          <span className="piko-done-next" onClickCapture={() => setOpen(false)}><PikoNextStep offer={{ state: 'no-model' }} size="md" /></span></>)}
      {doneAll && path && pathLeft && <div className="piko-path-said" data-testid="piko-path-said"><p>{pathAddTo(path)}</p>{pathCopy}</div>}
      {doneAll && path && !pathLeft && pathStep && progress?.loginFile && <div className="piko-path-said" data-testid="piko-path-said">
        <p>A login shell, such as over ssh, reads {progress.loginFile} and not {path.file}. Add the line there too.</p>{pathCopy}
      </div>}
      {doneAll && path && pathByChoice && <Disclosure className="piko-by-hand" summary="Details"><p className="muted">{pathAddTo(path)}</p>{pathCopy}</Disclosure>}
    </Modal>
  )
}
