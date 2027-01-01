import { readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import { ANSI_NAMES, PALETTES, type TermLook } from '../src/terminal/palettes'

// WCAG 2's relative luminance and contrast ratio, from 1 to 21.
function luminance(hex: string): number {
  const h = hex.replace('#', '')
  const [r, g, b] = [0, 2, 4].map(i => {
    const c = parseInt(h.slice(i, i + 2), 16) / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

// The colors a program paints backgrounds in rather than writes text in.
// Black on dark: a black light enough to read would not read as black.
const NOT_TEXT: Record<TermLook, string[]> = { dark: ['black'], light: [] }

// The panel's own tokens for a look, as styles.css declares them.
function panelTokens(look: TermLook): Record<string, string> {
  const css = readFileSync(path.join(__dirname, '../src/styles.css'), 'utf8')
  const block = css.match(new RegExp(`\\.terminal-panel\\.theme-${look}, \\.terminal-menu-popup\\.theme-${look} \\{([^}]*)\\}`))
  if (!block) throw new Error(`no token block for ${look}`)
  return Object.fromEntries([...block[1].matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(m => [m[1], m[2].trim()]))
}

describe('terminal palettes', () => {
  for (const look of ['dark', 'light'] as const) {
    const p = PALETTES[look]
    const bg = p.background!

    it(`${look}: body text and every text color read at 4.5:1 or better`, () => {
      const low: string[] = []
      for (const name of ['foreground', ...ANSI_NAMES]) {
        if (NOT_TEXT[look].includes(name)) continue
        const fg = (p as Record<string, string>)[name]
        const r = contrast(fg, bg)
        if (r < 4.5) low.push(`${name} ${fg} ${r.toFixed(2)}`)
      }
      expect(low).toEqual([])
    })

    // The exceptions are what they say: if one starts reading, it is no
    // longer one and should come off the list.
    it(`${look}: the colors named as not text are below 4.5:1`, () => {
      for (const name of NOT_TEXT[look]) {
        expect(contrast((p as Record<string, string>)[name], bg)).toBeLessThan(4.5)
      }
    })

    // The panel around the view is the view's own surface, and its text
    // and secondary text read on it.
    it(`${look}: the panel's surface is the palette's, and its text reads on it`, () => {
      const t = panelTokens(look)
      expect(t['--theme-panel-bg']).toBe(bg)
      expect(t['--theme-app']).toBe(p.foreground)
      for (const name of ['--theme-app', '--theme-muted-text-color', '--theme-link', '--theme-danger']) {
        for (const surface of ['--theme-panel-bg', '--theme-panel-hover', '--theme-hover', '--term-popup-bg']) {
          expect(contrast(t[name], t[surface]), `${name} on ${surface}`).toBeGreaterThanOrEqual(4.5)
        }
      }
    })
  }
})

// xterm's own sheet paints its viewport black, which shows where the rows do
// not fill the height (up to a row at the foot of each pane); the host
// behind it carries the terminal's background instead.
it("lets the host's background show under the rows, not xterm's black", () => {
  const css = readFileSync(path.join(__dirname, '../src/styles.css'), 'utf8')
  expect(css).toMatch(/\.terminal-host \.xterm \.xterm-viewport \{ background-color: transparent; \}/)
})

// The fit takes the padding of xterm's own element off the room for rows,
// not its host's: padding on the host was counted as room, and at some
// heights (the Terminal page's among them) the last row ran past the foot.
it("pads xterm's own element, which the fit counts, not its host", () => {
  const css = readFileSync(path.join(__dirname, '../src/styles.css'), 'utf8')
  const rule = (sel: string) => css.match(new RegExp(`^${sel.replace(/[.*]/g, m => `\\${m}`)} \\{([^}]*)\\}`, 'm'))?.[1] ?? ''
  expect(rule('.terminal-host')).not.toMatch(/padding/)
  expect(rule('.terminal-host .xterm')).toMatch(/padding: 6px/)
})

// The frame round the pane that takes the typing is there to tell it from
// another pane; a lone pane, on the page or in the drawer, has its cursor.
it('frames the active pane only beside another, and in forced colours too', () => {
  const css = readFileSync(path.join(__dirname, '../src/styles.css'), 'utf8')
  const framed = [...css.matchAll(/^([^{}\n]*\.terminal-pane\.active[^{}\n]*)\{([^}]*)\}/gm)]
  expect(framed.length).toBeGreaterThan(0)
  for (const [, sel] of framed) expect(sel).toContain(':not(:only-child)')
  const forced = css.match(/@media \(forced-colors: active\) \{\s*\.terminal-pane\.active:not\(:only-child\)::after \{([^}]*)\}/)?.[1] ?? ''
  expect(forced).toMatch(/outline: 1px solid Highlight/)
})
