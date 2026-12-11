import { useCallback, useEffect, useRef, useState } from 'react'
import { Button, Callout, ExternalLink, Field, Loader, ProgressBar, Select, StatusLabel, useConfirm } from '@parallelworks/ui'
import { OWN_REQUEST } from '../ownRequest'
import { SPEAKRAIL_URL } from './VoicePreview'

/** A setup this computer can run (server-go/internal/speakrail). */
export interface VoiceSetup { id: string; label: string; download: number; disk: number; images?: boolean }

/** What GET /api/voice/local says: how the voice service the Studio sets
 *  up on its own computer stands. */
export interface LocalVoice {
  state: 'none' | 'installing' | 'unfinished' | 'stopped' | 'starting' | 'ready' | 'asleep' | 'failed'
  /** Why this Studio does not set voice up itself. */
  elsewhere?: string
  fit?: { computer: string; options: VoiceSetup[]; reasons: string[]; note?: string }
  installed?: { setup: string; label: string; update?: boolean }
  job?: { label: string; done?: number; total?: number; started: string }
  detail?: string
  on: boolean
  /** On a Studio ACTIVATE started, the service is a run of the speakrail
   *  workflow on the Studio's host (server-go/internal/voice/hosted.go). */
  hosted?: boolean
  run?: string
  /** The Studio's host as ACTIVATE names it, where the server knows it. */
  resource?: string
  /** What the person has to approve before the workflow runs. */
  trust?: string
}

/** Whether voice is set up on this computer, and not at an address. */
export const voiceIsHere = (v: LocalVoice | null) => !!v?.installed && !v.hosted && v.state !== 'unfinished' && v.state !== 'installing'

/** Disk and downloads, as "15 GB". */
const gigabytes = (n: number) => `${n >= 1e10 ? Math.round(n / 1e9) : (n / 1e9).toFixed(1)} GB`

/** What the container images add to the models' download, compressed. */
const IMAGES_DOWNLOAD = 12e9

/** The state, read again while the page shows: often while it moves. */
export function useLocalVoice(): { voice: LocalVoice | null; read: (check?: boolean) => Promise<void>; set: (v: LocalVoice) => void; error: string } {
  const [voice, set] = useState<LocalVoice | null>(null)
  const [error, setError] = useState('')
  const read = useCallback(async (check = false) => {
    try {
      const r = await fetch(`/api/voice/local${check ? '?check=1' : ''}`, { headers: OWN_REQUEST })
      const b = await r.json()
      if (!r.ok) throw new Error(b.error ?? `${r.status}`)
      if (typeof b.state === 'string') set(b as LocalVoice)
      setError('')
    } catch (e) {
      setError(String((e as Error).message ?? e))
    }
  }, [])
  const moving = voice?.state === 'installing' || voice?.state === 'starting'
  useEffect(() => {
    void read()
    const t = window.setInterval(() => { if (!document.hidden) void read() }, moving ? 1000 : 15000)
    return () => window.clearInterval(t)
  }, [moving, read])
  return { voice, read, set, error }
}

/** The hosts a hosted Studio may be on: the person's running clusters. */
function useHosts(on: boolean): { value: string; label: string }[] {
  const [hosts, setHosts] = useState<{ value: string; label: string }[]>([])
  useEffect(() => {
    if (!on) return
    let gone = false
    fetch('/api/platform/clusters').then(r => r.json()).then((d: { clusters?: { value: string; label: string; status: string }[] }) => {
      if (!gone) setHosts((d.clusters ?? []).filter(c => c.status === 'active')
        .map(c => ({ value: c.value.startsWith('pw://') ? c.value : `pw://${c.value}`, label: c.label })))
    }).catch(() => { /* the button says what is missing */ })
    return () => { gone = true }
  }, [on])
  return hosts
}

/**
 * Feature previews, voice: the voice service on this computer. Where the
 * computer can run it, one button sets it up, starts it and turns voice
 * on; where it cannot, why not. Once set up: whether it runs, and to stop,
 * update and remove it.
 */
export function VoiceLocal({ voice, read, set, readError, onInstalled, onRemoved }: {
  voice: LocalVoice
  read: (check?: boolean) => Promise<void>
  set: (v: LocalVoice) => void
  readError: string
  /** The server turned voice on, or off. */
  onInstalled: () => void
  onRemoved: () => void
}) {
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [pick, setPick] = useState('')
  const { confirm, dialog } = useConfirm()
  const { hosted } = voice
  const [host, setHost] = useState('')
  const hosts = useHosts(!!hosted && voice.state === 'none' && !voice.resource)
  const resource = host || voice.resource || (hosts.length === 1 ? hosts[0].value : '')
  const act = async (action: string, body?: object) => {
    setBusy(action)
    setError('')
    try {
      const r = await fetch(`/api/voice/local/${action}`, {
        method: 'POST', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify(body ?? {}),
      })
      const b = await r.json()
      if (!r.ok) throw new Error(b.error ?? `${r.status}`)
      set(b as LocalVoice)
      const { trust, on } = b as LocalVoice
      if (trust) {
        void confirm({
          title: "Let ACTIVATE's speakrail workflow run?", description: trust,
          confirmLabel: 'Approve and start', onConfirm: () => act(action, { ...body, trust: true }),
        })
      } else if (action === 'remove') onRemoved()
      else if (action === 'setup' && on) onInstalled()
    } catch (e) {
      setError(String((e as Error).message ?? e))
    } finally {
      setBusy('')
    }
  }
  // Setting up turns voice on in the Studio's settings as it ends.
  const was = useRef(voice.state)
  useEffect(() => {
    if (was.current === 'installing' && voice.state !== 'installing' && voice.on) onInstalled()
    was.current = voice.state
  }, [voice, onInstalled])

  const { state, fit, job, detail, installed } = voice
  const options = fit?.options ?? []
  const option = options.find(o => o.id === pick) ?? options[0]
  const askRemove = () => void confirm({
    title: hosted ? "Remove voice from this Studio?" : 'Remove voice from this computer?',
    description: hosted
      ? "Stops the voice service and turns voice conversations off. Your chats stay as they are, and the models stay on the Studio's host for the next start."
      : 'Stops the voice service, deletes its software and models, and turns voice conversations off. Your chats stay as they are. Setting voice up again downloads it again.',
    confirmLabel: 'Remove', destructive: true, onConfirm: () => act('remove'),
  })
  const button = (action: string, label: string, primary = false) => (
    <Button variant={primary ? 'primary' : 'secondary'} size="sm" loading={busy === action} disabled={!!busy} onClick={() => void act(action)}>{label}</Button>
  )
  const remove = <Button variant="ghost" size="sm" loading={busy === 'remove'} disabled={!!busy} onClick={askRemove}>Remove</Button>

  return (
    <div className="voice-local" data-testid="voice-local" data-state={state}>
      {state === 'none' && option && (
        <>
          {hosted ? <p>
            This Studio's host can run the voice service{fit!.computer && ` (${fit!.computer})`}. The Studio starts
            it with ACTIVATE's speakrail workflow, in your account. The first start downloads its models and can take
            half an hour. It holds the GPU's memory until you stop it here.
          </p> : <p>
            This computer can run the voice service itself ({fit!.computer}). Setting it up downloads
            about {gigabytes(option.download + (option.images ? IMAGES_DOWNLOAD : 0))} once and takes {gigabytes(option.disk)} of
            disk. It starts when you press Voice and gives its memory back when nobody talks. Your audio stays on this
            computer; your words go to the chat's assistant, as typed ones do.
          </p>}
          {hosted && !voice.resource && hosts.length > 1 && (
            <Field label="This Studio's host" description="The cluster or computer on ACTIVATE that this Studio runs on.">
              <Select items={hosts} value={host || null} placeholder="Choose the host" onValueChange={v => setHost(v ?? '')} />
            </Field>
          )}
          {fit!.note && <Callout tone="warning">{fit!.note}</Callout>}
          {options.length > 1 && (
            <Field label="Voice models">
              <Select items={options.map(o => ({ value: o.id, label: o.label }))} value={option.id} onValueChange={v => setPick(v ?? '')} />
            </Field>
          )}
          <p className="muted voice-licenses" data-testid="voice-licenses">
            Setting it up accepts the licenses of what it downloads: <ExternalLink href={SPEAKRAIL_URL}>Speakrail</ExternalLink>,
            Google's <ExternalLink href="https://huggingface.co/google/gemma-4-E4B-it">Gemma 4</ExternalLink> and
            Mistral's <ExternalLink href="https://huggingface.co/mistralai/Voxtral-Mini-4B-Realtime-2602">Voxtral Mini</ExternalLink> (Apache
            2.0), and Kyutai's <ExternalLink href="https://huggingface.co/kyutai/pocket-tts">Pocket TTS</ExternalLink> voice
            (CC BY 4.0), whose terms prohibit impersonating people and deceiving them.
            {option.id.startsWith('nvidia') && ' Its container images hold vLLM and NVIDIA CUDA under their own licenses.'}
          </p>
          <div className="voice-preview-check">
            <Button loading={busy === 'setup'} disabled={!!busy || (hosted && !resource)}
              onClick={() => void act('setup', { setup: option.id, ...(hosted && { resource }) })}>Set up voice</Button>
          </div>
        </>
      )}
      {state === 'none' && !option && (
        <>
          <Callout tone="default" title={hosted ? "This Studio's host cannot run the voice service" : 'This computer cannot run the voice service itself'}>
            {(fit?.reasons ?? []).map(r => <p key={r}>{r}</p>)}
          </Callout>
          <div className="voice-preview-check">
            <Button variant="secondary" size="sm" loading={busy === 'check'} disabled={!!busy}
              onClick={() => { setBusy('check'); void read(true).finally(() => setBusy('')) }}>Check again</Button>
            <span className="muted">Or enter the address of one that runs elsewhere, below.</span>
          </div>
        </>
      )}
      {state === 'installing' && job && (
        <>
          <ProgressBar label={job.label} value={job.total ? Math.min(job.done ?? 0, job.total) : null} max={job.total || 1}
            showValue="none" status={job.total ? `${gigabytes(job.done ?? 0)} of ${gigabytes(job.total)}` : undefined} />
          <div className="voice-preview-check">
            {button('cancel', 'Cancel')}
            <span className="muted">You can leave this page. Voice turns on when it is done.</span>
          </div>
        </>
      )}
      {state === 'unfinished' && (
        <>
          <p>{detail ? <StatusLabel variant="error">{detail}</StatusLabel> : 'Setting voice up was stopped before it was done. What came down so far is kept.'}</p>
          <div className="voice-preview-check">{button('setup', detail ? 'Try again' : 'Continue', true)}{remove}</div>
        </>
      )}
      {installed && state !== 'installing' && state !== 'unfinished' && (
        <>
          <p className="voice-local-state">
            {state === 'stopped' && (hosted
              ? <StatusLabel variant="muted">The voice service is stopped</StatusLabel>
              : <StatusLabel variant="success">Voice is set up on this computer{voice.on ? ' and starts when you press Voice' : ''}</StatusLabel>)}
            {state === 'ready' && <StatusLabel variant="success">{hosted ? "The voice service runs on this Studio's host" : 'Voice runs on this computer'}</StatusLabel>}
            {state === 'asleep' && <StatusLabel variant="success">Voice runs on this computer, its models unloaded until you talk</StatusLabel>}
            {state === 'starting' && <span><Loader inline decorative size={12} /> {(detail || 'Starting voice').replace(/\.?$/, '…')}</span>}
            {state === 'failed' && <StatusLabel variant="error">{detail || 'The voice service failed.'}</StatusLabel>}
          </p>
          {!voice.on && <p className="muted">Voice conversations are off, or go to the address below.</p>}
          <div className="voice-preview-check">
            {state !== 'stopped' && state !== 'failed' ? button('stop', 'Stop')
              : (voice.on || hosted) && button('start', state === 'failed' ? 'Try again' : hosted ? 'Start' : 'Start now')}
            {installed.update && button('setup', 'Update')}
            {remove}
            <span className="muted">{installed.label}</span>
          </div>
        </>
      )}
      {(error || readError) && <StatusLabel variant="error">{error || readError}</StatusLabel>}
      {dialog}
    </div>
  )
}
