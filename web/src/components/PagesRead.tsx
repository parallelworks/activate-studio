import { useRef, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { FOLLOW_MS } from '../api'
import { useWatch } from '../live'
import { askPages, pagesReadPath, pagesSaid, pagesTime, stopPages, type PagesReadAnswer } from '../pagesRead'

/** While nothing is asked, what may change (another's press) is read this seldom. */
const IDLE_MS = 60_000

/**
 * Under a long scanned document's record in its Indexed text: a press to
 * read the remaining pages, and while they are read, how far and Stop.
 * Followed at the file view's own pace while asked (FOLLOW_MS), seldom
 * otherwise, and not at all in a hidden tab (live.ts). When an ask ends,
 * onEnded has the file read again.
 */
export function PagesRead({ path, onEnded }: { path: string; onEnded: () => void }) {
  const [a, setA] = useState<PagesReadAnswer | null>(null)
  const [gone, setGone] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const wasAsked = useRef(false)
  const take = (v: PagesReadAnswer) => {
    // Not an answer of this route (an older server's, a proxy's page).
    if (!v || typeof v !== 'object' || !v.state) { setGone(true); return }
    setA(v)
    setGone(false)
    if (wasAsked.current && !v.state.asked) onEnded()
    wasAsked.current = v.state.asked
  }
  const asked = !!a?.state.asked
  useWatch<PagesReadAnswer>(pagesReadPath(path), asked ? FOLLOW_MS : IDLE_MS, true, take, e => {
    // Not a library whose pages are read here, or the file is gone.
    if (e.status === 409 || e.status === 404 || e.status === 403) setGone(true)
  })
  if (gone || !a) return null
  const act = (f: (p: string) => Promise<PagesReadAnswer>) => {
    setBusy(true)
    setError(null)
    f(path).then(take, (e: Error) => setError(e.message)).finally(() => setBusy(false))
  }
  const said = pagesSaid(a.state)
  const canAsk = !asked && a.may && !a.off && a.readable > 0
  const time = pagesTime(a.readable, a.state.secondsPerPage)
  return (
    <div className="pages-read" role="status">
      {said && <p className="muted">{said}</p>}
      {asked && a.may && <Button size="sm" variant="secondary" disabled={busy} onClick={() => act(stopPages)}>Stop</Button>}
      {canAsk && (
        <p className="muted">
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => act(askPages)}>Read the remaining pages</Button>
          {' '}{a.readable === 1 ? 'One page' : `${a.readable} pages`}{time ? `, ${time} at this computer's pace` : ''}. They are found by their words, and by meaning only at the index depth Meaning on whole files.
        </p>
      )}
      {!asked && !a.may && a.readable > 0 && a.mayWhy && <p className="muted">{a.mayWhy}</p>}
      {!asked && a.may && a.off && a.readable > 0 && <p className="muted">{a.off}</p>}
      {error && <p className="error">{error}</p>}
    </div>
  )
}
