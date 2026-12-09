import type { PwSystem, UserLibrary } from '../api'
import type { TerminalTarget } from './socket'

/** A shell the terminal panel offers to open. */
export interface TerminalPick {
  key: string
  label: string
  detail: string
  target: TerminalTarget
}

/**
 * The shells the panel offers: this computer when the Studio does not sign
 * people in, the libraries it already reaches over ssh or pw ssh, and the
 * clusters its pw CLI lists.
 *
 * A host named only in ~/.ssh/config is not offered. The Studio has no way
 * to know that such a host answers, and a pick that dead-ends in a tab is
 * worse than one that is not there. What it does offer is a site it already
 * uses, so opening it is the same connection the Studio makes elsewhere.
 */
export function terminalTargets(libraries: UserLibrary[] | null, systems: PwSystem[], signedIn: boolean): TerminalPick[] {
  const out: TerminalPick[] = []
  const seen = new Set<string>()
  const add = (pick: TerminalPick) => {
    if (seen.has(pick.key)) return
    seen.add(pick.key)
    out.push(pick)
  }

  if (!signedIn) {
    add({ key: 'local', label: 'This computer', detail: 'A shell as the Studio user', target: { kind: 'local' } })
  }
  for (const l of libraries ?? []) {
    const target = targetOf(l)
    if (!target) continue
    add({
      key: targetKey(target),
      label: l.label,
      detail: target.kind === 'pw' ? `over pw ssh, ${target.site}` : `over ssh, ${target.destination}`,
      target,
    })
  }
  for (const s of systems) {
    add({ key: `pw:${s.name}`, label: s.name, detail: 'over pw ssh', target: { kind: 'pw', site: s.name } })
  }
  return out
}

type RemoteTarget = Extract<TerminalTarget, { kind: 'ssh' }> | Extract<TerminalTarget, { kind: 'pw' }>

/** The target a library's shell uses, or null when it is not a remote site
 *  a shell can open. */
function targetOf(l: UserLibrary): RemoteTarget | null {
  if (l.transport === 'pw' && l.site) return { kind: 'pw', site: l.site }
  const destination = l.destination || l.reached
  if (l.transport === 'ssh' && destination) {
    return { kind: 'ssh', destination, port: l.port ?? undefined, sshOptions: l.sshOptions ?? undefined }
  }
  return null
}

export function targetKey(t: TerminalTarget): string {
  switch (t.kind) {
    case 'local': return 'local'
    case 'pw': return `pw:${t.site}`
    case 'ssh': return `ssh:${t.destination}`
  }
}
