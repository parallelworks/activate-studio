import { useState } from 'react'
import { Button, Callout, CopyCodeBlock } from '@parallelworks/ui'
import type { PikoOffer } from '../pwcode/pikoOffer'
import type { PikoAnswer, PikoUpdateProgress } from '../pwcode/pikoUpdate'

const turns = (n: number) => (n === 1 ? 'a turn' : `${n} turns`)

/** What the line says of the platform's pw: a newer one, or the older one
 *  the platform went back to, which Update goes to all the same. */
function said(u: NonNullable<PikoOffer['update']>, compact: boolean): string {
  if (u.older) return `This Studio's platform has an older pw, ${u.version}${compact ? ', for this computer' : ''}`
  return `${compact ? 'Update available: ' : 'A newer version is available: '}pw ${u.version}${compact ? ' on this computer' : ''}`
}

/**
 * The newer pw and its Update button, or how far an update got. Settings'
 * piko page and the chat's menu show this one line. A turn running is never
 * cut short: the press says so and offers "Update when it ends". A pw this
 * account cannot change shows why, and the command to run instead.
 */
export function PikoUpdateLine({ offer, progress, update, stop, compact = false }: {
  offer: PikoOffer | null
  progress: PikoUpdateProgress | null
  update: (whenIdle?: boolean) => Promise<PikoAnswer>
  stop: () => Promise<void>
  /** The menu's: one line, no command block. */
  compact?: boolean
}) {
  const [pressed, setPressed] = useState(false)
  const [busyTurns, setBusyTurns] = useState(0)
  const [error, setError] = useState('')
  const press = async (whenIdle: boolean) => {
    setPressed(true); setError('')
    const a = await update(whenIdle)
    setPressed(false)
    if (a.ok) { setBusyTurns(0); return }
    if (a.running) setBusyTurns(a.running)
    else setError(a.error)
  }

  const cls = compact ? 'piko-update piko-update-compact' : 'piko-update'
  if (progress?.phase === 'waiting') {
    return (
      <p className={cls} role="status" data-testid="piko-update">
        <span>piko is running {turns(progress.running ?? 1)}. pw {progress.version ? `${progress.version} ` : ''}goes in when {(progress.running ?? 1) === 1 ? 'it ends' : 'they end'}.</span>
        <Button size="xs" variant="ghost" onClick={() => void stop()}>Call it off</Button>
      </p>
    )
  }
  if (progress?.phase === 'updating') {
    return <p className={cls} role="status" data-testid="piko-update"><span>Updating pw{progress.version ? ` to ${progress.version}` : ''}…</span></p>
  }
  const u = offer?.update
  const failed = progress?.phase === 'failed' ? progress.error : ''
  const done = progress?.phase === 'done' && !u ? progress.version : ''
  if (!u && !failed && !done) return null
  return (
    <div className={cls} data-testid="piko-update">
      {done && <p role="status">pw is now {done}.</p>}
      {u && !u.why && (
        <p>
          <span>{said(u, compact)}</span>
          {busyTurns > 0
            ? <>
              <span className="muted"> piko is running {turns(busyTurns)}.</span>
              <Button size="xs" variant="secondary" disabled={pressed} onClick={() => void press(true)}>Update when {busyTurns === 1 ? 'it ends' : 'they end'}</Button>
            </>
            : <Button size="xs" variant="secondary" disabled={pressed} aria-busy={pressed} onClick={() => void press(false)}>Update</Button>}
        </p>
      )}
      {u?.why && (
        <>
          <p><span>{said(u, false)}.</span> <span className="muted">{u.why}</span></p>
          {u.command && !compact && <CopyCodeBlock text={u.command} label="Update command">{u.command}</CopyCodeBlock>}
        </>
      )}
      {(failed || error) && <Callout tone="error">{error || failed}</Callout>}
    </div>
  )
}
