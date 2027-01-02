import { readFileSync } from 'node:fs'
import { render, screen } from '@testing-library/react'
import { Markdown } from '@parallelworks/ui'
import { describe, expect, it } from 'vitest'
import { mentionSpans, mentionWritten } from '../src/mentionScan'
import { parseMention } from '../src/components/MentionLinks'
import { type MentionLibrary, mentionToken } from '../src/components/MentionPalette'
import { stepFiles } from '../src/citedPaths'
import { ChatMarkdownLink } from '../src/chatLinks'
import { fileReference } from '../src/pwcode/chatHere'
import { buildOpenHash } from '../src/nav'

// The server reads the same table (server-go/internal/chat/mentionscan_test.go),
// so the page and the server take a message's links the same way.
interface Table {
  libraries: MentionLibrary[]
  read: { why: string; text: string; tokens: { raw: string; path: string; lib?: string }[] }[]
  write: { name: string; written: string }[]
  links: { why: string; text: string; path: string; lib?: string; q?: string }[]
}
const table = JSON.parse(readFileSync('../server-go/internal/chat/testdata/mentions.json', 'utf8')) as Table

describe("A message's @ links, as the table reads them", () => {
  for (const c of table.read) {
    it(c.why, () => {
      const spans = mentionSpans(c.text)
      expect(spans.map(s => c.text.slice(s.start, s.end))).toEqual(c.tokens.map(t => t.raw))
      expect(spans.map(s => parseMention(s.body, table.libraries))).toEqual(c.tokens.map(t => ({ path: t.path, ...(t.lib ? { lib: t.lib } : {}) })))
    })
  }
})

describe('A name as the page writes it', () => {
  it('is written as the table says, and reads back whole, sent once or again', () => {
    for (const c of table.write) {
      expect(mentionWritten(c.name), c.name).toBe(c.written)
      const sent = `see @[${c.written}] now`
      expect(mentionSpans(sent).map(s => s.body), c.name).toEqual([c.name])
      // Edit puts the message's text back in the box as it is.
      expect(mentionSpans(`${sent} and @[b.md]`).map(s => s.body), c.name).toEqual([c.name, 'b.md'])
    }
  })

  it("with its library's name, and as a link where no token holds it", () => {
    expect(mentionToken('a [b].txt', 'archive', table.libraries)).toBe('@[Archive:a [b].txt]')
    expect(mentionToken('a]b.txt', 'kb', table.libraries)).toBe('@[a\\]b.txt]')
    expect(fileReference("o'neil's [draft] (v2).txt", 'kb', table.libraries)).toBe("@[o'neil's [draft] (v2).txt]")
    expect(fileReference('two\nlines (1).txt', 'kb', table.libraries)).toBe('[two\nlines (1).txt](#open=file:two%0Alines%20%281%29.txt)')
  })
})

describe('A citation link in a message', () => {
  for (const c of table.links) {
    it(c.why, async () => {
      const found = [...stepFiles([{ id: 'a', role: 'assistant', content: c.text }]).values()].flat()
      expect(found).toEqual([{ path: c.path, lib: c.lib ?? 'kb' }])
      // A link with a query is the one the page writes for it.
      if (c.q) expect(`[x](${buildOpenHash({ kind: 'file', target: c.path, q: c.q, lib: c.lib })})`).toBe(c.text)
      // Markdown ends the link where the reader does, where its parentheses balance.
      if (c.path.split('(').length !== c.path.split(')').length) return
      render(<Markdown components={{ a: ChatMarkdownLink }}>{c.text}</Markdown>)
      const a = await screen.findByRole('link', undefined, { timeout: 10_000 })
      const href = decodeURIComponent(a.getAttribute('href')!.replace(/^#open=file:/, '').replace(/&.*$/, ''))
      expect(href).toBe(c.path)
    }, 20_000)
  }
})
