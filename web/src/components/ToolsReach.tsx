import { useCallback, useEffect, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { type MachineTools, RELAYED, type ToolsReachState } from './studioTools'

/** POST /api/mcp/bridge/reach: whether the machine reaches this Studio's
 *  address over HTTPS, as its pw code must for the Studio's tools. The
 *  Studio asks over pw ssh as the person and keeps the answer a while;
 *  fresh asks again. */
async function askReach(machineId: string, fresh: boolean): Promise<ToolsReachState> {
  const res = await fetch('/api/mcp/bridge/reach', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ machineId, fresh }) })
  const out = await res.json().catch(() => ({})) as ToolsReachState & { error?: string; detail?: string }
  if (!res.ok) throw new Error(out.error ?? out.detail ?? `HTTP ${res.status}`)
  return out
}

/**
 * How the Studio's tools get to a machine they are offered on: over the
 * Studio's own connection to it, or over HTTPS from it (HttpsReach).
 */
export function ToolsReach({ tools }: { tools: MachineTools }) {
  return tools.relay
    ? <p className="muted" data-testid="tools-reach" data-state="relay">The tools reach {tools.machine} {RELAYED}.</p>
    : <HttpsReach tools={tools} />
}

/**
 * Where the Studio's tools are offered on a machine it reaches: whether that
 * machine reaches the Studio over HTTPS, and why not, with Check again.
 * Nothing while the Studio cannot ask (the machine off, no sign-in).
 */
function HttpsReach({ tools }: { tools: MachineTools }) {
  const [reach, setReach] = useState<ToolsReachState | undefined>(tools.reach)
  const [busy, setBusy] = useState(false)
  const [gone, setGone] = useState(false)
  const ask = useCallback(async (fresh: boolean) => {
    setBusy(true)
    try { setReach(await askReach(tools.machineId, fresh)) } catch { setGone(true) } finally { setBusy(false) }
  }, [tools.machineId])
  useEffect(() => { if (!tools.reach) void ask(false) }, [tools.reach, ask])
  if (gone) return null
  if (!reach) {
    return <p className="muted" data-testid="tools-reach" data-state="checking">Checking that {tools.machine} reaches this Studio over HTTPS…</p>
  }
  if (reach.ok) {
    return <p className="muted" data-testid="tools-reach" data-state="ok">{tools.machine} reaches this Studio over HTTPS.</p>
  }
  return (
    <div className="tools-reach warn" data-testid="tools-reach" data-state="failed">
      <p>{tools.machine} cannot reach this Studio over HTTPS, so its pw code would not reach the Studio's tools. {reach.why}</p>
      <p><Button variant="secondary" size="sm" loading={busy} disabled={busy} onClick={() => void ask(true)}>Check again</Button></p>
    </div>
  )
}
