import { useEffect, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { changePolicy, type PolicyAnswer, readPolicy } from '../pwcode/pikoLimit'

/** Under the Code page's "No machine allows remote session start yet": a
 *  button that turns it on for this computer's piko, where the person may
 *  (a Studio of one, piko answering, no administrator setting it). Remote
 *  shell stays as it is. */
export function RemoteStartHere() {
  const [answer, setAnswer] = useState<PolicyAnswer | null>(null)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  useEffect(() => {
    let gone = false
    void readPolicy().then(a => { if (!gone) setAnswer(a) })
    return () => { gone = true }
  }, [])
  const p = answer?.policy
  if (!p || answer?.managed || p.managed || (p.start && !note)) return null
  const allow = async () => {
    setBusy(true)
    setNote('')
    const r = await changePolicy({ start: true })
    setBusy(false)
    if (r.ok) { setAnswer(r.answer); setNote('Turned on. This computer is listed here once ACTIVATE sees it, within a minute.') } else setNote(r.error)
  }
  return (
    <div className="code-start-allow" data-testid="agents-start-allow">
      {!p.start && <Button variant="secondary" size="sm" disabled={busy} onClick={() => void allow()}>Allow remote start on this computer</Button>}
      {note && <p className="muted" role="status">{note}</p>}
    </div>
  )
}
