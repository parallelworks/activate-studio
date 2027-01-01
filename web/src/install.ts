import { useSyncExternalStore } from 'react'

/** What browsers that install web apps fire when the Studio qualifies. */
interface InstallPromptEvent extends Event {
  prompt: () => Promise<void>
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>
}

// The event fires once and early, possibly before React renders, so it is
// caught when this module loads; main.tsx imports it first.
let pending: InstallPromptEvent | null = null
const listeners = new Set<() => void>()
const changed = () => { for (const l of listeners) l() }

if (typeof window !== 'undefined') {
  window.addEventListener('beforeinstallprompt', e => {
    // The rail offers it; the browser's own infobar would duplicate it.
    e.preventDefault()
    pending = e as InstallPromptEvent
    changed()
  })
  window.addEventListener('appinstalled', () => { pending = null; changed() })
}

const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

/**
 * Whether the browser can install the Studio as an app now, and a function
 * that asks it to. Only Chromium browsers offer this, and never inside the
 * platform's frame; elsewhere it stays false.
 */
export function useInstall(): { canInstall: boolean; install: () => Promise<void> } {
  const canInstall = useSyncExternalStore(subscribe, () => pending !== null, () => false)
  const install = async () => {
    const e = pending
    if (!e) return
    await e.prompt()
    // A prompt shows once; the browser fires a new event if it is still installable.
    pending = null
    changed()
  }
  return { canInstall, install }
}

/** The display modes an installed app runs in, as against a browser tab. */
const INSTALLED = '(display-mode: standalone), (display-mode: window-controls-overlay), (display-mode: fullscreen)'

/** Whether the Studio runs as an installed app (a PWA's own window, or one
 *  added to an iPad's or iPhone's home screen), which has no address bar
 *  and so no reload of its own. */
export function runsInstalled(): boolean {
  if (typeof window === 'undefined') return false
  if ((navigator as Navigator & { standalone?: boolean }).standalone === true) return true
  try { return matchMedia(INSTALLED).matches } catch { return false }
}

const subscribeInstalled = (l: () => void) => {
  let q: MediaQueryList | null = null
  try { q = matchMedia(INSTALLED) } catch { /* no media queries */ }
  q?.addEventListener?.('change', l)
  return () => q?.removeEventListener?.('change', l)
}

/** runsInstalled, kept current as the app is installed or opened in a tab. */
export function useRunsInstalled(): boolean {
  return useSyncExternalStore(subscribeInstalled, runsInstalled, () => false)
}
