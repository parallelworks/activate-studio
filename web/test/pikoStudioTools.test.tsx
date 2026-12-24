import { readFileSync } from 'node:fs'
import { render } from '@testing-library/react'
import { Markdown } from '@parallelworks/ui'
import type { ToolCallPart } from '@parallelworks/ui/ai'
import { describe, expect, it } from 'vitest'
import { CHAT_MARKDOWN } from '../src/chatMarkdown'
import { gufiToolPresentation } from '../src/components/GufiCommands'

const part = (name: string, args: Record<string, unknown>, result = 'No matches.'): ToolCallPart =>
  ({ id: `${name}-1`, type: 'tool-call', name, args: JSON.stringify(args), status: 'ok', result }) as unknown as ToolCallPart

// piko's search row read "Called studio 1 time" where the Studio's own
// read "Searched for pdf": piko's calls of the Studio's tools are named for
// its server (mcp__studio__search_kb), and only show_in_viewer took the
// Studio's words.
describe("piko's calls of the Studio's library tools", () => {
  const calls: [string, Record<string, unknown>, string, string][] = [
    ['search_kb', { query: 'pdf', library: 'all' }, 'Searched for pdf', 'Ran 1 search'],
    ['query_corpus', { canned: 'largest' }, 'Queried the index: largest', 'Ran 1 index query'],
    ['list_kb_dir', { path: 'manuals' }, 'Listed manuals', 'Listed 1 folder'],
    ['read_kb_file', { path: 'manuals/plan.pdf', library: 'papers' }, 'Read manuals/plan.pdf', 'Read 1 file'],
  ]
  for (const [tool, args, label, group] of calls) {
    it(`${tool} reads as the Studio's: "${label}", folded "${group}"`, () => {
      const piko = gufiToolPresentation(part(`mcp__studio__${tool}`, args))
      const studio = gufiToolPresentation(part(tool, args))
      expect(piko?.label).toBe(label)
      expect(piko?.group?.(1)).toBe(group)
      expect(piko?.label).toBe(studio?.label)
      expect(piko?.group?.(3)).toBe(studio?.group?.(3))
    })
  }

  it('reads in the present while it runs', () => {
    const running = { ...part('mcp__studio__search_kb', { query: 'pump' }), status: 'running' } as ToolCallPart
    expect(gufiToolPresentation(running)?.label).toBe('Searching for pump')
  })

  it('reads the same for a Studio reached over a relay', () => {
    expect(gufiToolPresentation(part('mcp__studio-relay__search_kb', { query: 'pdf' }))?.label).toBe('Searched for pdf')
  })

  it("leaves another server's tool of the same name to piko's own row", () => {
    expect(gufiToolPresentation(part('mcp__lab__search_kb', { query: 'pdf' }))).toBeUndefined()
  })
})

/** The selectors of the styles.css rule that bounds and frames a picture
 *  in a chat reply. */
function frameSelectors(): string {
  const css = readFileSync('src/styles.css', 'utf8')
  const rule = css.split('}').find(r => r.includes('max-height: 440px') && r.includes('border-radius: 8px'))
  expect(rule).toBeTruthy()
  return rule!.split('{')[0].replace(/\/\*[\s\S]*?\*\//g, '').trim()
}

// piko drew a page or a picture of a library file at the full width of the
// chat, with no frame, so a few pictures filled several screens: the rule
// that bounds and frames them leaves out everything in piko's pane.
describe("A library file's picture in piko's reply", () => {
  const draw = (pane: string, md: string) => render(
    <div className="chat-canvas"><div className={pane}><Markdown components={CHAT_MARKDOWN}>{md}</Markdown></div></div>,
  )

  it('is bounded and framed as in the Studio\'s own chat', async () => {
    const { findByRole } = draw('pwcode-session', '![page 1](/api/kb/pdf-page?path=manuals%2Fplan.pdf&page=1&library=papers)')
    const img = await findByRole('img', {}, { timeout: 10_000 })
    expect(img.matches(frameSelectors())).toBe(true)
  }, 20_000)

  it("and the Studio's own chat frames it as before", async () => {
    const { findByRole } = draw('chat-pane', '![plan](/api/kb/raw?path=plan.png)')
    expect((await findByRole('img', {}, { timeout: 10_000 })).matches(frameSelectors())).toBe(true)
  }, 20_000)

  it("leaves piko's other pictures to piko", async () => {
    const { findByRole } = draw('pwcode-session', '![chart](https://example.com/chart.png)')
    expect((await findByRole('img', {}, { timeout: 10_000 })).matches(frameSelectors())).toBe(false)
  }, 20_000)
})
