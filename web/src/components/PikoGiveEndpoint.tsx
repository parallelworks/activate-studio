import { useCallback, useEffect, useRef, useState } from 'react'
import { Button, Callout } from '@parallelworks/ui'
import { accountsHref } from '../accounts'
import { refreshEndpointModels } from '../pwcode/endpoints'
import { PIKO_OFFER_EVENT, type PikoInstallProgress, type PikoOffer } from '../pwcode/pikoOffer'
import { keyKeptLine } from './PikoSetup'

/** The Studio's endpoint as piko could take it (GET /api/piko/endpoints,
 *  studio): carries is false where piko cannot, and why says which;
 *  handed is the entry made of it. */
interface StudioOffered {
  host: string
  carries: boolean
  why?: string
  handed?: string
  keeps?: 'keychain' | 'file'
  kept?: boolean
}

async function readStudio(): Promise<StudioOffered | null> {
  try {
    const r = await fetch('/api/piko/endpoints', { cache: 'no-store' })
    if (!r.ok) return null
    const d = (await r.json()) as { studio?: StudioOffered }
    return d.studio ?? null
  } catch { return null }
}

/** The sentence a reason is said in. */
const sentence = (s: string) => s.replace(/([^.!?])\s*$/, '$1.')

/** Said once piko has the endpoint. */
export const GIVEN = "piko has your endpoint. Its models are in a new piko chat's model picker now; what answers your chats is as you chose."

/**
 * Settings, piko: the Studio's own endpoint where piko is installed and
 * does not have it yet, as after an endpoint added once piko was signed in
 * to ACTIVATE. Give it to piko makes the request the install dialog makes
 * (POST /api/piko/install, useEndpoint), and nothing else: new chats are
 * not switched to piko and no chat's model changes. Where piko cannot take
 * it, the server's reason is said instead.
 */
export function PikoGiveEndpoint({ offer }: { offer: PikoOffer }) {
  const [studio, setStudio] = useState<StudioOffered | null>(null)
  const [progress, setProgress] = useState<PikoInstallProgress | null>(null)
  const poll = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const installed = !!offer.installed && !offer.activateOnly
  const reload = useCallback(() => { void readStudio().then(setStudio) }, [])
  useEffect(() => {
    if (!installed) return
    reload()
    window.addEventListener(PIKO_OFFER_EVENT, reload)
    return () => { window.removeEventListener(PIKO_OFFER_EVENT, reload); clearTimeout(poll.current) }
  }, [installed, reload])

  const follow = () => {
    clearTimeout(poll.current)
    void fetch('/api/piko/install', { cache: 'no-store' }).then(r => r.json() as Promise<PikoInstallProgress>).then(async p => {
      if (p.phase === 'done') await refreshEndpointModels().catch(() => {})
      setProgress(p)
      if (p.phase === 'done' || p.phase === 'failed') { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)); return }
      poll.current = setTimeout(follow, 400)
    }, () => setProgress({ phase: 'failed', error: 'The Studio stopped answering, so whether piko has the endpoint is not known.' }))
  }
  const give = async () => {
    setProgress({ phase: 'endpoint' })
    const r = await fetch('/api/piko/install', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ useEndpoint: true }),
    }).catch(() => null)
    if (!r || !r.ok) {
      const d = r ? await r.json().catch(() => ({})) as { error?: string } : {}
      setProgress({ phase: 'failed', error: d.error ?? 'The Studio did not answer; piko was not given the endpoint.' })
      return
    }
    follow()
  }

  const done = progress?.phase === 'done'
  if (!installed || !studio || (studio.handed && !done)) return null
  const running = !!progress && progress.phase !== 'done' && progress.phase !== 'failed'
  return (
    <section className="piko-give" data-testid="piko-give-endpoint">
      <h3>Your endpoint at <code>{studio.host}</code></h3>
      {done
        ? <p role="status" data-testid="piko-given">{GIVEN}</p>
        : studio.carries
          ? (
            <>
              <p>The Studio uses it, and piko does not have it yet. Given to piko, its models are offered in a new piko chat&apos;s model picker. What answers your chats stays as you chose.</p>
              <p className="muted" data-testid="piko-key-kept">{keyKeptLine(studio)}</p>
              <Button size="sm" variant="secondary" disabled={running} onClick={() => void give()}>{running ? 'Giving it…' : 'Give it to piko'}</Button>
            </>
          )
          : <p data-testid="piko-give-why">piko cannot take it: {sentence(studio.why ?? 'it uses a setting piko does not have')} Change it under <a href={accountsHref('endpoint')}>Settings, Accounts</a>.</p>}
      {progress?.phase === 'failed' && (
        <Callout tone="error">
          {sentence(progress.error ?? 'piko was not given the endpoint')}
          {progress.accounts && <> Its settings are under <a href={accountsHref('endpoint')}>Settings, Accounts</a>.</>}
        </Callout>
      )}
    </section>
  )
}
