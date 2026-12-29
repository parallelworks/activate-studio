import { useEffect, useState } from 'react'

/**
 * The Studio's text size, and whether this is a touch device. Both are on
 * the root element (data-text-size, data-touch), where styles.css reads the
 * sizes from. index.html's theme-boot script puts them there before the
 * first frame, by the same rules as here (web/test/textSize.test.tsx runs
 * both), and followDevice keeps them right after it.
 */

/** Standard is no choice at all, so a later change to it reaches everyone who made none. */
export type TextSize = 'small' | 'standard' | 'large' | 'larger'

export const TEXT_SIZE_OPTIONS: { value: TextSize; label: string }[] = [
  { value: 'small', label: 'Small' },
  { value: 'standard', label: 'Standard' },
  { value: 'large', label: 'Large' },
  { value: 'larger', label: 'Larger' },
]

const KEY = 'ade-text-size'

/** What this browser has chosen. */
export function textSizeChoice(): TextSize {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'small' || v === 'large' || v === 'larger' ? v : 'standard'
  } catch { return 'standard' }
}

function apply(size: TextSize): void {
  document.documentElement.dataset.textSize = size
}

/** Remember a size for this browser and paint in it at once. */
export function setTextSize(size: TextSize): void {
  try {
    if (size === 'standard') localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, size)
  } catch { /* applies to this page only */ }
  apply(size)
}

/**
 * Whether what is pressed here is pressed with a finger, mostly:
 *
 * - The browser says the main pointer is coarse. That covers phones and
 *   tablets, and a Windows tablet with its keyboard off.
 * - An iPad or iPhone, whatever the pointer. An iPad in a keyboard case or
 *   with a mouse says its pointer is fine, but its screen is as far away
 *   as before and is still touched. Safari there calls itself a Mac, and no
 *   Mac has a touch screen.
 * - An Android device, for the same reason.
 *
 * A laptop with a touch screen, used with its mouse or trackpad, says fine
 * and is none of these: it keeps the desktop's sizes. The width of the
 * window says nothing here, since a narrow window on a desktop is still
 * used with a mouse.
 */
export function isTouchDevice(): boolean {
  if (typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches) return true
  if (/^(iPad|iPhone|iPod)/.test(navigator.platform)) return true
  if (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1) return true
  return /Android/.test(navigator.userAgent)
}

/** The same, for a component that shows something on a touch device only.
 *  Followed as a pointer comes and goes. */
export function useTouchDevice(): boolean {
  const [touch, setTouch] = useState(isTouchDevice)
  useEffect(() => {
    if (typeof matchMedia !== 'function') return
    const mq = matchMedia('(pointer: coarse)')
    const on = () => setTouch(isTouchDevice())
    mq.addEventListener?.('change', on)
    return () => mq.removeEventListener?.('change', on)
  }, [])
  return touch
}

/** Follows a keyboard taken off or put on, and a size chosen in another tab. */
export function followDevice(): () => void {
  const touch = () => { document.documentElement.toggleAttribute('data-touch', isTouchDevice()) }
  const stored = (e: StorageEvent) => { if (e.key === KEY || e.key === null) apply(textSizeChoice()) }
  touch()
  apply(textSizeChoice())
  const mq = typeof matchMedia === 'function' ? matchMedia('(pointer: coarse)') : null
  mq?.addEventListener?.('change', touch)
  window.addEventListener('storage', stored)
  return () => {
    mq?.removeEventListener?.('change', touch)
    window.removeEventListener('storage', stored)
  }
}

/** A dense view's text in pixels, for what lays rows out by number: 12 until
 *  the stylesheet says otherwise. Follows the size and the device. */
export function useDensePx(): number {
  const [px, setPx] = useState(densePx)
  useEffect(() => {
    const read = () => setPx(densePx())
    const seen = new MutationObserver(read)
    seen.observe(document.documentElement, { attributes: true, attributeFilter: ['data-text-size', 'data-touch'] })
    read()
    return () => seen.disconnect()
  }, [])
  return px
}

function densePx(): number {
  const root = getComputedStyle(document.documentElement)
  const rem = /^([\d.]+)rem$/.exec(root.getPropertyValue('--t-dense-sm').trim())
  return rem ? Number(rem[1]) * (parseFloat(root.fontSize) || 16) : 12
}
