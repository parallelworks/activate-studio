import { useState } from 'react'
import { STUDIO_MACHINE } from './newChatStart'
import { changePolicy, leavesAutoOut, limitLabel } from './pikoLimit'

/** Beside a new chat's mode list, where the machine's limit leaves Auto
 *  out: on this computer, one press allows it (piko's own setting, changed
 *  through the Studio); on another machine, where it is set. Nothing where
 *  Auto is offered, or the limit is not known. */
export function LimitNote({ machine, machineName, ceiling, accepted }: {
  machine: string
  machineName?: string
  ceiling: string | undefined
  accepted?: readonly string[]
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  if (!leavesAutoOut(ceiling, accepted)) return null
  const now = limitLabel(ceiling)
  if (machine !== STUDIO_MACHINE) {
    const name = machineName || 'that machine'
    return (
      <span className="pwcode-limit-note muted" data-testid="pwcode-limit-note"
        title={`piko on ${name} allows at most ${now} from here. To change it, run /settings in piko there.`}>
        Up to {now} on {name}
      </span>
    )
  }
  const allow = async () => {
    setBusy(true)
    setError('')
    const r = await changePolicy({ maxPermissionMode: 'auto' })
    setBusy(false)
    if (!r.ok) setError(r.error)
  }
  return (
    <span className="pwcode-limit-note" data-testid="pwcode-limit-note">
      <span className="muted">Up to {now} here.</span>{' '}
      <button type="button" className="pwcode-limit-allow" disabled={busy} onClick={() => void allow()}
        aria-label={`This computer's piko allows at most ${now} from the Studio. Allow up to Auto`}
        title={`This computer's piko allows at most ${now} from the Studio. Press to allow up to Auto; Settings, piko changes it again.`}>
        {busy ? 'Allowing…' : 'Allow Auto'}
      </button>
      {error && <span className="pwcode-limit-error" role="alert">{error}</span>}
    </span>
  )
}
