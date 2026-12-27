import type { MouseEvent } from 'react'
import { linkStart } from './itemLinks'
import { leavePage, unsavedPath } from './unsaved'

/** Inside the platform's embedded session view a provider's sign-in does
 *  not complete, so there it opens in a tab of its own. */
export function embedded(): boolean {
  try { return window.self !== window.top } catch { return true }
}

export function signInHref(loginUrl: string): string {
  return `${loginUrl}?returnTo=${encodeURIComponent(location.pathname + location.search + location.hash)}`
}

/** A sign-in link's click, where the link takes this tab: with text in the
 *  Library not saved it asks first, and goes only after Save or Discard. A
 *  click that opens another tab or window goes as it is. */
export function signInClick(e: MouseEvent<HTMLElement>) {
  const href = e.currentTarget.getAttribute('href')
  if (!href || embedded() || unsavedPath() === null) return
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
  e.preventDefault()
  void leavePage().then(go => { if (go) location.assign(href) })
}

/** Where someone who has not signed in does so, back to this place after:
 *  the Studio's own page, else the Studio's address on the platform, which
 *  asks first. '' where neither is known, or they are there already. */
export function signInPlace(cfg: { signInUrl?: string; linkBase?: string }): string {
  if (cfg.signInUrl) return signInHref(cfg.signInUrl)
  if (!cfg.linkBase || linkStart(cfg.linkBase) === linkStart('')) return ''
  return `${linkStart(cfg.linkBase)}/${location.hash}`
}

/** Sent where a chat is refused for want of a sign-in. */
export const SIGN_IN_TO_CHAT = 'ade:sign-in-to-chat'
