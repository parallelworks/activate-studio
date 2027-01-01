import { useEffect, useState } from 'react'
import { StatusDot } from '@parallelworks/ui'
import { api } from '../api'
import {
  placesReady, placesText, readyParts, transferApi, type PlacesReady, type TransferLocation, type TransferSettings,
} from '../transferApi'

/** The places transfers can use now, read once: the locations and the
 *  settings' detected facts. Null until both have answered, or on an error. */
export function useTransfersReady(enabled = true): PlacesReady | null {
  const [ready, setReady] = useState<PlacesReady | null>(null)
  useEffect(() => {
    if (!enabled) return
    let live = true
    Promise.all([
      transferApi.locations(true).catch(() => [] as TransferLocation[]),
      transferApi.settings(true).catch(() => null as TransferSettings | null),
    ]).then(async ([locs, st]) => {
      // After the list, which may have just been refused somewhere.
      const known = await api.librariesKnown().catch(() => null)
      if (live) setReady(placesReady(locs, st, known))
    })
    return () => { live = false }
  }, [enabled])
  return ready
}

/** "Ready to use": what was found, so a person sees transfers work before
 *  setting anything up. */
export function ReadySummary({ ready, compact = false }: { ready: PlacesReady; compact?: boolean }) {
  return (
    <div className={`xfer-ready${compact ? ' compact' : ''}`} role="status">
      <div className="xfer-ready-head">
        <StatusDot variant={ready.total && !ready.notNow.length ? 'success' : 'warning'} />
        <b>{ready.total ? 'Ready to use' : 'Nothing found yet'}</b>
        <span className="muted">{placesText(ready)}</span>
      </div>
      <p className="xfer-ready-parts muted">{readyParts(ready).join(' · ')}</p>
      {ready.notNow.map(n => <p key={n.why} className="xfer-ready-parts"><b>Not usable now: {n.labels.join(', ')}.</b> {n.why}</p>)}
      {ready.unasked.length > 0 && <p className="xfer-ready-parts"><b>Not checked yet: {ready.unasked.join(', ')}.</b> Choosing one on the Transfers page asks its computer.</p>}
    </div>
  )
}
