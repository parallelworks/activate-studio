import { useState } from 'react'
import { Button, Callout } from '@parallelworks/ui'
import { readEngine, useEngine } from '../chatEngine'

/**
 * pw code that runs on another ACTIVATE platform than the Studio's, or
 * does not say which (server-go pwcode/daemonplatform.go): the Studio
 * sends it nothing, and offers to start it again on its own platform.
 */
export interface PWCodePlatform {
  /** The machine, '' for the Studio's own computer. */
  site: string
  /** The host of the platform pw code is on, null where it is not known. */
  daemon: string | null
  /** The host of the Studio's platform. */
  studio: string
  /** pw there is signed in to another platform only, so the Studio cannot
   *  start pw code there on its own. */
  elsewhere?: boolean
}

const live = (n: number) => (n === 1 ? '1 live session' : `${n} live sessions`)

/**
 * Restart pw code on <the Studio's platform>. Where pw code has live
 * sessions the server stops nothing and says how many, and the person is
 * asked first; their yes is for that many.
 */
export function RestartPWCode({ platform, conversationId }: { platform: PWCodePlatform; conversationId: string | null }) {
  const [busy, setBusy] = useState(false)
  const [sessions, setSessions] = useState(0)
  const [error, setError] = useState('')
  if (platform.elsewhere || !platform.studio) return null
  const run = async (agreed: number) => {
    setBusy(true); setError('')
    try {
      const res = await fetch('/api/chat/pwcode/restart', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ sessions: agreed, ...(conversationId ? { conversation: conversationId } : {}) }),
      })
      const d = await res.json().catch(() => ({})) as { restarted?: boolean; sessions?: number; error?: string; detail?: string }
      if (!res.ok) throw new Error(d.error ?? d.detail ?? `The Studio answered ${res.status}.`)
      setSessions(d.restarted ? 0 : d.sessions ?? 0)
      if (d.restarted) await readEngine(conversationId)
    } catch (e) {
      setSessions(0)
      setError((e as Error).message)
    } finally { setBusy(false) }
  }
  return (
    <span className="pwcode-restart">
      {sessions > 0
        ? (
          <>
            <span role="alert">pw code has {live(sessions)}, which restarting it ends.</span>
            <Button variant="danger" size="sm" disabled={busy} onClick={() => void run(sessions)}>{busy ? 'Restarting…' : `End ${live(sessions)} and restart`}</Button>
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setSessions(0)}>Cancel</Button>
          </>
        )
        : <Button variant="secondary" size="sm" disabled={busy} onClick={() => void run(0)}>{busy ? 'Restarting…' : `Restart pw code on ${platform.studio}`}</Button>}
      {error && <span className="muted" role="alert">{error}</span>}
    </span>
  )
}

/** Over the composer of a chat pw code answers, while pw code is on
 *  another platform than the Studio's. */
export function PWCodePlatformNotice({ conversationId }: { conversationId: string | null }) {
  const { info, current } = useEngine(conversationId)
  if (!info?.platform || (current || info.current) !== 'pwcode') return null
  return (
    <div className="cred-banner pwcode-notice" data-testid="pwcode-platform-notice">
      <Callout variant="bar" tone="warning" title="pw code is on another ACTIVATE platform">
        <p>{info.reason}</p>
        <RestartPWCode platform={info.platform} conversationId={conversationId} />
      </Callout>
    </div>
  )
}
