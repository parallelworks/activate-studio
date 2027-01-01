import { useEffect, useRef, useState } from 'react'
import { Button, Callout, ConfirmModal, CopyCodeBlock } from '@parallelworks/ui'
import { accountsHref } from '../accounts'
import { useAppConfig } from '../config'
import { type EndpointModel, useEndpointModels } from '../pwcode/endpoints'
import { PIKO_OFFER_EVENT, PIKO_WHAT, type PikoOffer, type PikoUse } from '../pwcode/pikoOffer'
import { pikoSaid, removePiko, updating, usePikoUpdate, type PikoRemoved } from '../pwcode/pikoUpdate'
import { PikoEndpoints } from './PikoEndpoints'
import { PikoGiveEndpoint } from './PikoGiveEndpoint'
import { PikoPermissions } from './PikoPermissions'
import { PikoLinks, PikoNextStep } from './PikoSetup'
import { PikoUpdateLine } from './PikoUpdate'
import { PwProgram } from './PwProgram'

/** The folder a pw is in, as the line says it. */
const folderOf = (p: string) => p.replace(/\/[^/]*$/, '') || '/'

/** Whether a new terminal finds piko, and the line where it does not. */
function PathState({ offer }: { offer: PikoOffer }) {
  const p = offer.path
  if (!p || !offer.installed) return null
  if (p.added) return <p className="piko-path-state" data-testid="piko-path">A new terminal finds piko: the Studio added its line to <code>{p.file}</code>.</p>
  if (p.onPath) return <p className="piko-path-state" data-testid="piko-path">A new terminal finds piko: <code>{folderOf(offer.installed.path)}</code> is on your PATH.</p>
  return (
    <div className="piko-path-state" data-testid="piko-path">
      <p>A new terminal does not find piko yet. {p.file ? <>Add this line to <code>{p.file}</code>:</> : <>Add this line to your shell&apos;s start file:</>}</p>
      <CopyCodeBlock text={p.line} label="PATH line">{p.line}</CopyCodeBlock>
    </div>
  )
}

/** Where chats on the endpoint are kept, and how to open one in a terminal:
 *  only where there are some (the server names their folder then). */
function ChatsKept() {
  const [folder, setFolder] = useState('')
  useEffect(() => {
    let live = true
    fetch('/api/chat/pwcode/kept')
      .then(r => (r.ok ? r.json() : {}))
      .then((v: { folder?: unknown }) => { if (live && typeof v?.folder === 'string') setFolder(v.folder) })
      .catch(() => {})
    return () => { live = false }
  }, [])
  if (!folder) return null
  return (
    <div data-testid="piko-chats-kept">
      <p>
        Chats on your endpoint are kept apart from piko&apos;s own, so piko in a terminal does not list them.
        To open one there, use <strong>Continue in a terminal</strong> in the chat.
      </p>
      <p className="muted">Kept in <code>{folder}</code></p>
    </div>
  )
}

/** What else stops working, and what stays, as the question says it. */
function RemovalSays({ offer }: { offer: PikoOffer }) {
  const r = offer.removal
  const others = (r?.inUse ?? []).filter(u => !u.studio)
  return (
    <>
      {r?.studio && <p>This Studio reaches clusters and signs in to ACTIVATE through this pw: both stop working here until piko is installed again.</p>}
      {others.length > 0 && <p>It ends what runs it now: {others.map(u => u.what).join('; ')}.</p>}
      {(r?.kept ?? 0) > 0 && <p>Endpoints you added yourself stay in piko&apos;s list for the next install.</p>}
    </>
  )
}

/** What piko answers with: an endpoint of its own list where no ACTIVATE
 *  sign-in lets it answer (signIn 'endpoint'), named by host; else
 *  ACTIVATE's models through the sign-in, and the endpoint the Studio gave
 *  piko, whose chats go there and nowhere else whatever the sign-in. The
 *  sign-in is named only where the Studio has one; with piko not installed,
 *  what it will answer with once it is. */
function ModelsSay({ offer }: { offer: PikoOffer }) {
  const { models } = useEndpointModels()
  // A sign-in the offer says piko answers through, or the Studio's own.
  const signedIn = offer.signIn === 'pw' || !!useAppConfig().platform
  const hostsOf = (ms: readonly EndpointModel[]) => [...new Set(ms.map(m => m.host))].join(', ')
  const handed = hostsOf(models.filter(m => m.ours))
  const accounts = <a href={accountsHref('activate')}>Settings, Accounts</a>
  if (!offer.installed) {
    return (
      <p data-testid="piko-models-say">
        {signedIn
          ? <>Once piko is installed, it answers with ACTIVATE&apos;s models through your ACTIVATE sign-in, which is under {accounts}, or with an endpoint you give it.</>
          : <>Once piko is installed, it answers with an endpoint you give it, or with ACTIVATE&apos;s models after an ACTIVATE sign-in under {accounts}.</>}
      </p>
    )
  }
  if (offer.state === 'ready' && offer.signIn === 'endpoint') {
    const hosts = handed || hostsOf(models)
    return (
      <p data-testid="piko-models-say">
        piko answers with {hosts ? <>your endpoint at {hosts}</> : <>an endpoint of its own list</>}, without an ACTIVATE sign-in: a chat on it goes there and nowhere else.
        An ACTIVATE sign-in, under {accounts}, adds ACTIVATE&apos;s models.
      </p>
    )
  }
  if (!signedIn) {
    return (
      <p data-testid="piko-models-say">
        {handed
          ? <>piko answers with your endpoint at {handed}: a chat on it goes there and nowhere else. An ACTIVATE sign-in, under {accounts}, adds ACTIVATE&apos;s models.</>
          : <>piko has no model to answer with yet: give it an endpoint, or sign in with ACTIVATE under {accounts}.</>}
      </p>
    )
  }
  return (
    <p data-testid="piko-models-say">
      piko answers with ACTIVATE&apos;s models through your ACTIVATE sign-in, which is under {accounts}.
      {handed && <> A chat on {handed}, the endpoint the Studio gave piko, goes there and nowhere else.</>}
    </p>
  )
}

/**
 * Settings, piko: the pw piko runs from on this computer (where it is, its
 * version; Install where there is none), its update, whether a new
 * terminal finds it, the models and sign-ins it answers with, and, for a pw
 * the Studio installed, Remove piko at the end. Shown where the install
 * offer is on (by default on a Studio of one person; platform.PikoOff), like the rest of it.
 */
export function PikoSection({ startMode = '', onStartMode = () => {}, locked }: {
  /** The Studio's setting for the mode new chats start in, and its change. */
  startMode?: string
  onStartMode?: (mode: string) => void
  locked?: string
} = {}) {
  const { offer, progress, update, stop } = usePikoUpdate(true)
  // Another pw chosen: the offer, its update and its path line are read again.
  const pikoMoved = () => window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT))
  const [asking, setAsking] = useState(false)
  const [removed, setRemoved] = useState<PikoRemoved | null>(null)
  // What Remove took is said until piko is here again: gone from the offer,
  // then back in it (installed again on this page).
  const has = !!offer?.installed
  const goneSince = useRef(false)
  useEffect(() => {
    if (!removed) { goneSince.current = false; return }
    if (!has) goneSince.current = true
    else if (goneSince.current) setRemoved(null)
  }, [has, removed])
  const [removeError, setRemoveError] = useState('')
  // This Studio's own programs that run that pw: a second word removes it.
  const [inUse, setInUse] = useState<PikoUse[] | null>(null)

  const remove = async (anyway = false) => {
    setRemoveError('')
    const r = await removePiko(anyway)
    if (r.ok) {
      setInUse(null)
      setRemoved(r.removed)
      window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT))
    } else if (r.inUse?.length && !anyway) {
      setInUse(r.inUse)
    } else {
      setInUse(null)
      setRemoveError(r.error)
    }
  }

  if (!offer) return <><h1>piko</h1><p className="muted view-sub">{PIKO_WHAT}</p></>
  if (offer.state === 'hidden') {
    return <><h1>piko</h1><p className="muted view-sub">piko is not offered on this Studio.</p></>
  }
  const pw = offer.installed
  return (
    <div className="piko-settings">
      <h1>piko</h1>
      <p className="muted view-sub">{PIKO_WHAT} It runs from pw, the ACTIVATE command line, on this computer.</p>

      <h2>On this computer</h2>
      {removed && (
        <Callout tone="success">
          Removed {removed.removed.join(', ')}.{removed.notes?.length ? ` ${removed.notes.join(' ')}` : ''} Your sessions stay saved.
        </Callout>
      )}
      {pw ? (
        <>
          <PwProgram ours={!!offer.ours} onChanged={pikoMoved} fallback={
            <p data-testid="piko-installed">
              pw {pw.version || '(its version could not be read)'}{pw.pikoVersion ? `, with piko ${pikoSaid(pw.pikoVersion)}` : ''}, at <code>{pw.path}</code>{offer.ours ? ', installed by the Studio' : ''}.
            </p>
          } />
          <PikoUpdateLine offer={offer} progress={progress} update={update} stop={stop} />
          <PathState offer={offer} />
          <ChatsKept />
          {offer.reason && <Callout tone="warning">{offer.reason}</Callout>}
        </>
      ) : (
        <>
          <p>piko is not on this computer.{offer.reason ? ` ${offer.reason}` : ''}</p>
          <PwProgram onlyIfSaid onChanged={pikoMoved} />
          <PikoNextStep offer={offer} size="md" />
        </>
      )}
      <PikoLinks />

      <h2>Models and sign-ins</h2>
      {/* piko is installed and cannot start here: said first, so nothing
          below reads as if all were well. */}
      {offer.notStarted && <div data-testid="piko-not-started"><Callout tone="warning">{offer.notStarted} Chats on your endpoint cannot be answered until it can.</Callout></div>}
      <ModelsSay offer={offer} />
      <PikoGiveEndpoint offer={offer} />
      <PikoEndpoints offer={offer} />

      <PikoPermissions installed={!!pw} startMode={startMode} onStartMode={onStartMode} locked={locked} />

      {pw && offer.ours && (
        <>
          <h2>Remove piko</h2>
          <p className="muted">
            Takes away the pw the Studio installed at <code>{pw.path}</code>
            {offer.path?.added ? <>, the piko beside it and the Studio&apos;s line in <code>{offer.path.file}</code></> : <> and the piko beside it</>}. Your sessions stay saved.
          </p>
          <Button variant="danger-outline" disabled={updating(progress)} onClick={() => setAsking(true)}>Remove piko</Button>
          {removeError && <Callout tone="error">{removeError}</Callout>}
          <ConfirmModal
            open={asking}
            onClose={() => setAsking(false)}
            title="Remove piko from this computer?"
            description={<>
              <p>pw {pw.version} at {pw.path} goes, with the piko beside it{offer.path?.added ? ` and the line in ${offer.path.file}` : ''}. piko stops first; your sessions stay saved, and Install puts it back.</p>
              <RemovalSays offer={offer} />
            </>}
            confirmLabel="Remove piko"
            destructive
            onConfirm={() => remove(false)}
          />
          <ConfirmModal
            open={!!inUse}
            onClose={() => setInUse(null)}
            title="pw is in use"
            description={<p>{(inUse ?? []).map(u => u.what).join('; ')} runs through it now. Removing pw ends that.</p>}
            confirmLabel="Remove anyway"
            destructive
            onConfirm={() => remove(true)}
          />
        </>
      )}
    </div>
  )
}
