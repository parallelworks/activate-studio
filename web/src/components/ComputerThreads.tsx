import { useEffect, useState } from 'react'
import { Button, Input, Modal } from '@parallelworks/ui'
import { api, type ComputerThreads as Threads } from '../api'
import { errText } from './PrimaryFolder'

/** The count in use and where it comes from, in a sentence. */
export function threadsSaid(t: Threads): string {
  switch (t.from) {
    case 'computer': return `${t.threads}, set here for this computer`
    case 'variable': return `${t.threads}, set for all computers by STUDIO_REMOTE_THREADS`
    case 'unsaid': return `${t.threads}, this computer does not say how many processors it has`
    case 'notRead': return `its processors, up to ${t.own}, read at the first search`
    default:
      return t.processors && t.processors > t.threads
        ? `${t.threads}, the most the Studio takes by itself. This computer has ${t.processors} processors.`
        : `${t.threads}, this computer's processors`
  }
}

/** What the field takes: null for empty (the setting taken back), a whole
 *  number from 1 to most, or the sentence saying what is wrong. */
export function threadsInput(text: string, most: number): number | null | string {
  const s = text.trim()
  if (s === '') return null
  const n = Number(s)
  return /^\d+$/.test(s) && n >= 1 && n <= most ? n : `A whole number from 1 to ${most}, or empty.`
}

/**
 * The card's Threads row of a library on another computer: how many threads
 * a query or a build there runs with, and why, and Change for those who may
 * set it. The count is the computer's, so every library on it takes it.
 */
export function ComputerThreads({ id, label }: { id: string; label: string }) {
  const [t, setT] = useState<Threads | null>(null)
  const [failed, setFailed] = useState('')
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let live = true
    api.computerThreads(id, true).then(v => { if (live) setT(v) }, e => { if (live) setFailed(errText(e)) })
    return () => { live = false }
  }, [id])

  if (!t) return <span className="muted">{failed || '…'}</span>
  const parsed = threadsInput(text, t.most)
  const begin = () => { setText(t.from === 'computer' ? String(t.threads) : ''); setError(''); setOpen(true) }
  const save = async () => {
    if (typeof parsed === 'string') return
    setBusy(true); setError('')
    try { setT(await api.setComputerThreads(id, parsed)); setOpen(false) } catch (e) { setError(errText(e)) } finally { setBusy(false) }
  }
  return (
    <>
      <span className="lib-readthrough" data-testid="computer-threads">
        <span>{threadsSaid(t)}</span>
        {t.mayChange && (
          <Button variant="secondary" size="sm" aria-label={`Change the threads of the computer ${label} is on`} onClick={begin}>Change</Button>
        )}
      </span>
      <Modal open={open} onClose={() => { if (!busy) setOpen(false) }} dismissible={!busy}
        title="Threads on this computer"
        description={`For every library on the computer ${label} is on, from the next search on. A search already running keeps its count.`}
        footer={(
          <>
            <Button variant="secondary" disabled={busy} onClick={() => setOpen(false)}>Cancel</Button>
            <Button variant="primary" loading={busy} disabled={busy || typeof parsed === 'string'} onClick={() => void save()}>Save</Button>
          </>
        )}>
        <Input label="Threads" inputMode="numeric" autoComplete="off" value={text} placeholder={String(t.from === 'computer' ? '' : t.threads || '')}
          description={`Two searches can run at once on it, each with this many. Building an index there uses it too. 1 to ${t.most}; empty takes the setting back.`}
          error={typeof parsed === 'string' ? parsed : error || undefined}
          onChange={e => { setText(e.target.value); setError('') }} />
      </Modal>
    </>
  )
}
