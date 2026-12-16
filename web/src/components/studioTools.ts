/** The Studio's tools in pw code on the person's other machines
 *  (/api/mcp/bridge…): what the Studio knows of each machine, and the
 *  setup it runs there as them over pw ssh. */

/** What the Studio says of its tools on one machine for the viewer. */
export interface MachineTools {
  /** set: pw code there has this Studio; declined: they said not to add it
   *  there; offer: it can be added; command: the Studio does not reach it, and
   *  the person adds it with command; unavailable: neither, why says. */
  state: 'set' | 'declined' | 'offer' | 'command' | 'unavailable'
  machine: string
  machineId: string
  why?: string
  available?: boolean
  /** A session started there from here is given them as it starts. */
  attach?: boolean
  /** The tools Add also sets pw code there to run without asking. */
  allows?: string[]
  /** They chose to add them there, so a session started there adds them. */
  chosen?: boolean
  /** What kept them from being added as a session started there. */
  held?: string
  /** What adds them in a terminal there, and what takes them out. */
  command?: string
  uncommand?: string
  /** Whether the machine reached this Studio over HTTPS when last asked. */
  reach?: ToolsReachState
  /** The tools come over a connection the Studio opens to the machine, so
   *  the machine reaches no address; why it is down now, when it is. */
  relay?: boolean
  relayDown?: string
}

/** Whether a machine reaches the Studio's address over HTTPS (server-go
 *  chat/mcpreach.go): curl's exit code, the HTTP status, and why not. */
export interface ToolsReachState {
  ok: boolean
  exit: number
  status?: number
  why?: string
  checkedAt: string
}

/** POST /api/mcp/bridge/setup's answer. */
export interface SetupResult {
  done: boolean
  /** An entry for another Studio is there: replace it only once asked. */
  ask?: boolean
  current?: string
  changed?: boolean
  replaced?: boolean
  already?: boolean
  machine?: string
  tools?: number
  worked?: boolean
  why?: string
  /** They come over the Studio's own connection to the machine. */
  relay?: boolean
  /** now: the session in front has them already; next: sessions started
   *  there from now on do. */
  live?: 'now' | 'next'
  liveWhy?: string
  /** The tools pw code there runs without asking, how many of those rules
   *  were new, and why it took none. */
  allows?: string[]
  allowed?: number
  allowWhy?: string
}

export async function runSetup(body: { conversationId?: string; machineId?: string; replace?: boolean; check?: boolean }): Promise<SetupResult> {
  const res = await fetch('/api/mcp/bridge/setup', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const out = await res.json().catch(() => ({})) as SetupResult & { error?: string; detail?: string }
  if (!res.ok) throw new Error(out.error ?? out.detail ?? `HTTP ${res.status}`)
  return out
}

/** Takes the Studio's tools, and what it allows, out of pw code on a machine. */
export async function removeTools(body: { conversationId?: string; machineId?: string }): Promise<{ removed: boolean; rules: number }> {
  const res = await fetch('/api/mcp/bridge/remove', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
  const out = await res.json().catch(() => ({})) as { removed?: boolean; rules?: number; error?: string; detail?: string }
  if (!res.ok) throw new Error(out.error ?? out.detail ?? `HTTP ${res.status}`)
  return { removed: !!out.removed, rules: out.rules ?? 0 }
}

/** What a removal did. */
export function removedSaid(r: { removed: boolean; rules: number }, where: string): string {
  return r.removed || r.rules
    ? `This Studio's tools are out of pw code on ${where}, and so is what it allowed there. A session already open keeps the tools it started with.`
    : `pw code on ${where} had none of this Studio's tools.`
}

/** The person took them out of a machine the Studio does not reach. */
export async function forgetMachineTools(machineId: string): Promise<void> {
  await fetch('/api/mcp/bridge/prefs', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ machineId, forget: true }) }).catch(() => {})
}

/** Whether the person wants the tools added on machine; not wanting them
 *  keeps the Studio from offering them there again until they choose. */
export async function setMachineTools(machineId: string, add: boolean): Promise<void> {
  await fetch('/api/mcp/bridge/prefs', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ machineId, add }) }).catch(() => {})
}

const AUTO = 'ade-studio-tools-auto:'

/** Marks a chat just continued with "Add this Studio's tools" ticked, so its
 *  setup card runs the setup as it opens. */
export function markAutoSetup(conversationId: string): void {
  try { sessionStorage.setItem(AUTO + conversationId, '1') } catch { /* the card offers the button instead */ }
}

/** Whether the chat's card is to run the setup as it opens. */
export function autoSetupWaits(conversationId: string): boolean {
  try { return sessionStorage.getItem(AUTO + conversationId) === '1' } catch { return false }
}

/** Whether the chat's card should run the setup now, once. */
export function takeAutoSetup(conversationId: string): boolean {
  try {
    const on = sessionStorage.getItem(AUTO + conversationId) === '1'
    sessionStorage.removeItem(AUTO + conversationId)
    return on
  } catch { return false }
}

/** What a finished setup says, in a sentence or two. */
export function setupSaid(r: SetupResult, where: string, inChat = true): string {
  if (!r.worked) return r.why || `The Studio could not check pw code on ${where}.`
  const n = r.tools ? ` (${r.tools} of them)` : ''
  const how = r.already || r.changed === false
    ? `pw code on ${where} already has this Studio's tools${n}, as you.`
    : `pw code on ${where} now has this Studio's tools${n}, as you, ${r.relay ? RELAYED : 'through its own ACTIVATE sign-in; no key was made'}.`
  const live = r.live === 'now'
    ? ' This session has them now.'
    : ` Sessions you start there from now on have them${r.liveWhy ? `; this one could not take them now (${r.liveWhy.replace(/\.$/, '')})` : inChat ? `; one already open, this one included, ${KEEPS_TOOLS}` : `; one already open ${KEEPS_TOOLS}`}.`
  const reads = r.allowWhy
    ? ` Its tools that only read still ask there, as the Studio could not allow them: ${r.allowWhy.replace(/\.$/, '')}.`
    : r.allows?.length ? ` The ${r.allows.length} that only read run without asking when you type in a session there.` : ''
  return how + live + reads
}

/** How the tools reach a machine the Studio keeps a connection to. */
export const RELAYED = 'over a connection the Studio opens to it, while the Studio is open'

/** What is said where that connection is down. */
export function relayDownSaid(where: string, why: string): string {
  return `The Studio's connection to ${where} is down now: ${why.replace(/\.$/, '')}. It opens again by itself, and before a message you send there.`
}

/** What pw code does with MCP servers: it reads them when a session
 *  starts, so the menu, the setup card and its result say it alike. */
export const KEEPS_TOOLS = 'keeps the tools it started with'

/** The setup card's word for a machine whose pw code has the tools. */
export function machineHasSaid(where: string): string {
  return `pw code on ${where} has this Studio's tools, as you. Sessions started there since it was set up have them; one open from before ${KEEPS_TOOLS}.`
}

/** How a session's tools stand, as the chat's menu says it. */
export function sessionToolsSaid({ tools, continued, relay, machine }: {
  tools: { connected: boolean; count: number; error?: string; has?: boolean; machineHas?: boolean } | null
  continued: boolean; relay: boolean; machine?: string
}): { text: string; ok: boolean; offerNew: boolean } {
  const where = machine || 'its machine'
  if (relay) {
    if (tools?.has) return { ok: true, offerNew: false, text: `This chat's session on ${where} started with this Studio's tools.` }
    // The platform does not pass a session's MCP state on: what is known
    // is whether pw code on the machine has the Studio.
    return tools?.machineHas
      ? { ok: false, offerNew: true, text: `${machineHasSaid(where)} This chat's session has them only if it started after that.` }
      : { ok: false, offerNew: false, text: `This chat's session runs on ${where} and ${KEEPS_TOOLS}. pw code there does not have this Studio's tools yet; the card in the chat adds them, and sessions started there afterwards have them.` }
  }
  if (tools?.connected) return { ok: true, offerNew: false, text: `This chat's pw code session has the Studio's tools: ${tools.count} of them, the index included.` }
  const why = tools?.error ? `: ${tools.error}` : ''
  if (continued) {
    return tools
      ? { ok: false, offerNew: false, text: `This chat's pw code session does not have the Studio's tools${why}. The next message tries to reconnect them.` }
      : { ok: false, offerNew: false, text: 'This session began outside the Studio, so it works with its own tools and not the Studio\'s library tools: pw code cannot add them to a session that already exists.' }
  }
  return { ok: false, offerNew: false, text: `This chat's pw code session does not have the Studio's tools${why}. The next message reconnects them or starts a session that has them.` }
}
