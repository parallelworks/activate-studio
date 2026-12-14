import { useEffect, useState } from 'react'
import { Button, ExternalLink, Field, Input, StatusLabel, Switch } from '@parallelworks/ui'

/** URSA on PyPI. */
export const URSA_URL = 'https://pypi.org/project/ursa-ai/'

/** The commands that install URSA where the Studio finds it by itself. */
const INSTALL = `python3 -m venv ~/ursa/venv
~/ursa/venv/bin/pip install 'ursa-ai[dashboard]'`

/** What POST /api/harness/ursa/check says. */
interface Check { ok: boolean; detail: string }

/**
 * Feature previews, URSA: the switch and where URSA is (the Settings form's
 * ursaPreview and ursaDashboard, saved with the section) and, once saved,
 * a check that starts it.
 */
export function UrsaPreview({ checked, dashboard, saved, signIn, onChange, onDashboard }: {
  checked: boolean
  dashboard: string
  /** Both are saved, so the server can start it. */
  saved: boolean
  signIn: boolean
  onChange: (on: boolean) => void
  onDashboard: (v: string) => void
}) {
  const [state, setState] = useState<Check | null>(null)
  const [checking, setChecking] = useState(false)
  useEffect(() => { setState(null) }, [saved, dashboard])
  const check = async () => {
    setChecking(true)
    setState(null)
    try {
      const r = await fetch('/api/harness/ursa/check', { method: 'POST' })
      const b = await r.json() as Check & { error?: string }
      setState(r.ok ? b : { ok: false, detail: b.error ?? `${r.status}` })
    } catch (e) {
      setState({ ok: false, detail: String((e as Error).message ?? e) })
    } finally {
      setChecking(false)
    }
  }
  return (
    <div className="ursa-preview" data-testid="ursa-preview">
      <div className="access-switch">
        <Switch checked={checked} onCheckedChange={onChange} onLabel="On" offLabel="Off" aria-label="URSA in chat" />
        <span>URSA in chat</span>
      </div>
      <p className="muted view-sub">
        Adds <ExternalLink href={URSA_URL}>URSA</ExternalLink>, an open source agent harness for scientific work, to what can
        answer a chat. Choose it in the chat bar, with the way it works: chat, execute, plan and execute, research or
        hypothesize. It runs on the chat's model, searches these libraries with the Studio's tools, and saves the files it
        makes in a folder of the main library. It writes files and runs commands on this computer without asking first.
      </p>
      {signIn && <p className="muted" data-testid="ursa-signin">It runs commands as this Studio's own account, so where people sign in only the person the Studio runs as (PW_USER, who launched it) can use it.</p>}
      {checked && (
        <>
          <Field label="URSA command or dashboard address" description="The path of an ursa-dashboard command on this computer. Empty looks on the PATH and in ~/ursa/venv.">
            <Input value={dashboard} placeholder="~/ursa/venv/bin/ursa-dashboard" onChange={e => onDashboard(e.target.value)} aria-label="URSA command or dashboard address" />
          </Field>
          <p className="muted view-sub">To install it, with Python 3.11 or newer:</p>
          <pre className="ursa-install"><code>{INSTALL}</code></pre>
          {saved && (
            <div className="voice-preview-check">
              <Button variant="secondary" size="sm" disabled={checking} onClick={() => void check()}>{checking ? 'Starting URSA' : 'Check'}</Button>
              {state && (state.ok
                ? <StatusLabel variant="success">URSA answers</StatusLabel>
                : <StatusLabel variant="error">{state.detail}</StatusLabel>)}
            </div>
          )}
        </>
      )}
    </div>
  )
}
