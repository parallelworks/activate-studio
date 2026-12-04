import { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, Callout, EmptyState } from '@parallelworks/ui'
import { api, type PwSystem, type UserLibrary } from '../api'
import { useShared } from '../statusShare'
import { Terminal } from '../terminal/Terminal'
import { checkTerminal, openTerminal, type TerminalLink, type TerminalState, type TerminalTarget } from '../terminal/socket'

/**
 * The Studio's terminal: a shell on this computer, on a host over ssh, or
 * on a cluster over pw ssh. It opens as the person, not the deployment:
 * pw ssh runs with the viewer's own platform key, so people sharing a
 * Studio act as themselves on a cluster.
 */
export function TerminalView() {
  const [target, setTarget] = useState<TerminalTarget>({ kind: 'local' })
  const [customHost, setCustomHost] = useState('')
  const [libraries, setLibraries] = useState<UserLibrary[] | null>(null)
  const [hosts, setHosts] = useState<string[]>([])
  const [systems, setSystems] = useState<PwSystem[]>([])
  const [link, setLink] = useState<TerminalLink | null>(null)
  const [state, setState] = useState<TerminalState>('connecting')
  const [reason, setReason] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  // With sign-in on this computer's shell would act as the Studio's
  // account, so the server refuses it and the page does not offer it.
  const authOn = useShared().authEnabled

  useEffect(() => {
    let live = true
    api.userLibraries().then(r => { if (live) setLibraries(r.libraries ?? []) }, () => { if (live) setLibraries([]) })
    api.sshHosts().then(r => { if (live) setHosts(r.hosts ?? []) }, () => {})
    api.pwSystems().then(r => { if (live) setSystems(r.systems ?? []) }, () => {})
    return () => { live = false }
  }, [])

  // A terminal lives while the page shows it; leaving the page ends it.
  useEffect(() => {
    if (!link) return
    const off = link.onState((s, why) => { setState(s); setReason(why) })
    return () => { off(); link.close() }
  }, [link])

  const open = useCallback(async (t: TerminalTarget) => {
    setTarget(t)
    setError(null)
    setState('connecting')
    setReason(null)
    let why: string | null = null
    try {
      why = await checkTerminal(t)
    } catch {
      // The check itself failed; the socket's own answer will say what it can.
    }
    if (why) {
      setError(why)
      setState('failed')
      return
    }
    setLink(openTerminal(t, 80, 24))
  }, [])

  const targets = useMemo(() => targetsOf(libraries, hosts, systems, authOn === true), [libraries, hosts, systems, authOn])
  // A remote target picked before auth was known, or a local one the server
  // refuses, falls back to the first offered.
  const active = useMemo(
    () => (target && targets.some(t => sameTarget(t.target, target)) ? target : targets[0]?.target ?? null),
    [target, targets],
  )

  if (link) {
    return (
      <div className="terminal-page">
        <div className="terminal-head">
          <span className="terminal-where">{labelOf(target)}</span>
          <Button variant="secondary" size="sm" onClick={() => { link.close(); setLink(null) }}>Close</Button>
        </div>
        <Terminal
          connection={link}
          title={labelOf(target)}
          connecting={state === 'connecting'}
          closedText={reason ?? (state === 'failed' ? 'The terminal did not open.' : undefined)}
          onReconnect={() => open(target)}
        />
      </div>
    )
  }

  return (
    <div className="terminal-page terminal-choose">
      <h2 className="terminal-h">Open a terminal</h2>
      <p className="terminal-note">
        {authOn ? 'With sign-in on, the shell on this computer is not offered: it would act as the Studio\'s own account. ' : 'A shell on this computer runs as the Studio\'s own user. '}
        A host over ssh uses this computer's keys and <code>~/.ssh/config</code>; a cluster over pw ssh runs
        with your own ACTIVATE sign-in.
      </p>
      {error && <Callout tone="error" title="The terminal did not open">{error}</Callout>}
      {targets.length === 0 && libraries === null ? null : (
        <div className="terminal-targets">
          {targets.map(t => (
            <button
              key={t.key}
              type="button"
              className={`terminal-target${active !== null && sameTarget(t.target, active) ? ' picked' : ''}`}
              onClick={() => setTarget(t.target)}
            >
              <span className="terminal-target-label">{t.label}</span>
              <span className="terminal-target-detail">{t.detail}</span>
            </button>
          ))}
        </div>
      )}
      <form
        className="terminal-custom"
        onSubmit={e => {
          e.preventDefault()
          const host = customHost.trim()
          if (!host) return
          setTarget({ kind: 'ssh', destination: host })
          open({ kind: 'ssh', destination: host })
        }}
      >
        <input
          className="input"
          list="terminal-ssh-hosts"
          placeholder="Another host over ssh (user@host or an ~/.ssh/config alias)"
          value={customHost}
          onChange={e => setCustomHost(e.target.value)}
        />
        <datalist id="terminal-ssh-hosts">
          {hosts.map(h => <option key={h} value={h} />)}
        </datalist>
        <Button type="button" disabled={!active} onClick={() => { if (active) void open(active) }}>
          Open {active ? labelOf(active) : 'a terminal'}
        </Button>
      </form>
      {systems.length > 0 && (
        <p className="terminal-note">
          Clusters this Studio can reach over pw ssh: {systems.map(s => s.name).join(', ')}.
        </p>
      )}
      {libraries !== null && targets.length === 0 && (
        <EmptyState
          title="No remote systems yet"
          description={authOn
            ? 'With sign-in on, this computer is not offered. Add a library on an ssh host or a cluster.'
            : 'Add a library on an ssh host or a cluster, or open a shell on this computer.'}
        />
      )}
    </div>
  )
}

type Pick = { key: string; label: string; detail: string; target: TerminalTarget }

function targetsOf(libraries: UserLibrary[] | null, hosts: string[], systems: PwSystem[], signedIn: boolean): Pick[] {
  const out: Pick[] = signedIn ? [] : [{ key: 'local', label: 'This computer', detail: 'A shell as the Studio user', target: { kind: 'local' } }]
  const seen = new Set<string>(signedIn ? [] : ['local'])
  for (const h of hosts) {
    const key = `ssh:${h}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ key, label: h, detail: 'over ssh', target: { kind: 'ssh', destination: h } })
  }
  for (const l of libraries ?? []) {
    const t = targetOf(l)
    if (!t) continue
    const key = targetKey(t)
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ key, label: l.label, detail: t.kind === 'pw' ? `over pw ssh, ${t.site}` : `over ssh, ${t.destination}`, target: t })  }
  for (const s of systems) {
    const key = `pw:${s.name}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ key, label: s.name, detail: 'over pw ssh', target: { kind: 'pw', site: s.name } })
  }
  return out
}

function targetOf(l: UserLibrary): RemoteTarget | null {
  if (l.transport === 'pw' && l.site) return { kind: 'pw', site: l.site }
  const destination = l.destination || l.reached
  if (l.transport === 'ssh' && destination) {
    return { kind: 'ssh', destination, port: l.port ?? undefined, sshOptions: l.sshOptions ?? undefined }
  }
  return null
}

type RemoteTarget = Extract<TerminalTarget, { kind: 'ssh' }> | Extract<TerminalTarget, { kind: 'pw' }>

function targetKey(t: TerminalTarget): string {
  switch (t.kind) {
    case 'local': return 'local'
    case 'pw': return `pw:${t.site}`
    case 'ssh': return `ssh:${t.destination}`
  }
}

function sameTarget(a: TerminalTarget, b: TerminalTarget): boolean {
  return targetKey(a) === targetKey(b)
}

function labelOf(t: TerminalTarget): string {
  switch (t.kind) {
    case 'local': return 'This computer'
    case 'pw': return t.site
    case 'ssh': return t.destination
  }
}
