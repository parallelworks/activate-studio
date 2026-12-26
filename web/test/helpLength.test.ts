import { readFileSync } from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'
import { OLD_HELP_PAGES, parseHelp, slugOf } from '../src/views/HelpView'

const HELP = readFileSync(path.resolve(process.cwd(), '../docs/HELP.md'), 'utf8')
const words = (t: string) => t.replace(/<!--[\s\S]*?-->/g, ' ').split(/\s+/).filter(Boolean).length

// AGENTS.md: a page of the guide holds at most 900 words, and a paragraph or
// a list item at most 60, so each page reads on a phone and the assistant
// reads any page in one call.
describe('the length of the guide', () => {
  const { intro, sections } = parseHelp(HELP)
  const pages = [{ title: 'Overview', body: intro }, ...sections]

  it('has no page over 900 words', () => {
    expect(pages.filter(p => words(p.body) > 900).map(p => `${p.title}: ${words(p.body)}`)).toEqual([])
  })

  it('has no paragraph or list item over 60 words', () => {
    const long = pages.flatMap(p => p.body.split(/\n\s*\n/)
      .flatMap(block => block.split(/\n(?=\s*(?:<!--[^>]*-->)?\s*(?:\d+\.|[-*]) )/))
      .filter(item => !item.trimStart().startsWith('#') && words(item) > 60)
      .map(item => `${p.title}: ${words(item)}: ${item.trim().slice(0, 60)}`))
    expect(long).toEqual([])
  })

  it('has no old text waiting for a place', () => {
    expect(HELP).not.toMatch(/Old text still to place/)
  })
})

describe('old addresses of the guide', () => {
  it('each leads to a page there is, and none is a page of its own now', () => {
    const slugs = new Set(parseHelp(HELP).sections.map(s => slugOf(s.title)))
    for (const [old, to] of Object.entries(OLD_HELP_PAGES)) {
      expect(slugs.has(to), `${old} -> ${to}`).toBe(true)
      expect(slugs.has(old), old).toBe(false)
    }
  })
})
