import { useEffect, useState } from 'react'
import { NoticeCard } from '@parallelworks/ui/ai'

/** Sessions the Studio opened on a machine that its pw code no longer has
 *  (chat/pwcodegone.go), as the last listing found them. */
export interface GoneOn {
  machineId: string
  machine: string
  line: string
  /** The line for one of them, opened from a link. */
  sessionLine: string
  sessions: { session: string; conversationId?: string; title?: string; folder?: string }[]
}

/** What the Studio found missing, read again with each listing (`listed`
 *  changes when one comes). */
export function useGoneSessions(listed: unknown): GoneOn[] {
  const [gone, setGone] = useState<GoneOn[]>([])
  useEffect(() => {
    if (!listed) return
    let live = true
    // The Studio looks after the listing is answered, so it asks a moment later.
    const t = setTimeout(() => {
      void fetch('/api/code-page/gone', { credentials: 'same-origin' })
        .then(r => (r.ok ? r.json() as Promise<{ gone?: GoneOn[] }> : { gone: [] }))
        .then(d => { if (live) setGone(d.gone ?? []) }, () => {})
    }, 1500)
    return () => { live = false; clearTimeout(t) }
  }, [listed])
  return gone
}

/** The line for one session that is gone, '' for one the Studio did not
 *  find missing. */
export function goneLineFor(gone: GoneOn[], session: string): string {
  const on = gone.find(g => g.sessions.some(s => s.session === session))
  return on?.sessionLine ?? ''
}

/** Above the Code page's start: one line per machine, until dismissed. */
export function GoneSessions({ gone }: { gone: GoneOn[] }) {
  const [closed, setClosed] = useState<Record<string, string>>({})
  const shown = gone.filter(g => closed[g.machineId] !== g.line)
  if (shown.length === 0) return null
  return (
    <div className="code-gone" data-testid="code-gone-sessions">
      {shown.map(g => (
        <NoticeCard key={g.machineId} tone="warning" testId="code-gone-notice" onDismiss={() => setClosed(c => ({ ...c, [g.machineId]: g.line }))}>
          {g.line}
        </NoticeCard>
      ))}
    </div>
  )
}
