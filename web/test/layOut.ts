import { onTestFinished } from 'vitest'

const SIZES = ['offsetHeight', 'clientHeight', 'offsetWidth', 'clientWidth'] as const

/** Gives every element a size until the test ends: a long list draws only
 *  the rows that fit, and jsdom measures each as zero. */
export function layOut(size = 400): void {
  const rect = Element.prototype.getBoundingClientRect
  for (const k of SIZES) Object.defineProperty(HTMLElement.prototype, k, { configurable: true, get: () => size })
  Element.prototype.getBoundingClientRect = () => ({ x: 0, y: 0, top: 0, left: 0, width: size, height: size, right: size, bottom: size, toJSON() {} }) as DOMRect
  onTestFinished(() => {
    for (const k of SIZES) delete (HTMLElement.prototype as unknown as Record<string, unknown>)[k]
    Element.prototype.getBoundingClientRect = rect
  })
}
