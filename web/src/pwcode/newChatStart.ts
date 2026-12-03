// Where a new pw code chat starts, chosen in its composer before the first
// message (NewChatTarget.tsx). The first message carries it, and the Studio
// makes the chat's session there (server-go chat, pwcodestart.go); with
// nothing chosen, where the Studio always did.
import { startingMode } from '@parallelworks/code'
import { NEW_CHAT } from './newChatPick'

/** The Studio's own pw code machine, as the server names it. */
export const STUDIO_MACHINE = 'studio'

/** What the models offered on a machine turn on. */
export interface MachineFacts { id?: string; claudeCodeAllowed?: boolean; claudeInstalled?: boolean }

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

/** The mode a new chat starts in where the person picked none. */
export const DEFAULT_START_MODE = 'read-only'

function notify(): void {
  for (const l of [...listeners]) l()
}

/** Keeps what each machine the composer lists takes (NewChatTarget.tsx). */
export function setMachineLimits(machines: readonly ({ id: string; remoteMaxPermissionMode?: string | null; permissionModes?: readonly string[] | null })[]): void {
  let changed = false
  for (const m of machines) {
    const next: ModeLimits = { ceiling: m.remoteMaxPermissionMode ?? undefined, accepted: m.permissionModes ?? undefined }
    if (JSON.stringify(limits.get(m.id)) !== JSON.stringify(next)) { limits.set(m.id, next); changed = true }
  }
  if (changed) notify()
}

/** What the machine takes, or nothing where the composer has not listed it. */
export function limitsOf(machineId: string): ModeLimits | undefined {
  return limits.get(machineId)
}

/** The machine a chat is set to start on: another of the person's, or the
 *  Studio's own. */
function machineOf(conversationId: string | null | undefined): string {
  return startOf(conversationId).machine?.id ?? STUDIO_MACHINE
}

/** The mode the chat's session starts in: the one picked, else the most
 *  restrictive, held to what the machine takes; read-only where that is
 *  not known yet. */
export function modeOf(conversationId: string | null | undefined): string {
  const picked = modes.get(conversationId ?? NEW_CHAT) ?? (conversationId && !starts.has(conversationId) ? modes.get(NEW_CHAT) : undefined)
  const on = limits.get(machineOf(conversationId))
  if (!on) return DEFAULT_START_MODE
  return startingMode((picked ?? DEFAULT_START_MODE) as Parameters<typeof startingMode>[0], { remoteMaxPermissionMode: on.ceiling, permissionModes: on.accepted as string[] | undefined })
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
  if (conversationId && !starts.has(conversationId) && !starts.get(NEW_CHAT)?.library) {
    if (starts.has(NEW_CHAT)) {
      starts.set(conversationId, s)
      starts.delete(NEW_CHAT)
    }
    moveMode(conversationId)
  }
  return {
    pwcodeMode: mode,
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
  notify()
}
