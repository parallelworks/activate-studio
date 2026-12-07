import { useEffect, useState } from 'react'
import { Button, ExternalLink, Field, Input, StatusLabel, Switch } from '@parallelworks/ui'
import { OWN_REQUEST } from '../ownRequest'

/** Speakrail, the voice service the preview talks with. */
export const SPEAKRAIL_URL = 'https://github.com/speakrail/speakrail'

/** What GET /api/voice/status says (server-go/internal/voice). */
export interface VoiceStatus { service: string; answers: boolean; detail?: string }

/**
 * Feature previews, voice conversations: the switch and the voice service's
 * address (the Settings form's voicePreview and voiceService, saved with the
 * section) and, once both are saved, whether the service answers.
 */
export function VoicePreview({ checked, service, saved, signIn, onChange, onService }: {
  checked: boolean
  service: string
  /** Both are saved, so the server can check the service. */
  saved: boolean
  signIn: boolean
  onChange: (on: boolean) => void
  onService: (url: string) => void
}) {
  const [status, setStatus] = useState<VoiceStatus | null>(null)
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState('')
  const check = async () => {
    setChecking(true)
    setError('')
    try {
      const r = await fetch('/api/voice/status', { headers: OWN_REQUEST })
      const b = await r.json()
      if (!r.ok) throw new Error(b.error ?? `${r.status}`)
      setStatus(b as VoiceStatus)
    } catch (e) {
      setStatus(null)
      setError(String((e as Error).message ?? e))
    } finally {
      setChecking(false)
    }
  }
  useEffect(() => { if (saved) void check() }, [saved])

  return (
    <div className="voice-preview" data-testid="voice-preview">
      <div className="access-switch">
        <Switch checked={checked} onCheckedChange={onChange} onLabel="On" offLabel="Off" aria-label="Voice conversations" />
        <span>Voice conversations</span>
      </div>
      <p className="muted view-sub">
        Adds a Voice button above the chat for a spoken conversation with an assistant that can look up what is in this
        Studio's libraries while you talk. The Studio's server relays the conversation to a{' '}
        <ExternalLink href={SPEAKRAIL_URL}>Speakrail</ExternalLink> voice service it can reach, which runs the speech
        recognition, the conversation's model and its voice. Start one with the speakrail workflow on this Studio's host,
        with a page port, and enter its address here. Your browser asks once for the microphone.
      </p>
      {signIn && (
        <p className="muted" data-testid="voice-signin">
          Where people sign in, only this Studio's administrators see the Voice button: the voice service looks things up
          in the Studio with its own access, not each person's.
        </p>
      )}
      {checked && (
        <>
          <Field label="Voice service address" description="As this Studio's server reaches it, for example http://127.0.0.1:8770.">
            <Input value={service} placeholder="http://127.0.0.1:8770" onChange={e => onService(e.target.value)} aria-label="Voice service address" />
          </Field>
          {saved && (
            <div className="voice-preview-check">
              <Button variant="secondary" size="sm" disabled={checking} onClick={() => void check()}>Check</Button>
              {status && (status.answers
                ? <StatusLabel variant="success">The voice service answers</StatusLabel>
                : <StatusLabel variant="error">{status.detail ?? 'The voice service does not answer.'}</StatusLabel>)}
              {error && <StatusLabel variant="error">{error}</StatusLabel>}
            </div>
          )}
        </>
      )}
    </div>
  )
}
