import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const URL = 'https://storage.example.com/a/very-long-name.vtu?sig=0123456789abcdef'
// The package's splitter of a person's message, as the repository patches it.
const path = '../node_modules/@parallelworks/ui/dist/ai/core/links.js'
const { splitLinks } = (await import(/* @vite-ignore */ path)) as { splitLinks: (text: string) => (string | { url: string })[] }
const addresses = (text: string) => splitLinks(text).filter(x => typeof x !== 'string').map(x => x.url)

describe('a long address in a chat', () => {
  it('opens whole from a person\'s message, however it is written there', () => {
    expect(addresses(`See ${URL}, then \`${URL}\`.`)).toEqual([URL, URL])
    expect(addresses(`[${URL}](${URL}) and [the file](${URL})`)).toEqual([URL, URL, URL])
    expect(addresses('https://example.com/a_(b)?x[]=1')).toEqual(['https://example.com/a_(b)?x[]=1'])
    expect(splitLinks(`\`${URL}\``).map(x => (typeof x === 'string' ? x : x.url)).join('')).toBe(`\`${URL}\``)
  })

  // No layout here: what the rules do was measured in browsers.
  it('breaks inside its message and inside a card that asks for an answer', () => {
    const css = readFileSync('src/styles.css', 'utf8')
    expect(css).toMatch(/^\.chat-thread \{ overflow-wrap: break-word; \}$/m)
    expect(css).toMatch(/^\[data-testid='approval-part'\], \.tool-approval \{ overflow-wrap: anywhere; \}$/m)
  })
})
