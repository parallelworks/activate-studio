import { useSyncExternalStore } from 'react'
import type { PWCodePlatform } from './platform'

/**
 * Where pw code was last refused for the ACTIVATE platform it runs on, as
 * the answer that refused it said: by a chat's id, for a message it was
 * sent, or a machine's, for a session shown from it. Kept until pw code
 * there answers, or is restarted.
 */
const refused = new Map<string, PWCodePlatform>()
const listeners = new Set<() => void>()
const tell = () => { for (const l of [...listeners]) l() }

export const ofChat = (id: string | null | undefined): string => (id ? `chat ${id}` : '')
export const ofMachine = (id: string): string => `machine ${id}`

export function setRefused(key: string, platform: PWCodePlatform): void {
  if (!key) return
  refused.set(key, platform)
  tell()
}

/** pw code there answered; with no key, all of them may have changed. */
export function clearRefused(key?: string): void {
  if (key === undefined ? !refused.size : !refused.delete(key)) return
  if (key === undefined) refused.clear()
  tell()
}

/** The refusal kept for key, as it changes. */
export function useRefused(key: string): PWCodePlatform | undefined {
  return useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => refused.get(key))
}
