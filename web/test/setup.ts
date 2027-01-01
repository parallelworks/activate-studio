import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { afterEach } from 'vitest'
import { resetLiveForTests } from '../src/live'
import { forgetSharedReads } from '../src/sharedRead'

// Vitest runs without globals here, so Testing Library's automatic
// unmount does not register itself; each test starts from an empty body,
// and with no chat kept open by the one before (chat/keptChat.ts, whose
// key is removed here as it is: no part of the page is loaded before a
// test's own stand-ins).
afterEach(() => {
  cleanup(); resetLiveForTests(); forgetSharedReads()
  for (const s of [sessionStorage, localStorage]) s.removeItem('studio.chat.open')
})

// jsdom's selector engine recurses until the stack runs out on the top-layer
// states that popup positioning asks about, so opening a menu, select or
// popover took seconds per frame; nothing in jsdom is ever in the top layer.
const nativeMatches = Element.prototype.matches
Element.prototype.matches = function (this: Element, selector: string) {
  if (/:(modal|popover-open|fullscreen)\b/.test(selector)) return false
  return nativeMatches.call(this, selector)
}
