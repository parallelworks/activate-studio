import { useEffect, useState } from 'react'

/**
 * The address other programs reach this Studio at: MCP clients, piko, and
 * OpenAI-speaking clients, as Settings offers it to copy.
 *
 * In the desktop app's window (the Go window on Linux, Windows and macOS)
 * the page comes through a loopback port of the window's own, which can
 * change from one start to the next and answers only while the window is
 * open. The Studio itself listens on its port of this computer, on
 * 127.0.0.1 (Settings, General, Server), with the same rules for /api/mcp.
 * Anywhere else, in a browser or a hosted or remote Studio, the page's own
 * address is the Studio's, and stays as it is.
 */

/** Whether the page is shown in the desktop app's window. */
export const inAppWindow = () => typeof window !== 'undefined' && '__studioShell' in window

/** The Studio's address from its port: the page's own outside the app's
 *  window; in it, the port the Studio listens on, or null while that is
 *  not known yet (undefined). A Studio that says no port (null) keeps the
 *  page's address. */
export function studioAddress(port: number | null | undefined, inWindow = inAppWindow(), loc: Pick<Location, 'origin' | 'protocol' | 'hostname'> = location): string | null {
  if (!inWindow) return loc.origin
  if (port === undefined) return null
  return port ? `${loc.protocol}//${loc.hostname}:${port}` : loc.origin
}

/** studioAddress for a component, which asks the Studio its port only in
 *  the app's window: null until the answer. */
export function useStudioAddress(): string | null {
  const inWindow = inAppWindow()
  const [port, setPort] = useState<number | null | undefined>(undefined)
  useEffect(() => {
    if (!inWindow) return
    let live = true
    fetch('/api/setup/status')
      .then(r => (r.ok ? r.json() : null))
      .then((s: { port?: unknown } | null) => { if (live) setPort(typeof s?.port === 'number' ? s.port : null) })
      .catch(() => { if (live) setPort(null) })
    return () => { live = false }
  }, [inWindow])
  return studioAddress(port, inWindow)
}
