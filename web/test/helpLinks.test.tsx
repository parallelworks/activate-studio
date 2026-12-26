import { readFileSync } from 'node:fs'
import path from 'node:path'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SectionStrip } from '../src/components/SectionStrip'
import { AI_HELP_PAGES, HelpView, aiGuideText, parseHelp, slugOf } from '../src/views/HelpView'

const HELP = readFileSync(path.resolve(process.cwd(), '../docs/HELP.md'), 'utf8')
const LINK = /\]\(#view=help:([a-z0-9-]+)\)/g

describe('links between pages of the guide', () => {
  afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

  it('each names a page the guide has, with AI features on and off', () => {
    for (const ai of [true, false]) {
      const { intro, sections } = parseHelp(aiGuideText(HELP, ai))
      const shown = sections.filter(s => ai || !AI_HELP_PAGES.includes(s.title))
      const slugs = new Set(['overview', ...shown.map(s => slugOf(s.title))])
      const links = [intro, ...shown.map(s => s.body)].flatMap(t => [...t.matchAll(LINK)].map(m => m[1]))
      if (ai) expect(links.length).toBeGreaterThan(10)
      expect(links.filter(l => !slugs.has(l)), ai ? 'AI on' : 'AI off').toEqual([])
    }
  })

  it('opens the page named and adds it to the history; Back and Forward show the page of the address', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => String(input) === '/api/help'
      ? new Response('Intro.\n\n# One\n\n## First page\n\nRead [Second page](#view=help:second-page) next.\n\n## Second page\n\nThe second.\n\n## Third page\n\nThe third.\n', { status: 200 })
      : new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })))
    history.replaceState(null, '', `${location.pathname}#view=help:first-page`)
    render(<HelpView />)
    expect(await screen.findByRole('heading', { name: 'First page' })).toBeInTheDocument()
    const before = history.length
    fireEvent.click(screen.getByRole('link', { name: 'Second page' }))
    expect(await screen.findByRole('heading', { name: 'Second page' })).toBeInTheDocument()
    expect(location.hash).toBe('#view=help:second-page')
    expect(history.length).toBe(before + 1)
    // A click in the rail replaces the address.
    fireEvent.click(screen.getByRole('button', { name: /Third page/ }))
    expect(await screen.findByRole('heading', { name: 'Third page' })).toBeInTheDocument()
    expect(history.length).toBe(before + 1)
    act(() => history.back())
    expect(await screen.findByRole('heading', { name: 'First page' })).toBeInTheDocument()
    act(() => history.forward())
    expect(await screen.findByRole('heading', { name: 'Third page' })).toBeInTheDocument()
  })
})

describe('the rail on a phone', () => {
  it('brings the page being read into view along the strip', () => {
    // The strip is 390 pixels wide and 2,000 long; each section is 200 wide, in order.
    const proto = HTMLElement.prototype
    const keep = { sw: Object.getOwnPropertyDescriptor(proto, 'scrollWidth'), cw: Object.getOwnPropertyDescriptor(proto, 'clientWidth'), r: proto.getBoundingClientRect }
    let left = 0
    Object.defineProperty(proto, 'scrollWidth', { configurable: true, get() { return this.classList.contains('help-nav') ? 2000 : 0 } })
    Object.defineProperty(proto, 'clientWidth', { configurable: true, get() { return this.classList.contains('help-nav') ? 390 : 0 } })
    proto.getBoundingClientRect = function (this: HTMLElement) {
      const i = Number(this.dataset.i ?? -1)
      const x = i < 0 ? 0 : i * 200 - left
      return { left: x, right: i < 0 ? 390 : x + 200, top: 0, bottom: 40, width: i < 0 ? 390 : 200, height: 40, x, y: 0, toJSON: () => ({}) } as DOMRect
    }
    try {
      const strip = (active: string) => (
        <SectionStrip active={active}>
          {Array.from({ length: 10 }, (_, i) => <button key={i} data-i={i} className={`p${i}` === active ? 'active' : ''}>p{i}</button>)}
        </SectionStrip>
      )
      const { rerender, container } = render(strip('p0'))
      const nav = container.querySelector<HTMLElement>('.help-nav')!
      Object.defineProperty(nav, 'scrollLeft', { configurable: true, get: () => left, set: v => { left = v } })
      act(() => rerender(strip('p8')))
      // Page 8 runs from 1,600 to 1,800: its right edge is now 44 pixels in from the strip's.
      expect(left).toBe(1800 - (390 - 44))
      act(() => rerender(strip('p1')))
      expect(left).toBe(200 - 44)
    } finally {
      if (keep.sw) Object.defineProperty(proto, 'scrollWidth', keep.sw)
      if (keep.cw) Object.defineProperty(proto, 'clientWidth', keep.cw)
      proto.getBoundingClientRect = keep.r
    }
  })
})
