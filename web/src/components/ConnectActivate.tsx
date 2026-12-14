import { useEffect, useRef, useState } from 'react'
import { Button, Callout, Loader } from '@parallelworks/ui'
import { accountsHref } from '../accounts'
import { api as studio } from '../api'
import { type AccessStatus, announceChange, api, DeviceCode, errText, type LoginState } from './accessShared'
import { PlatformSignInPanel } from './PlatformSignInPanel'

/**
 * Connect ACTIVATE, in place: where something the Studio reaches asks for
 * the person's ACTIVATE sign-in and the Studio has none. It is the sign-in
 * of Settings, Accounts, with a code to approve on the platform: the
 * person's own where people sign in to the Studio, the pw CLI's on a
 * Studio of one. `onConnected` hears that there is one now, to try again.
 */
export function ConnectActivate({ host, onConnected }: { host?: string; onConnected: () => void }) {
  const [single, setSingle] = useState<boolean | null>(null)
  const [login, setLogin] = useState<LoginState | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const done = useRef(onConnected)
  done.current = onConnected

  useEffect(() => {
    let gone = false
    api<AccessStatus>('/api/access').then(a => { if (!gone) setSingle(a.single) }, e => { if (!gone) setError(errText(e)) })
    return () => { gone = true }
  }, [])

  // The pw CLI's sign-in, while its code waits for approval.
  const waiting = login?.state === 'starting' || login?.state === 'waiting'
  useEffect(() => {
    if (!waiting) return
    const t = window.setInterval(() => {
      api<{ login: LoginState | null }>('/api/access/cli/login').then(r => {
        setLogin(r.login)
        if (r.login?.state === 'done') { announceChange(); done.current() }
      }, () => { /* asked again at the next turn */ })
    }, 2000)
    return () => window.clearInterval(t)
  }, [waiting])

  // The panel says when the sign-in changes, also to signed out.
  const signedIn = async () => {
    announceChange()
    const now = await studio.platformSignIn().catch(() => null)
    if (now?.state === 'signed-in') onConnected()
  }
  const start = async () => {
    setBusy(true)
    setError('')
    try {
      const r = await api<{ login: LoginState }>('/api/access/cli/login', { body: { host } })
      setLogin(r.login)
      if (r.login.state === 'done') { announceChange(); onConnected() }
    } catch (e) {
      setError(errText(e))
    } finally {
      setBusy(false)
    }
  }
  const cancel = () => {
    setLogin(null)
    void api('/api/access/cli/login/cancel', { body: {} }).catch(() => {})
  }

  return (
    <div className="connect-activate" data-testid="connect-activate">
      {single === false && <PlatformSignInPanel onChanged={() => void signedIn()} />}
      {single && login?.state === 'waiting' && login.url && login.code
        ? <DeviceCode device={{ url: login.url, code: login.code }} what={`Connect ACTIVATE on ${login.host}`} onCancel={cancel} />
        : single && waiting
          ? <Loader inline size={14} label="Starting…" />
          : single && host && login?.state !== 'done' && (
            <div className="connect-activate-row">
              <Button size="sm" loading={busy} onClick={() => void start()}>{login?.state === 'failed' ? 'Try again' : 'Connect ACTIVATE'}</Button>
              <span className="muted">Signs in on {host}. </span>
            </div>
          )}
      {login?.state === 'failed' && <Callout tone="error">{login.message || 'The sign-in did not finish.'}</Callout>}
      {error && <Callout tone="error" live>{error}</Callout>}
      <p className="muted connect-activate-else">
        Or use an API key, under <a href={accountsHref('activate')}>Settings, Accounts</a>.
      </p>
    </div>
  )
}
