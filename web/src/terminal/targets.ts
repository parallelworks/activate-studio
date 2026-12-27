import type { PwSystem, UserLibrary } from '../api'
import type { TerminalTarget } from './socket'

/** GET /api/terminal/libraries: a library a shell can open in, where it is
 *  and its folder there. */
export interface TerminalLibrary { id: string; label: string; where: string; folder: string }

/** The libraries, and whether piko opens in the terminal here: the server
 *  says it, since the page does not know the system (piko is not on
 *  Windows yet). */
export interface TerminalPlaces { libraries: TerminalLibrary[]; piko: boolean }

export async function terminalLibraries(): Promise<TerminalPlaces> {
  const res = await fetch('/api/terminal/libraries', { cache: 'no-store' })
  if (!res.ok) return { libraries: [], piko: false }
  const body = await res.json().catch(() => null) as { libraries?: TerminalLibrary[]; piko?: boolean } | null
  return { libraries: body?.libraries ?? [], piko: body?.piko === true }
}

/** A shell in each library's folder, on the system that holds it. */
export function libraryPicks(libraries: TerminalLibrary[]): TerminalPick[] {
  return libraries.map(l => ({
    key: `lib:${l.id}`,
    label: l.label,
    detail: `${l.where}, ${l.folder}`,
    target: { kind: 'library', library: l.id },
  }))
}

/** A shell on this computer, as the Studio's user. */
export const LOCAL_PICK: TerminalPick = { key: 'local', label: 'This computer', detail: 'A shell as the Studio user', target: { kind: 'local' } }

/** piko's list of chats on this computer, from the + arrow's menu, as
 *  `activate-studio piko` opens it. */
export const PIKO_LIST_PICK: TerminalPick = { key: 'piko:', label: 'piko', detail: "piko's list of chats on this computer", target: { kind: 'piko' } }

/** piko on one chat's session, in a tab named after the chat. */
export function pikoPick(session: string, label: string): TerminalPick {
  return { key: `piko:${session}`, label, detail: 'piko on this computer', target: { kind: 'piko', session } }
}

/** A shell the terminal panel offers to open. */
export interface TerminalPick {
  key: string
  label: string
  detail: string
  target: TerminalTarget
  /** The platform resource a cluster pick opens, for its provider icon. */
  system?: PwSystem
}

/**
 * The shells the panel offers: this computer when the Studio does not sign
 * people in, the viewer's own workspace when pw can reach it, the libraries it already reaches over ssh or pw ssh, and the
 * clusters its pw CLI says are up.
 *
 * A cluster is offered only while it answers, the rule ACTIVATE's SSH menu
 * goes by: one that is listed but stopped or still being made would open a
 * tab that dead-ends. A host named only in ~/.ssh/config is not offered
 * either; the Studio has no way to know it answers, and a pick that
 * dead-ends is worse than one that is not there. What it does offer is a
 * site it already uses, so opening it is the same connection the Studio
 * makes elsewhere.
 */
export function terminalTargets(libraries: UserLibrary[] | null, systems: PwSystem[], signedIn: boolean, pwUsable = false): TerminalPick[] {
  const out: TerminalPick[] = []
  const seen = new Set<string>()
  const add = (pick: TerminalPick) => {
    if (seen.has(pick.key)) return
    seen.add(pick.key)
    out.push(pick)
  }

  if (!signedIn) add(LOCAL_PICK)
  // The viewer's ACTIVATE workspace, with their own key. Signed in it is
  // what + opens, never a shell on this computer as the Studio's user;
  // otherwise it is offered beside the clusters.
  if (pwUsable) add(WORKSPACE_PICK)
  // A host or cluster by its own name: the libraries on it are offered on
  // their own, each opening in its folder.
  for (const l of libraries ?? []) {
    const target = targetOf(l)
    // An ssh login is the Studio's own account, which the server refuses
    // where people sign in.
    if (!target || (signedIn && target.kind === 'ssh')) continue
    add({
      key: targetKey(target),
      label: target.kind === 'pw' ? target.site : target.destination,
      detail: target.kind === 'pw' ? 'over pw ssh' : 'over ssh',
      target,
    })
  }
  for (const s of systems) {
    if (!connectable(s)) continue
    add({ key: `pw:${s.name}`, label: s.name, detail: 'over pw ssh', target: { kind: 'pw', site: s.name }, system: s })
  }
  return out
}

/** The viewer's ACTIVATE workspace. The server starts it before the shell
 *  opens, since `pw ssh workspace` connects only to a running one. */
export const WORKSPACE_PICK: TerminalPick = { key: 'workspace', label: 'Your workspace', detail: 'Your ACTIVATE workspace, over pw ssh', target: { kind: 'pw', site: 'workspace' } }

/** Whether a cluster the pw CLI lists answers now. ACTIVATE counts a live
 *  tunnel as active or on; anything else is not up. */
function connectable(s: PwSystem): boolean {
  return s.status === 'active' || s.status === 'on'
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

// The cluster CLI's answer when a cluster is listed but its tunnel is down.
// ACTIVATE's own libraries reach a cluster over the same `pw ssh`; when that
// path fails, the pane says what happened instead of only "exited (1)".
const TUNNEL_FAILURE = /Cluster tunnel not connected/i
export const TUNNEL_MESSAGE = 'ACTIVATE could not reach the cluster: its tunnel is not connected. If the cluster is still starting, wait for it, then Reconnect.'

/** The message a cluster pane shows for what its shell has printed so far,
 *  or null when the output says nothing about the tunnel. */
export function tunnelFailure(output: string): string | null {
  return TUNNEL_FAILURE.test(output) ? TUNNEL_MESSAGE : null
}

export function targetKey(t: TerminalTarget): string {
  switch (t.kind) {
    case 'local': return 'local'
    case 'pw': return `pw:${t.site}`
    case 'ssh': return `ssh:${t.destination}`
    case 'library': return `lib:${t.library}`
    case 'piko': return `piko:${t.session ?? ''}`
  }
}
