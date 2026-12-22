import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// Settings, Assistant, the tools page: a tool's description holding a long
// address, and the platform routes its calls name, ran past the column, and
// the page scrolled sideways at 1280 px (76 px in WebKit, 88 in Chromium);
// below about 900 px the grid's 420 px column did too. No layout here: what
// the rules do was measured in both browsers at 900, 1280 and 1920 px.
describe('the tools page at a narrow width', () => {
  const css = readFileSync('src/styles.css', 'utf8')
  it('breaks a long word in a description or a call line inside the column', () => {
    expect(css).toMatch(/^\.tool-row \.tool-desc \{[^}]*overflow-wrap: anywhere;/m)
    expect(css).toMatch(/^\.tool-calls \{[^}]*overflow-wrap: anywhere;/m)
  })
  it('lets the grid\'s one column be narrower than 420 px', () => {
    expect(css).toMatch(/^\.tools-grid \{[^}]*grid-template-columns: repeat\(auto-fit, minmax\(min\(420px, 100%\), 1fr\)\);/m)
    expect(css).toMatch(/^\.tool-row \{[^}]*grid-template-columns: 20px 170px minmax\(0, 1fr\);/m)
  })
})
