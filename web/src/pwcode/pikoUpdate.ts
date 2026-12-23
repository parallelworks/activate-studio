import { useCallback, useEffect, useRef, useState } from 'react'
import { PIKO_OFFER_EVENT, readPikoOffer, type PikoOffer, type PikoUse } from './pikoOffer'

/**
 * Updating the pw piko runs from on this computer, and removing the one the
 * Studio installed. The update is `pw upgrade` with this Studio's platform
 * named, run by the server: never while a turn runs, unless asked to wait
 * for it ("Update when it ends"). A newer pw is looked for only while
 * Settings' piko page or the chat's menu is open (`active`), and the server
 * asks the platform at most every six hours.
 */

export interface PikoUpdateProgress {
  /** moving: pw is updated, and piko's daemon moves to it, after the turn
   *  it runs (running). */
  phase: 'idle' | 'waiting' | 'updating' | 'moving' | 'done' | 'failed'
  /** How many turns a waiting update, or a moving daemon, waits for. */
  running?: number
  /** The release asked for; once done, the version pw says, and the piko
   *  it carries. */
  version?: string
  pikoVersion?: string
  error?: string
}

export interface PikoRemoved {
  removed: string[]
  notes?: string[]
}

/** What a press answered: done, a turn in the way, or why not. */
export type PikoAnswer = { ok: true } | { ok: false; running?: number; error: string }

async function post(path: string, body: unknown): Promise<{ status: number; data: Record<string, unknown> }> {
  const r = await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const data = await r.json().catch(() => ({})) as Record<string, unknown>
  return { status: r.status, data }
}

const errorOf = (d: Record<string, unknown>, status: number) => typeof d.error === 'string' ? d.error : `The Studio answered ${status}.`

export async function startPikoUpdate(whenIdle = false): Promise<PikoAnswer> {
  try {
    const { status, data } = await post('/api/piko/update', { update: true, whenIdle })
    if (status === 202) return { ok: true }
    return { ok: false, error: errorOf(data, status), ...(typeof data.running === 'number' ? { running: data.running } : {}) }
  } catch (e) {
    return { ok: false, error: String((e as Error)?.message ?? e) }
  }
}

export async function stopPikoUpdate(): Promise<void> {
  await fetch('/api/piko/update/stop', { method: 'POST' }).catch(() => {})
}

export async function readPikoUpdate(): Promise<PikoUpdateProgress> {
  try {
    const r = await fetch('/api/piko/update')
    if (!r.ok) return { phase: 'idle' }
    return await r.json() as PikoUpdateProgress
  } catch {
    return { phase: 'idle' }
  }
}

/** Removes the Studio's pw; inUse is the person's second word, where a
 *  program of this Studio's runs it (the answer then lists them). */
export async function removePiko(inUse = false): Promise<{ ok: true; removed: PikoRemoved } | { ok: false; running?: number; inUse?: PikoUse[]; error: string }> {
  try {
    const { status, data } = await post('/api/piko/remove', { remove: true, inUse })
    if (status === 200) return { ok: true, removed: data as unknown as PikoRemoved }
    return {
      ok: false, error: errorOf(data, status),
      ...(typeof data.running === 'number' ? { running: data.running } : {}),
      ...(Array.isArray(data.inUse) ? { inUse: data.inUse as PikoUse[] } : {}),
    }
  } catch (e) {
    return { ok: false, error: String((e as Error)?.message ?? e) }
  }
}

/** Whether an update is under way: waiting for turns, or running. */
export const updating = (p: PikoUpdateProgress | null): boolean => p?.phase === 'waiting' || p?.phase === 'updating' || p?.phase === 'moving'

/** A piko version as people say it: 0.13.0. */
export const pikoSaid = (v?: string) => (v ?? '').replace(/^v/, '')

/**
 * The offer with a newer pw looked for, and the update's progress, while
 * `active` (the page or the menu is open). The offer is read again as it
 * opens, when the window is back in front, and once an update ends.
 */
export function usePikoUpdate(active: boolean): {
  offer: PikoOffer | null
  progress: PikoUpdateProgress | null
  update: (whenIdle?: boolean) => Promise<PikoAnswer>
  stop: () => Promise<void>
  reread: () => void
} {
  const [offer, setOffer] = useState<PikoOffer | null>(null)
  const [progress, setProgress] = useState<PikoUpdateProgress | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const gone = useRef(false)
  const seen = useRef<PikoUpdateProgress['phase'] | null>(null)

  const reread = useCallback(() => {
    void readPikoOffer(false, true).then(o => { if (!gone.current) setOffer(o) })
  }, [])

  const follow = useCallback(() => {
    clearTimeout(timer.current)
    void readPikoUpdate().then(p => {
      if (gone.current) return
      setProgress(p)
      const was = seen.current
      seen.current = p.phase
      if (updating(p)) timer.current = setTimeout(follow, 1000)
      else if (p.phase === 'done' && updating({ phase: was ?? 'idle' })) {
        // It ended while shown: every place that shows pw reads it again.
        window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT))
      }
    })
  }, [reread])

  useEffect(() => {
    gone.current = false
    if (!active) return
    reread()
    // An update pressed in another place (the menu, the page) shows here too.
    follow()
    const back = () => { if (document.visibilityState === 'visible') reread() }
    // pw changed (installed, updated, removed): the offer and the progress.
    const changed = () => { reread(); follow() }
    window.addEventListener(PIKO_OFFER_EVENT, changed)
    document.addEventListener('visibilitychange', back)
    return () => {
      gone.current = true
      clearTimeout(timer.current)
      window.removeEventListener(PIKO_OFFER_EVENT, changed)
      document.removeEventListener('visibilitychange', back)
    }
  }, [active, reread, follow])

  const update = useCallback(async (whenIdle = false) => {
    const a = await startPikoUpdate(whenIdle)
    if (a.ok) follow()
    return a
  }, [follow])

  const stop = useCallback(async () => { await stopPikoUpdate(); follow() }, [follow])

  return { offer, progress, update, stop, reread }
}
