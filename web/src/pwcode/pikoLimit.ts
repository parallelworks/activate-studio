import { limitsOf, setMachineLimits, STUDIO_MACHINE } from './newChatStart'

/** This computer's piko limit: the widest mode piko takes from the Studio
 *  or ACTIVATE, and whether ACTIVATE may start sessions here. Read and
 *  changed through the Studio (GET and PATCH /api/chat/pwcode/policy), which
 *  asks piko on this computer. */
export interface PikoPolicy {
  newSessions?: boolean
  start?: boolean
  shell?: boolean
  maxPermissionMode?: string
  managed?: boolean
}

/** What the Studio says of the limit: piko's policy, or why there is none
 *  (missing: a pw older than the route; unread: piko is not answering;
 *  shared: a Studio several people use), and whether an administrator sets
 *  it (managed). */
export interface PolicyAnswer {
  policy?: PikoPolicy
  daemon?: 'account' | 'endpoint'
  managed?: boolean
  missing?: string
  /** No daemon runs yet: Start piko starts the one the chats would use. */
  stopped?: string
  unread?: string
  shared?: string
}

/** The limits a person may pick, narrowest first. */
export const LIMIT_MODES = ['read-only', 'accept-edits', 'auto', 'bypass-permissions'] as const
export type LimitMode = (typeof LIMIT_MODES)[number]

export const LIMIT_LABELS: Record<LimitMode, string> = {
  'read-only': 'Read only',
  'accept-edits': 'Accept edits',
  auto: 'Auto',
  'bypass-permissions': 'Bypass permissions',
}

/** The event the limit's pages hear when it changes on one of them. */
export const PIKO_POLICY_EVENT = 'studio:piko-policy'

/** Other tabs of this Studio hear a change over this channel. */
const CHANNEL = 'studio-piko-policy'
const channel: BroadcastChannel | null = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel(CHANNEL)

/** Calls heard whenever this computer's limit changes, on this page or in
 *  another tab of this Studio; returns the unsubscribe. */
export function onPolicyChanged(heard: (answer: PolicyAnswer) => void): () => void {
  const here = (e: Event) => heard((e as CustomEvent<PolicyAnswer>).detail ?? {})
  const there = (e: MessageEvent) => heard((e.data ?? {}) as PolicyAnswer)
  window.addEventListener(PIKO_POLICY_EVENT, here)
  channel?.addEventListener('message', there)
  return () => { window.removeEventListener(PIKO_POLICY_EVENT, here); channel?.removeEventListener('message', there) }
}

/** This computer's record in a new chat's list follows a change. */
function followCeiling(answer: PolicyAnswer) {
  const ceiling = answer.policy?.maxPermissionMode
  if (ceiling) setMachineLimits([{ id: STUDIO_MACHINE, remoteMaxPermissionMode: ceiling, permissionModes: limitsOf(STUDIO_MACHINE)?.accepted ?? null }])
}
channel?.addEventListener('message', e => followCeiling((e.data ?? {}) as PolicyAnswer))

const rank = (mode: string | undefined) => LIMIT_MODES.indexOf(mode as LimitMode)

/** Whether a limit leaves Auto out: it is known, and narrower than Auto. */
export function leavesAutoOut(ceiling: string | undefined, accepted?: readonly string[]): boolean {
  if (accepted && !accepted.includes('auto')) return false
  const r = rank(ceiling)
  return r >= 0 && r < rank('auto')
}

/** A mode refused at piko's limit on this computer, as the Studio read it
 *  then (server-go chat/pwcodelimitnow.go): the limit, or none where piko
 *  did not answer. A new chat's list follows the limit at once, and the
 *  pages that show it read it again (onPolicyChanged, with no policy). */
export function limitRefused(ceiling: unknown): void {
  if (typeof ceiling === 'string' && rank(ceiling) >= 0) followCeiling({ policy: { maxPermissionMode: ceiling } })
  window.dispatchEvent(new CustomEvent(PIKO_POLICY_EVENT, { detail: {} }))
}

export function limitLabel(mode: string | undefined): string {
  return LIMIT_LABELS[mode as LimitMode] ?? mode ?? ''
}

export async function readPolicy(): Promise<PolicyAnswer> {
  try {
    const r = await fetch('/api/chat/pwcode/policy')
    if (!r.ok) return { unread: `The Studio answered ${r.status}.` }
    return (await r.json()) as PolicyAnswer
  } catch {
    return { unread: 'The Studio did not answer.' }
  }
}

/** Starts the daemon this computer's chats would use, and reads its limit. */
export async function startForPolicy(): Promise<PolicyAnswer> {
  try {
    const r = await fetch('/api/chat/pwcode/policy/start', { method: 'POST' })
    const d = await r.json().catch(() => ({})) as PolicyAnswer & { error?: string }
    return r.ok ? d : { unread: d.error || `The Studio answered ${r.status}.` }
  } catch {
    return { unread: 'The Studio did not answer.' }
  }
}

export interface PolicyChange { maxPermissionMode?: LimitMode; start?: boolean; confirm?: boolean }

/** Changes this computer's limit; the composer's list for this computer
 *  follows at once, and the pages that show it, here and in other tabs,
 *  hear it (onPolicyChanged). */
export async function changePolicy(change: PolicyChange): Promise<{ ok: true; answer: PolicyAnswer } | { ok: false; error: string }> {
  let r: Response
  try {
    r = await fetch('/api/chat/pwcode/policy', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(change),
    })
  } catch {
    return { ok: false, error: 'The Studio did not answer.' }
  }
  const body = await r.json().catch(() => ({})) as PolicyAnswer & { error?: string }
  if (!r.ok) return { ok: false, error: body.error || `The Studio answered ${r.status}.` }
  followCeiling(body)
  window.dispatchEvent(new CustomEvent(PIKO_POLICY_EVENT, { detail: body }))
  try { channel?.postMessage(body) } catch { /* a closed channel: other tabs read it on their next listing */ }
  return { ok: true, answer: body }
}
