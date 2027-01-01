import { render, waitFor } from '@testing-library/react'
import fs from 'node:fs'
import path from 'node:path'
import type { ReactElement } from 'react'
import { describe, expect, it } from 'vitest'
import { Markdown, preloadMarkdown } from '@parallelworks/ui'
import { CHAT_MARKDOWN } from '../src/chatMarkdown'
import { MathMarkdown } from '../src/components/MathMarkdown'
import { TaskMarkdown } from '../src/components/TaskMarkdown'
import { asksTheStudio } from '../src/ownOriginImages'

// An image in Markdown the Studio shows (an answer, a task's text, a file)
// whose address is this Studio's, written out or relative, makes no request
// and reads "[Image blocked: …]", as in v1.235: the browser would ask the
// Studio for it signed in as the person, at an address the text's author chose.
const ADDRESSES = [
  '/api/whoami',
  'api/whoami',
  './x',
  '../x',
  '//host/x',
  '\\\\host\\x',
  `${location.origin}/api/whoami`,
  // Read as the Studio's own on a page of the same scheme.
  `${location.protocol}/api/whoami`,
  '/api/settings/x',
]

/** Each address as Markdown and as raw HTML: <img>, <picture><source>, srcset. */
function shapes(a: string): string[] {
  const md = a.replace(/\\/g, '\\\\')
  return [
    `![blocked one](${md})`,
    `<img src="${a}" alt="blocked one">`,
    `<picture><source srcset="${a}"><img src="https://example.org/pic.png" alt="other site"></picture>`,
    `<img srcset="${a} 2x" alt="by srcset">`,
  ]
}

/** Every address an element on the page would load, and whether it is this
 *  Studio's: relative (no scheme) or of its origin. */
function ownAddresses(root: HTMLElement): string[] {
  const out: string[] = []
  for (const el of root.querySelectorAll('[src], [srcset], [poster]')) {
    const urls = [el.getAttribute('src'), el.getAttribute('poster'),
      ...(el.getAttribute('srcset') ?? '').split(',').map(c => c.trim().split(/\s+/)[0])]
    for (const u of urls) {
      if (!u) continue
      const relative = !/^[a-z][a-z0-9+.-]*:/i.test(u.trim())
      if (relative || new URL(u, location.href).origin === location.origin) out.push(`${el.tagName.toLowerCase()} ${u}`)
    }
  }
  return out
}

const SURFACES: [string, (md: string) => ReactElement][] = [
  ['an answer', md => <Markdown>{md}</Markdown>],
  ['an answer, streaming', md => <Markdown isStreaming>{md}</Markdown>],
  ["an answer, with the chat's images", md => <Markdown components={CHAT_MARKDOWN}>{md}</Markdown>],
  ['a Markdown file', md => <MathMarkdown>{md}</MathMarkdown>],
  ["a Markdown file's tasks", md => <TaskMarkdown text={md} busy={false} onTick={async () => true} />],
]

describe('an image with an address of the Studio itself', () => {
  for (const a of ADDRESSES) {
    for (const [where, draw] of SURFACES) {
      it(`${a} in ${where} makes no request and reads as blocked`, async () => {
        await preloadMarkdown()
        const md = shapes(a).join('\n\n') + '\n\nThe end.'
        const { container } = render(draw(md))
        await waitFor(() => expect(container.textContent).toContain('The end.'))
        expect(ownAddresses(container)).toEqual([])
        expect(container.textContent).toContain('[Image blocked: blocked one]')
        // Another address is not this step's.
        expect(container.querySelector('img[src="https://example.org/pic.png"]')).not.toBeNull()
      })
    }
  }
})

describe('what the Studio itself puts in an answer', () => {
  it("a library file, a page of one and a live viewer still show", async () => {
    await preloadMarkdown()
    const md = [
      '![figure](/api/kb/raw?path=figures%2Fdrag.png)',
      '![page 1](/api/kb/pdf-page?path=manual.pdf&page=1)',
      '![model](/?embed=model&path=parts%2Fbracket.stl)',
      // A file in another library names it.
      '![other](/api/kb/raw?path=plot.png&library=papers)',
      '![other page](/api/kb/pdf-page?path=a.pdf&page=1&library=papers)',
      '![other model](/?embed=model&path=part.stl&lib=papers)',
      'The end.',
    ].join('\n\n')
    const { container } = render(<Markdown components={CHAT_MARKDOWN}>{md}</Markdown>)
    await waitFor(() => expect(container.textContent).toContain('The end.'))
    expect(container.textContent).not.toContain('Image blocked')
    expect(container.querySelector('img[src="/api/kb/raw?path=figures%2Fdrag.png"]')).not.toBeNull()
    expect(container.querySelector('img[src="/api/kb/pdf-page?path=manual.pdf&page=1"]')).not.toBeNull()
    expect(container.querySelector('iframe[src^="/?embed=model&path=parts%2Fbracket.stl"]')).not.toBeNull()
    expect(container.querySelector('img[src="/api/kb/raw?path=plot.png&library=papers"]')).not.toBeNull()
    expect(container.querySelector('img[src="/api/kb/pdf-page?path=a.pdf&page=1&library=papers"]')).not.toBeNull()
    expect(container.querySelector('iframe[src^="/?embed=model&path=part.stl&lib=papers"]')).not.toBeNull()
  })

  it('reads each address as the browser would, without rehype-harden behind it', () => {
    for (const a of ADDRESSES) expect(asksTheStudio(a), a).toBe(true)
    expect(asksTheStudio(`${location.protocol}/api/whoami`)).toBe(true)
    expect(asksTheStudio(`${location.protocol}api/whoami`)).toBe(true)
    expect(asksTheStudio('https://example.org/pic.png')).toBe(false)
  })

  it('a look-alike that leaves those addresses is blocked', async () => {
    await preloadMarkdown()
    const md = [
      '![a](/api/kb/raw/../settings?path=a)',
      '![b](/api/kb/rawx?path=a)',
      '![c](/api/kb/raw)',
      '![d](/x?embed=model)',
      'The end.',
    ].join('\n\n')
    const { container } = render(<Markdown components={CHAT_MARKDOWN}>{md}</Markdown>)
    await waitFor(() => expect(container.textContent).toContain('The end.'))
    expect(ownAddresses(container)).toEqual([])
    for (const alt of ['a', 'b', 'c', 'd']) expect(container.textContent).toContain(`[Image blocked: ${alt}]`)
  })
})

describe("the Studio's own Markdown", () => {
  // Every <Streamdown> the Studio draws itself takes the step that blocks
  // them; the package's Markdown has it from the patch.
  it('every Streamdown in web/src is given the plugins that block them', () => {
    const src = path.resolve(__dirname, '../src')
    const files = fs.readdirSync(src, { recursive: true }).map(String).filter(f => /\.tsx$/.test(f))
    const bare: string[] = []
    for (const f of files) {
      const text = fs.readFileSync(path.join(src, f), 'utf8')
      for (const m of text.matchAll(/<Streamdown\b[^>]*>/g)) {
        if (!/rehypePlugins=/.test(m[0]) && !/\{\.\.\.props\}/.test(m[0])) bare.push(`${f}: ${m[0]}`)
      }
    }
    expect(bare).toEqual([])
  })
})
