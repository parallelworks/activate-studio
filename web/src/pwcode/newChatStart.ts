// Where a new pw code chat starts, chosen in its composer before the first
// message (NewChatTarget.tsx). The first message carries it, and the Studio
// makes the chat's session there (server-go chat, pwcodestart.go); with
// nothing chosen, where the Studio always did.
import { startingMode } from '@parallelworks/piko'
import { NEW_CHAT } from './newChatPick'

/** The Studio's own pw code machine, as the server names it. */
export const STUDIO_MACHINE = 'studio'

/** What the models offered on a machine turn on. */
export interface MachineFacts { id?: string; name?: string; claudeCodeAllowed?: boolean; claudeInstalled?: boolean }

export interface NewChatStart {
  /** Another of the person's machines; none is the Studio's own. */
  machine?: MachineFacts & { id: string }
  /** The folder; none is the default on the Studio's own machine. */
  folder?: string
  /** Whether to add the Studio's tools there first, where it was asked. */
  tools?: boolean
  /** The Library's folder or file the chat was started at (chatHere.ts),
   *  while the machine and the folder are still the ones found for it: the
   *  Studio finds them again, and starts the session nowhere else. */
  library?: { id: string; path: string; machineName: string }
}

// The machine last chosen for a new chat, kept in this browser as its chip
// and first message need it, so that both have it before the platform has
// listed the person's machines. It is the person's who chose it.
const LAST_MACHINE = 'studio.chat.startMachine'
let viewer = ''

/** Says whose new chats these are (viewerCache.ts). */
export function setStartViewer(username: string): void { viewer = username }

/** Where the person's last new chat was set to start, undefined for the
 *  Studio's own machine. */
export function lastStart(): NewChatStart | undefined {
  try {
    const v = JSON.parse(localStorage.getItem(LAST_MACHINE) ?? 'null') as { by?: string; start?: NewChatStart } | null
    if (!v || v.by !== viewer || typeof v.start?.machine?.id !== 'string') return undefined
    const { id, name, claudeCodeAllowed, claudeInstalled } = v.start.machine
    return { machine: { id, name, claudeCodeAllowed, claudeInstalled }, ...(typeof v.start.folder === 'string' && v.start.folder ? { folder: v.start.folder } : {}) }
  } catch { return undefined }
}

/** Keeps it for the next new chat; {} is the Studio's own machine. */
export function rememberStart({ machine, folder }: NewChatStart): void {
  try {
    if (!machine) localStorage.removeItem(LAST_MACHINE)
    else localStorage.setItem(LAST_MACHINE, JSON.stringify({ by: viewer, start: { machine, ...(folder ? { folder } : {}) } }))
  } catch { /* storage unavailable: the choice lasts for this chat */ }
}

const starts = new Map<string, NewChatStart>()
const listeners = new Set<() => void>()
const NONE: NewChatStart = {}

/** What a machine's pw code takes from the Studio, as its listing says:
 *  its remote permission ceiling and the modes it knows. */
export interface ModeLimits { ceiling?: string; accepted?: readonly string[] }

/** The mode picked for each new chat, apart from where it starts, so that
 *  choosing a machine or a folder keeps it. */
const modes = new Map<string, string>()
const limits = new Map<string, ModeLimits>()
/** The limits each machine last gave, kept when piko is silent at a later
 *  listing, so that a pick held to them stays as it was shown. */
const seen = new Map<string, ModeLimits>()

/** The mode a new chat starts in where the person picked none and Settings
 *  names none: auto, held to what the machine takes (startModeWithin). */
export const DEFAULT_START_MODE = 'auto'

/** The mode Settings starts new chats in (pw code permissions), as the
 *  composer's listing says; '' for none. */
let deployed = ''

/** The modes a ceiling may name, narrowest first, as the server ranks them. */
const RANKED = ['read-only', 'accept-edits', 'auto', 'bypass-permissions']

/** wanted held to what a machine takes: never wider than wanted, and the
 *  widest mode at or below it that the machine's pw code lists and its
 *  ceiling allows (startingMode). A ceiling the Studio does not know allows
 *  read-only, as the server holds it. plan, which has no rank, is kept. */
export function startModeWithin(wanted: string, on: ModeLimits): string {
  if (wanted === 'plan') return wanted
  if (on.ceiling && !RANKED.includes(on.ceiling)) return 'read-only'
  return startingMode(wanted as Parameters<typeof startingMode>[0], { remoteMaxPermissionMode: on.ceiling, permissionModes: on.accepted as string[] | undefined })
}

/** Keeps the mode Settings starts new chats in, from the composer's listing. */
export function setDeployedMode(mode: string | null | undefined): void {
  const next = mode ?? ''
  if (next === deployed) return
  deployed = next
  notify()
}

function notify(): void {
  for (const l of [...listeners]) l()
}

/** Keeps what each machine the composer lists takes (NewChatTarget.tsx). */
export function setMachineLimits(machines: readonly ({ id: string; remoteMaxPermissionMode?: string | null; permissionModes?: readonly string[] | null })[]): void {
  let changed = false
  for (const m of machines) {
    // The Studio's own machine with neither: piko did not answer, so its
    // limits are not known (none is guessed, and no mode is sent); another
    // machine that names none is an older pw, held by its own rule.
    if (m.id === STUDIO_MACHINE && !m.remoteMaxPermissionMode && !m.permissionModes?.length) {
      if (limits.delete(m.id)) changed = true
      continue
    }
    const next: ModeLimits = { ceiling: m.remoteMaxPermissionMode ?? undefined, accepted: m.permissionModes ?? undefined }
    if (JSON.stringify(limits.get(m.id)) !== JSON.stringify(next)) { limits.set(m.id, next); changed = true }
    seen.set(m.id, limits.get(m.id) ?? next)
  }
  if (changed) notify()
}

/** What one machine gives now, else what it gave last: Settings, piko
 *  keeps its list of modes as it changes the limit (pikoLimit.ts). */
export function limitsOf(machineId: string): ModeLimits | undefined {
  return limits.get(machineId) ?? seen.get(machineId)
}

/** The machine a chat is set to start on: another of the person's, or the
 *  Studio's own. */
function machineOf(conversationId: string | null | undefined): string {
  return startOf(conversationId).machine?.id ?? STUDIO_MACHINE
}

/** The mode the person picked for the chat, if any. */
function pickedOf(conversationId: string | null | undefined): string | undefined {
  return modes.get(conversationId ?? NEW_CHAT) ?? (conversationId && !starts.has(conversationId) ? modes.get(NEW_CHAT) : undefined)
}

/** Whether the chat has a pick no wider than the default, which holds
 *  whether or not the machine's limits are known. Only bypass waits for
 *  them. */
function narrowPick(conversationId: string | null | undefined): boolean {
  const p = pickedOf(conversationId)
  return !!p && p !== 'bypass-permissions'
}

/** The limits a chat's mode is held to and its picker offers: the machine's
 *  now, else, for a narrow pick, the ones it last gave, if any. */
export function shownLimits(conversationId: string | null | undefined): ModeLimits | undefined {
  const machine = machineOf(conversationId)
  return limits.get(machine) ?? (narrowPick(conversationId) ? seen.get(machine) : undefined)
}

/** The mode the chat's session starts in: the one picked, else the one
 *  Settings names, else auto, held to what the machine takes. Bypass only
 *  where the person picked it. A pick no wider than the default holds
 *  while the machine's limits are not known, held to the ones it last
 *  gave. Otherwise, until they are known, it is the default, unheld, and
 *  the first message names none: the server starts the session by the
 *  same rule (pwcodestart.go, defaultStartMode). A plan goes to no other
 *  machine, which starts read-only. */
export function modeOf(conversationId: string | null | undefined): string {
  const machine = machineOf(conversationId)
  const narrow = narrowPick(conversationId)
  const on = shownLimits(conversationId)
  const wanted = ((limits.has(machine) || narrow) && pickedOf(conversationId)) || deployed || DEFAULT_START_MODE
  if (wanted === 'plan' && machine !== STUDIO_MACHINE) return 'read-only'
  return on ? startModeWithin(wanted, on) : wanted
}

/** Picks the mode the chat's session starts in. */
export function setMode(conversationId: string | null | undefined, mode: string): void {
  const key = conversationId ?? NEW_CHAT
  if (modes.get(key) === mode) return
  modes.set(key, mode)
  notify()
}

export function startOf(conversationId: string | null | undefined): NewChatStart {
  const own = starts.get(conversationId ?? NEW_CHAT)
  if (own || !conversationId) return own ?? NONE
  // One from the Library is the new chat's alone (bindLibraryStart).
  const next = starts.get(NEW_CHAT)
  return next && !next.library ? next : NONE
}

/** Whether where the chat starts has been set, to the default or not. */
export function hasStart(conversationId: string | null | undefined): boolean {
  return starts.has(conversationId ?? NEW_CHAT) || (!!conversationId && !!starts.get(NEW_CHAT) && !starts.get(NEW_CHAT)?.library)
}

/** Gives the new chat's start from the Library to the conversation made
 *  for it, before its first message; false for any other new chat. */
export function bindLibraryStart(conversationId: string): boolean {
  const s = starts.get(NEW_CHAT)
  if (!s?.library) return false
  starts.set(conversationId, s)
  starts.delete(NEW_CHAT)
  moveMode(conversationId)
  notify()
  return true
}

/** The new chat's mode goes with its start to the conversation made for it. */
function moveMode(conversationId: string): void {
  const m = modes.get(NEW_CHAT)
  if (m === undefined || modes.has(conversationId)) return
  modes.set(conversationId, m)
  modes.delete(NEW_CHAT)
}

/** Sets where the chat starts, whole: {} is the default. */
export function setStart(conversationId: string | null | undefined, next: NewChatStart): void {
  const had = startOf(conversationId)
  if (JSON.stringify(had) === JSON.stringify(next)) return
  starts.set(conversationId ?? NEW_CHAT, next)
  notify()
}

/** What a message to the Studio carries for the session it makes: the
 *  choice of a chat with no conversation yet moves to the one it gets. */
export function firstMessageStart(conversationId: string | null | undefined): { pwcodeMachine?: string; pwcodeFolder?: string; pwcodeMode?: string; pwcodeTools?: boolean; pwcodeLibrary?: string; pwcodePath?: string } {
  const s = startOf(conversationId)
  const mode = modeOf(conversationId)
  // The machine's limits not known, with no pick that holds without them,
  // or a plan from Settings: the server starts the session as Settings and
  // the machine say. A plan the person picked goes with the message, so
  // the session starts as the chip says (the server refuses it in words
  // where piko takes no plan).
  const asks = (limits.has(machineOf(conversationId)) || narrowPick(conversationId)) && (mode !== 'plan' || pickedOf(conversationId) === 'plan')
  if (conversationId && !starts.has(conversationId) && !starts.get(NEW_CHAT)?.library) {
    if (starts.has(NEW_CHAT)) {
      starts.set(conversationId, s)
      starts.delete(NEW_CHAT)
    }
    moveMode(conversationId)
  }
  return {
    ...(asks ? { pwcodeMode: mode } : {}),
    ...(s.machine ? { pwcodeMachine: s.machine.id, ...(s.tools !== undefined ? { pwcodeTools: s.tools } : {}) } : {}),
    ...(s.folder ? { pwcodeFolder: s.folder } : {}),
    ...(s.library ? { pwcodeLibrary: s.library.id, pwcodePath: s.library.path } : {}),
  }
}

/** Forgets a start from the Library no message was sent on. */
export function dropLibraryStart(): void {
  if (startOf(null).library) setStart(null, {})
}

export function onStart(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** Forgets every choice: someone else is the viewer, or their ACTIVATE
 *  sign-in changed (viewerCache.ts). */
export function forgetStarts(): void {
  starts.clear()
  modes.clear()
  limits.clear()
  seen.clear()
  deployed = ''
  notify()
}
