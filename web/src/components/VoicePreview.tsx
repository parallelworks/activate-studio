import { useEffect, useState } from 'react'
import { Button, ExternalLink, Field, Input, StatusLabel, Switch } from '@parallelworks/ui'
import { OWN_REQUEST } from '../ownRequest'
import { ConnectActivate } from './ConnectActivate'
import { ServiceToken, takesToken } from './ServiceToken'
import { useLocalVoice, voiceIsHere, VoiceLocal } from './VoiceLocal'

/** Speakrail, the voice service the preview talks with. */
export const SPEAKRAIL_URL = 'https://github.com/speakrail/speakrail'

/** Where the server looks for a voice service when no address is saved. */
const DEFAULT_SERVICE = 'http://127.0.0.1:8770'

/** What GET /api/voice/status says (server-go/internal/voice). */
export interface VoiceStatus {
  service?: string
  answers: boolean
  /** What the Studio signed in with, or what is missing, in a sentence. */
  detail?: string
  /** Connecting ACTIVATE would help, on this platform. */
  needs?: 'activate'
  platform?: string
}

/**
 * Feature previews, voice mode: the switch and the voice service's address
 * (the Settings form's voicePreview and voiceService, saved with the
 * section; the server looks at http://127.0.0.1:8770 when none is saved)
 * and, once saved, whether the service answers. Where the Studio runs on
 * the person's own computer, it sets the service up there itself
 * (VoiceLocal).
 */
export function VoicePreview({ checked, service, saved, signIn, onChange, onService, onLocal }: {
  checked: boolean
  service: string
  /** Both are saved, so the server can check the service. */
  saved: boolean
  signIn: boolean
  onChange: (on: boolean) => void
  onService: (url: string) => void
  /** The server turned voice on or off as it was set up here, or removed. */
  onLocal: (on: boolean) => void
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
  const local = useLocalVoice(!signIn)
  const here = voiceIsHere(local.voice)
  // A service that answers elsewhere needs none here.
  const offer = local.voice && !local.voice.elsewhere && (local.voice.state !== 'none' || !(saved && (!status || status.answers)))

  return (
    <div className="voice-preview" data-testid="voice-preview">
      <div className="access-switch">
        <Switch checked={checked} onCheckedChange={onChange} onLabel="On" offLabel="Off" aria-label="Voice conversations" />
        <span>Voice conversations</span>
      </div>
      <p className="muted view-sub">
        Adds a Voice button to the chat's composer, beside send. With it on, you talk in the open chat in place of
        typing: what you say becomes your message, the chat's assistant answers it as it answers a typed one, with its
        tools, and the answer shows in the chat and is spoken. End it and the chat goes on as before. A{' '}
        <ExternalLink href={SPEAKRAIL_URL}>Speakrail</ExternalLink> voice service does the listening and the
        speaking{local.voice && !local.voice.elsewhere ? '.' : '; the speakrail workflow runs one next to this Studio on port 8770, which is where the Studio looks unless an address is entered here.'} Your
        browser asks once for the microphone.
      </p>
      {signIn && (
        <p className="muted" data-testid="voice-signin">
          Everyone who signs in gets the Voice button. Their questions run in their own chats with their own access; the
          voice service hears what they say and is told what their chat holds, and holds one conversation at a time.
        </p>
      )}
      {offer && (
        <VoiceLocal voice={local.voice!} read={local.read} set={local.set} readError={local.error}
          onInstalled={() => onLocal(true)} onRemoved={() => onLocal(false)} />
      )}
      {checked && (
        <>
          <Field label="Voice service address" description={here ? "Empty uses the one on this computer. An address here is used in its place, such as the https address of a service's ACTIVATE endpoint." : "As this Studio's server reaches it. Empty means http://127.0.0.1:8770. For a service on another computer, the https address of its ACTIVATE endpoint, which this Studio opens with your ACTIVATE sign-in."}>
            <Input value={here && service === DEFAULT_SERVICE ? '' : service} placeholder={here ? 'This computer' : DEFAULT_SERVICE} onChange={e => onService(e.target.value)} aria-label="Voice service address" />
          </Field>
          {saved && !(here && local.voice?.on) && (
            <div className="voice-preview-check">
              <Button variant="secondary" size="sm" disabled={checking} onClick={() => void check()}>Check</Button>
              {status && (status.answers
                ? <StatusLabel variant="success">{status.detail ?? 'The voice service answers.'}</StatusLabel>
                : <StatusLabel variant="error">{status.detail ?? 'The voice service does not answer.'}</StatusLabel>)}
              {error && <StatusLabel variant="error">{error}</StatusLabel>}
            </div>
          )}
          {saved && status?.needs === 'activate' && <ConnectActivate host={status.platform} onConnected={() => void check()} />}
          {takesToken(service) && <ServiceToken address={service} onChanged={() => { if (saved) void check() }} />}
        </>
      )}
    </div>
  )
}
