import { useEffect, useState } from 'react'
import { Button, Field, Input, StatusLabel } from '@parallelworks/ui'
import { OWN_REQUEST } from '../ownRequest'

/** Whether an address may have an access token stored for it: https, and
 *  not this computer (server-go/internal/outbound). */
export function takesToken(address: string): boolean {
  try {
    const u = new URL(address.trim())
    return u.protocol === 'https:' && !/^(localhost|127\.|\[::1\])/i.test(u.hostname)
  } catch {
    return false
  }
}

/**
 * The access token the Studio's server sends a service at an https address
 * (GET, PUT /api/service-credential): one an administrator stores, kept on
 * the server for that address alone and never shown again. An ACTIVATE
 * endpoint needs none.
 */
export function ServiceToken({ address, onChanged }: { address: string; onChanged?: () => void }) {
  const url = new URL(address.trim()).origin
  const [header, setHeader] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let gone = false
    setHeader(''); setValue(''); setError('')
    fetch(`/api/service-credential?url=${encodeURIComponent(url)}`, { headers: OWN_REQUEST })
      .then(r => r.ok ? r.json() : null).then(b => { if (!gone && b) setHeader((b as { header?: string }).header ?? '') }, () => {})
    return () => { gone = true }
  }, [url])

  const save = async (v: string) => {
    setBusy(true)
    setError('')
    try {
      const r = await fetch('/api/service-credential', { method: 'PUT', headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ url, value: v }) })
      const b = await r.json() as { header?: string; error?: string }
      if (!r.ok) throw new Error(b.error ?? `${r.status}`)
      setHeader(b.header ?? '')
      setValue('')
      onChanged?.()
    } catch (e) {
      setError(String((e as Error).message ?? e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="service-token" data-testid="service-token">
      <Field label="Access token" description="Only for a service that is not an ACTIVATE endpoint and asks for one: its token, or a header as Name: value. Kept on the server for this address and not shown again.">
        <div className="service-token-row">
          <Input type="password" autoComplete="off" value={value} placeholder={header ? `Stored (${header})` : 'None'} onChange={e => setValue(e.target.value)} aria-label="Access token" />
          <Button variant="secondary" size="sm" disabled={busy || !value.trim()} onClick={() => void save(value)}>Store</Button>
          {header && <Button variant="secondary" size="sm" disabled={busy} onClick={() => void save('')}>Forget</Button>}
        </div>
      </Field>
      {error && <StatusLabel variant="error">{error}</StatusLabel>}
    </div>
  )
}
