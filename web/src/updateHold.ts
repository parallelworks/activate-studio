/**
 * On Windows the app is replaced once the server has exited for the update
 * and the window has quit, which would end the page in the window with any
 * text not saved. So while the page in the app's window holds text not
 * saved, it says so to the server, which waits before it replaces the app
 * (server-go/internal/updates/held.go); an install pressed in any page of
 * the Studio waits the same. The word is a lease the server lets run out
 * after 3 minutes, so a window that is gone stops holding: renewed every
 * minute, and at once when the page is shown again, since a hidden WebView2
 * window runs its timers about once a minute. Dropped once the text is
 * saved or discarded. No file name is sent.
 */
import { updatesApi } from './api'
import { inWindowsAppWindow } from './nativeShell'

export const RENEW_MS = 60_000

let renewing: ReturnType<typeof setInterval> | null = null

const renew = () => { void updatesApi.holdForText(true).catch(() => {}) }
const shown = () => { if (document.visibilityState === 'visible') renew() }

/** The page holds text not saved, or no longer does. Nothing outside the
 *  app's window on Windows. */
export function holdUpdateForText(on: boolean): void {
  if (!inWindowsAppWindow()) return
  if (on) {
    if (renewing) return
    renew()
    renewing = setInterval(renew, RENEW_MS)
    document.addEventListener('visibilitychange', shown)
    return
  }
  if (!renewing) return
  clearInterval(renewing)
  renewing = null
  document.removeEventListener('visibilitychange', shown)
  void updatesApi.holdForText(false).catch(() => {})
}
