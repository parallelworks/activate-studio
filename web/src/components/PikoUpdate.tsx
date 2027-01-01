import { useState } from 'react'
import { Button, Callout, ConfirmModal, CopyCodeBlock } from '@parallelworks/ui'
import type { PikoOffer } from '../pwcode/pikoOffer'
import { pikoSaid, type PikoAnswer, type PikoUpdateProgress } from '../pwcode/pikoUpdate'

const turns = (n: number) => (n === 1 ? 'a turn' : `${n} turns`)

/** What the line says of the platform's newer pw. */
function said(u: NonNullable<PikoOffer['update']>, compact: boolean): string {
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
  // A pw chosen here is replaced only once the person has seen which file.
  const [confirming, setConfirming] = useState<boolean | null>(null)
  const press = async (whenIdle: boolean) => {
    if (offer?.update?.chosen && confirming === null) { setConfirming(whenIdle); return }
    setConfirming(null)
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
        <span>piko is running {turns(progress.running ?? 1)}. pw {progress.version ? `${progress.version} ` : ''}goes in when {(progress.running ?? 1) === 1 ? 'it ends' : 'they end'}, while the Studio is open.</span>
        <Button size="xs" variant="ghost" onClick={() => void stop()}>Call it off</Button>
      </p>
    )
  }
  if (progress?.phase === 'updating') {
    return <p className={cls} role="status" data-testid="piko-update"><span>Updating pw{progress.version ? ` to ${progress.version}` : ''}…</span></p>
  }
  if (progress?.phase === 'moving') {
    const n = progress.running ?? 0
    return (
      <p className={cls} role="status" data-testid="piko-update">
        <span>{n > 0
          ? `pw is updated. piko is running ${turns(n)}, and moves to the new pw when ${n === 1 ? 'it ends' : 'they end'}.`
          : 'pw is updated. Moving piko to it…'}</span>
      </p>
    )
  }
  // An older pw on the platform is never offered: it would take piko back
  // to one with fewer features, which may not open newer sessions.
  if (offer?.update?.older && !progress?.error) {
    return compact ? null : <p className={cls} data-testid="piko-update">Your pw is newer than the one this platform serves.</p>
  }
  const done = progress?.phase === 'done' ? progress.version ?? '' : ''
  // The update just made is not offered again while the offer is read anew.
  const u = offer?.update && offer.update.version !== done ? offer.update : null
  const failed = progress?.phase === 'failed' ? progress.error : ''
  if (!u && !failed && !done) return null
  return (
    <div className={cls} data-testid="piko-update">
      {done && <p role="status">pw is now {done}{progress?.pikoVersion ? `, with piko ${pikoSaid(progress.pikoVersion)}` : ''}.</p>}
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
      {u?.chosen && offer?.installed && (
        <ConfirmModal
          open={confirming !== null}
          onClose={() => setConfirming(null)}
          title={`Replace the pw chosen here with pw ${u.version}?`}
          description={<p>The update writes pw {u.version} over <code>{offer.installed.path}</code>, the pw chosen in Program. The file is replaced; the version there now ({offer.installed.version || 'not read'}) goes.</p>}
          confirmLabel="Update"
          onConfirm={() => void press(confirming ?? false)}
        />
      )}
    </div>
  )
}
