import { useEffect, useState } from 'react'
import { useAppConfig } from './config'

/**
 * The address other programs reach this Studio at: MCP clients, piko, and
 * OpenAI-speaking clients, as Settings offers it to copy.
 *
 * In the desktop app's window (the Go window on Linux, Windows and macOS)
 * the page comes through a loopback port of the window's own, which can
 * change from one start to the next and answers only while the window is
 * open. The Studio itself listens on its port of this computer, on
 * 127.0.0.1 (Settings, General, Server), with the same rules for /api/mcp;
 * the app's configuration (/api/config) gives that port, and reads no
 * folder for it. Anywhere else, in a browser or a hosted or remote Studio,
 * the page's own address is the Studio's, and stays as it is.
 *
 * The window's own address is never offered: in the window, an address is
 * a string, undefined while the configuration is still read, or null where
 * the port is not known (none given, a read that failed or did not end).
 */
export type StudioAddress = string | null | undefined

/** How long the page waits for the configuration before it says the
 *  Studio's port is not known now. */
export const ADDRESS_WAIT_MS = 5000

/** Whether the page is shown in the desktop app's window. */
export const inAppWindow = () => typeof window !== 'undefined' && '__studioShell' in window

/** The Studio's address from its port: the page's own outside the app's
 *  window; in it, the port's address, or not known yet (undefined, while
 *  the configuration is read) or at all (null). */
export function studioAddress(port: number | undefined, loaded: boolean, inWindow = inAppWindow(), loc: Pick<Location, 'origin' | 'protocol' | 'hostname'> = location): StudioAddress {
  if (!inWindow) return loc.origin
  if (port) return `${loc.protocol}//${loc.hostname}:${port}`
  return loaded ? null : undefined
}

/** studioAddress from the app's configuration, with `port` where the
 *  component has it from elsewhere; not known after `waitMs` without it. */
export function useStudioAddress(port?: number, waitMs = ADDRESS_WAIT_MS): StudioAddress {
  const cfg = useAppConfig()
  const address = studioAddress(cfg.port ?? port, cfg.loaded)
  const waiting = address === undefined
  const [late, setLate] = useState(false)
  useEffect(() => {
    if (!waiting) return
    const t = setTimeout(() => setLate(true), waitMs)
    return () => clearTimeout(t)
  }, [waiting, waitMs])
  return waiting && late ? null : address
}
