import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { markThreadBars } from '../src/threadBars'

const GTK = 'Mozilla/5.0 (X11; Ubuntu; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/60.5 Safari/605.1.15'
const SAFARI = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15'
const CHROME = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36'

describe('scrollbars of the boxes in a chat', () => {
  it('are drawn as part of the box in the Linux app alone', () => {
    const marked = (ua: string) => { const e = document.createElement('html'); markThreadBars(e, ua); return e.dataset.threadBars }
    expect([GTK, SAFARI, CHROME].map(marked)).toEqual(['drawn', undefined, undefined])
  })

  // jsdom draws no scrollbar, so this reads the rules: a box with the
  // system's scrollbar-width or scrollbar-color ignores ::-webkit-scrollbar.
  it('leave the system\'s own bars off there', () => {
    const css = readFileSync('src/styles.css', 'utf8')
    expect(css).toMatch(/\[data-thread-bars\] \[data-transcript\] \* \{ scrollbar-width: auto; scrollbar-color: auto; \}/)
    expect(css).toMatch(/\[data-thread-bars\] \[data-transcript\] ::-webkit-scrollbar \{ width: 8px; height: 8px;/)
  })
})
