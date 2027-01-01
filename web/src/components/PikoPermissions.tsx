import { useCallback, useEffect, useState } from 'react'
import { Button, Callout, ConfirmModal, Field, Select, type SelectItem } from '@parallelworks/ui'
import { changePolicy, LIMIT_LABELS, LIMIT_MODES, type LimitMode, onPolicyChanged, type PolicyAnswer, readPolicy, startForPolicy } from '../pwcode/pikoLimit'

/** The modes a new chat may start in (the Studio's pwcodePermissionMode);
 *  never Bypass permissions, which a person picks in a chat. */
export const START_MODES: SelectItem<string>[] = [
  { value: '', label: 'Auto, or the most the machine allows' },
  { value: 'read-only', label: 'Read only' },
  { value: 'accept-edits', label: 'Accept edits' },
  { value: 'plan', label: 'Plan' },
]

const LIMIT_ITEMS: SelectItem<LimitMode>[] = LIMIT_MODES.map(m => ({ value: m, label: LIMIT_LABELS[m] }))

export const LIMIT_LABEL = 'piko\'s limit on this computer'

export const BYPASS_TITLE = 'Allow Bypass permissions?'
export const BYPASS_SAYS = 'piko then runs every command and edit without asking, including commands that change the system, in sessions the Studio or ACTIVATE drives on this computer. No chat starts in it: it applies only to a chat where you pick it.'

/** Settings, piko: what new chats start in, and the most piko may do from
 *  the Studio or ACTIVATE on this computer (piko's own limit, read and
 *  changed through the Studio). */
export function PikoPermissions({ installed, startMode, onStartMode, locked }: {
  /** Whether piko is on this computer: its limit is read only then. */
  installed: boolean
  startMode: string
  onStartMode: (mode: string) => void
  /** Why this person may not change the Studio's settings. */
  locked?: string
}) {
  const [answer, setAnswer] = useState<PolicyAnswer | null>(null)
  const [startNote, setStartNote] = useState('')
  const [limitNote, setLimitNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [asking, setAsking] = useState(false)
  const [starting, setStarting] = useState(false)
  const start = async () => {
    setStarting(true)
    setAnswer(await startForPolicy())
    setStarting(false)
  }

  const read = useCallback(() => { void readPolicy().then(setAnswer) }, [])
  useEffect(() => {
    if (installed) read()
    // A refusal at the limit names no policy: it is read again.
    return onPolicyChanged(d => { if (d?.policy) setAnswer(d); else void readPolicy().then(setAnswer) })
  }, [read, installed])

  const saveStart = async (mode: string) => {
    setStartNote('')
    try {
      const r = await fetch('/api/settings', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pwcodePermissionMode: mode }) })
      const d = await r.json().catch(() => ({})) as { error?: string }
      if (!r.ok) throw new Error(d.error ?? `${r.status}`)
      onStartMode(mode)
      setStartNote('Saved.')
    } catch (e) {
      setStartNote(`Not saved: ${(e as Error).message}`)
    }
  }

  const setLimit = async (mode: LimitMode, confirm = false) => {
    setBusy(true)
    setLimitNote('')
    const r = await changePolicy(confirm ? { maxPermissionMode: mode, confirm } : { maxPermissionMode: mode })
    setBusy(false)
    if (r.ok) { setAnswer(r.answer); setLimitNote('Saved in piko on this computer.') } else setLimitNote(r.error)
  }

  const limit = answer?.policy?.maxPermissionMode as LimitMode | undefined
  const managed = !!(answer?.managed || answer?.policy?.managed)
  return (
    <>
      <h2>Permissions</h2>
      <p className="muted">
        What piko may do without asking, in chats here and from ACTIVATE. piko keeps the limit in its own settings
        on this computer. piko you type in a terminal is not held to it.
      </p>
      <div className="settings-grid">
        <Field label="New chats start in" description={locked ?? 'Held to piko\'s limit. A chat never starts in Bypass permissions; pick it in the chat.'}>
          <Select items={START_MODES} value={START_MODES.some(i => i.value === startMode) ? startMode : ''} disabled={!!locked}
            aria-label="New chats start in" onValueChange={v => void saveStart(v ?? '')} />
          {startNote && <p className="muted" data-testid="piko-start-note">{startNote}</p>}
        </Field>
        <Field label={LIMIT_LABEL}
          description={managed
            ? 'Set by this computer\'s administrator, so it is not changed here.'
            : 'The widest mode a chat\'s list offers here.'}>
          {!installed ? (
            <p className="muted">Read from piko once it is on this computer.</p>
          ) : answer?.shared ? (
            <p className="muted" data-testid="piko-limit-shared">{answer.shared}</p>
          ) : answer?.missing ? (
            <Callout tone="warning">{answer.missing}</Callout>
          ) : answer?.stopped ? (
            <div data-testid="piko-limit-stopped">
              <p className="muted">{answer.stopped}</p>
              <Button variant="secondary" size="sm" disabled={starting} onClick={() => void start()}>{starting ? 'Starting piko…' : 'Start piko'}</Button>
            </div>
          ) : answer?.unread ? (
            <div data-testid="piko-limit-unread">
              <Callout tone="warning">piko is not answering, so its limit could not be read: {answer.unread}</Callout>
              <Button variant="secondary" size="sm" onClick={read}>Try again</Button>
            </div>
          ) : (
            <Select items={LIMIT_ITEMS} value={limit ?? null} disabled={!answer || managed || busy}
              aria-label={LIMIT_LABEL}
              onValueChange={v => {
                if (!v || v === limit) return
                if (v === 'bypass-permissions') setAsking(true)
                else void setLimit(v)
              }} />
          )}
          {limitNote && <p className="muted" data-testid="piko-limit-note" role="status">{limitNote}</p>}
        </Field>
      </div>
      <ConfirmModal
        open={asking}
        onClose={() => setAsking(false)}
        title={BYPASS_TITLE}
        description={<p>{BYPASS_SAYS}</p>}
        confirmLabel="Allow Bypass permissions"
        destructive
        onConfirm={() => { setAsking(false); void setLimit('bypass-permissions', true) }}
      />
    </>
  )
}
