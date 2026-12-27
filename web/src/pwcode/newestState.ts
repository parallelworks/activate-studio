import { useCallback, useMemo, useState } from 'react'

/** What piko says a session runs in, from a state frame or a read of it. */
type Says = { permissionMode?: string; model?: string; effort?: string }
/** The newest state frame seen on a session's feed. */
export type KeptState<S> = { key: string; seq: number; state: S }

/**
 * The session's state as its chips show it. The mode and the model are the
 * newer of the newest state frame seen on its feed (kept) and the session
 * as last read, by the frame's seq against the read's lastSeq. The
 * package's own state misses a frame it takes as seen, where a read made
 * since already counts it (the Studio reads the session again after each
 * settings change), and it is never replaced by a read: a mode changed
 * while the feed was down, in a terminal for one, is known only to the
 * read. A read without a mode or model (an older pw) leaves the frame's.
 * The effort is always the newest frame's, never the read's: a frame's
 * effort counts a level held for the next turn, a read's is the running
 * turn's, so a level picked during a turn would go back to the running one.
 * A frame kept for another session or machine (key) is not used.
 */
export function newestState<S extends Says>(live: S | null, kept: KeptState<S> | null, key: string, read: (Says & { lastSeq?: number }) | undefined): S | null {
  const frame = kept?.key === key ? kept : null
  const readSeq = read?.lastSeq
  if (frame && (readSeq === undefined || frame.seq > readSeq)) return frame.state
  const base = frame?.state ?? live
  if (!base || !read || readSeq === undefined) return base
  const permissionMode = read.permissionMode || base.permissionMode
  const model = read.model || base.model
  if (base.permissionMode === permissionMode && base.model === model) return base
  return { ...base, permissionMode, model }
}

/**
 * newestState for an open session: onEvent passes every feed event on, and
 * keeps the newest state frame by seq before the package can drop it. It
 * is let go where its seq no longer orders it, as piko says with
 * replay_truncated (the daemon started again, or the session was taken up
 * again, under a new numbering), and on another session or machine.
 */
export function useNewestState<S extends Says, E extends { type: string; seq?: number; state?: S }>(
  machine: string, sessionId: string, live: S | null, read: (Says & { lastSeq?: number }) | undefined, onEvent: (ev: E) => void,
): { live: S | null; onEvent: (ev: E) => void } {
  const key = `${machine}\n${sessionId}`
  const [kept, setKept] = useState<KeptState<S> | null>(null)
  const handle = useCallback((ev: E) => {
    if (ev.type === 'state' && ev.state && typeof ev.seq === 'number' && ev.seq > 0) {
      const seq = ev.seq, state = ev.state
      setKept(k => k && k.key === key && k.seq >= seq ? k : { key, seq, state })
    } else if (ev.type === 'replay_truncated') {
      setKept(null)
    }
    onEvent(ev)
  }, [key, onEvent])
  const shown = useMemo(() => newestState(live, kept, key, read), [live, kept, key, read])
  return { live: shown, onEvent: handle }
}
