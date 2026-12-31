import { useEffect, useRef, useState } from 'react'
import { Button, Callout, type CalloutTone, CopyButton, Loader, NumberInput } from '@parallelworks/ui'
import { followStudioToPort } from '../nativeShell'
import { useStudioAddress } from '../studioAddress'
import { leavePage, unsavedPath } from '../unsaved'
import { errText, json, post, type SetupStatus } from './PrimaryFolder'
import { AddressCopy } from './StudioAddress'
import { askTerminalsEnd, TerminalsEndNote } from '../terminalsEnd'

/**
 * Settings, General, Server: the port the Studio listens on, which its MCP
 * endpoint (/api/mcp) shares, shown at that port (studioAddress.ts). The
 * macOS app saves a new port for its launcher and restarts on it, and its window follows; elsewhere the port
 * is the PORT environment variable, read at startup. In the macOS app it
 * also says how the app is uninstalled; the page itself never removes it.
 */

const sleep = (ms: number) => new Promise(r => setTimeout(r, ms))

/** The Studio's address on another port of this host. */
export function addressOn(port: number, loc: Pick<Location, 'protocol' | 'hostname'> = location): string {
  return `${loc.protocol}//${loc.hostname}:${port}/`
}

/** Waits for a server to answer at `url`. Another port is another origin,
 *  so this asks without reading the answer: any answer means it is up. */
export async function waitForAddress(url: string, pollMs: number, alive: () => boolean, limitMs = 90_000): Promise<boolean> {
  const until = Date.now() + limitMs
  while (alive() && Date.now() < until) {
    await sleep(pollMs)
    try {
      await fetch(`${url}api/version`, { mode: 'no-cors', cache: 'no-store' })
      return true
    } catch { /* not up yet */ }
  }
  return false
}

/** The Studio's address on another port of this host, as a person reads it. */
const shownAddress = (port: number) => addressOn(port).replace(/\/$/, '')

export function ServerSection({ pollMs = 1000, stillHereMs = 3000, navigate = (url: string) => { location.href = url } }: {
  pollMs?: number
  /** How long the page may still be here after it was sent to the new
   *  address before it says where the Studio is. */
  stillHereMs?: number
  /** For tests: how the page moves to the new address. */
  navigate?: (url: string) => void
}) {
  const [status, setStatus] = useState<SetupStatus | null>(null)
  const [port, setPort] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [moving, setMoving] = useState<number | null>(null)
  // The new port, once it answers and this page is still here: text not
  // saved kept it, or the window did not follow.
  const [moved, setMoved] = useState<number | null>(null)
  const [note, setNote] = useState<{ tone: CalloutTone; text: string } | null>(null)
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    json<SetupStatus>('/api/setup/status').then(s => {
      if (!alive.current) return
      setStatus(s)
      setPort(s.portNext ?? s.port ?? null)
    }).catch(() => {})
    return () => { alive.current = false }
  }, [])

  const running = status?.port ?? (Number(location.port) || null)
  // In the app's window, the Studio's own port, which stays; the window's
  // own port can change from one start to the next.
  const own = useStudioAddress(status?.port)

  /** To the new address, asked first where text is not saved. */
  const goTo = async (to: number) => {
    if (!(await leavePage())) return
    if (await followStudioToPort(to, location.hash)) return
    navigate(`${addressOn(to)}${location.hash}`)
  }

  const save = async () => {
    if (!port) return
    setNote(null)
    // The restart takes this page away: text not saved in the Library is
    // asked about first, and keeping it posts nothing.
    if (!(await leavePage()) || !alive.current) return
    if (!(await askTerminalsEnd('A new port', 'Save and restart')) || !alive.current) return
    setBusy(true)
    try {
      const r = await post<{ saved: boolean; restarting: boolean; port: number; note?: string }>('/api/setup/port', { port })
      if (r.restarting) {
        setMoving(r.port)
        const url = addressOn(r.port)
        // The app's window follows the Studio itself; a browser tab moves
        // once the new address answers, unless text typed since is not
        // saved, which the browser would ask about in its own words.
        const followed = await followStudioToPort(r.port, location.hash)
        const up = await waitForAddress(url, pollMs, () => alive.current)
        if (!alive.current) return
        if (!up) { setMoving(null); setNote({ tone: 'error', text: `The Studio did not answer at ${url}. Open the app again.` }); return }
        if (followed || unsavedPath() === null) {
          if (!followed) navigate(`${url}${location.hash}`)
          await sleep(stillHereMs)
          if (!alive.current) return
        }
        // Still here: say where the Studio is now.
        setMoving(null)
        setMoved(r.port)
        return
      }
      if (r.note) setNote({ tone: r.saved ? 'info' : 'warning', text: r.note })
      setStatus(s => s && { ...s, portNext: r.saved && r.port !== s.port ? r.port : null })
    } catch (e) {
      setNote({ tone: 'error', text: errText(e) })
    } finally {
      if (alive.current) setBusy(false)
    }
  }

  return (
    <div className="settings-field">
      <p className="field-label" style={{ marginTop: 0 }}>Port</p>
      {status?.standalone && status.launcher ? (
        <>
          <p className="muted view-sub">
            The Studio and its MCP endpoint answer on one port of this computer, now {running}. A new port takes a
            restart, after which this window opens the new address. MCP clients set up with the old address need the
            new one, and choices this window remembers, such as the theme, open panels and messages typed and not sent,
            start over there.
          </p>
          {moved !== null ? (
            <Callout tone="info" live>
              The Studio is now at{' '}
              <a href={addressOn(moved)} onClick={e => { e.preventDefault(); void goTo(moved) }}>{shownAddress(moved)}</a>.
            </Callout>
          ) : moving !== null ? (
            <Loader inline size={16} label={`Restarting the Studio on port ${moving}…`} />
          ) : (
            <div className="key-row">
              <NumberInput aria-label="Port" className="port-input" min={1024} max={65535} value={port} onValueChange={v => setPort(v)} />
              <Button variant="primary" loading={busy} disabled={!port || port === (status.portNext ?? running)}
                onClick={() => void save()}>
                Save and restart
              </Button>
            </div>
          )}
          {moving === null && moved === null && <TerminalsEndNote />}
          {status.portNext && moving === null && moved === null && (
            <p className="muted key-note">Port {status.portNext} is saved for the next start.</p>
          )}
        </>
      ) : (
        <p className="muted view-sub">
          The Studio and its MCP endpoint answer on one port{running ? `, now ${running}` : ''}. It is the{' '}
          <code>PORT</code> environment variable, read when the Studio starts (4080 when unset): set it, for
          example <code>PORT=4090</code>, and restart the Studio.
        </p>
      )}
      {note && <Callout tone={note.tone} live>{note.text}</Callout>}
      <p className="field-label">MCP endpoint</p>
      <p className="muted view-sub">
        {own === null
          ? <>The Studio&apos;s port is not known now, so its MCP endpoint, <code>/api/mcp</code> on that port, is not shown.</>
          : <><AddressCopy base={own} path="/api/mcp" label="MCP address" /> Settings, External access has the commands that
            connect a client to it.</>}
      </p>
      {status?.macApp && <Uninstall app={status.macApp} />}
    </div>
  )
}

/** Where the macOS app is uninstalled: its own menu, or the same from Terminal. */
function Uninstall({ app }: { app: string }) {
  const command = `"${app}/Contents/MacOS/ACTIVATE Studio" --uninstall --purge`
  return (
    <>
      <p className="field-label">Uninstall</p>
      <p className="muted view-sub">
        To remove the app and its data, use Uninstall ACTIVATE Studio… in the app menu. It lists what it removes and asks
        first; your documents are never removed. The same from Terminal (without <code>--purge</code> the indexes,
        settings and logs stay):
      </p>
      <p className="muted view-sub"><code>{command}</code><CopyButton text={command} label="uninstall command" /></p>
    </>
  )
}
