import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { useRef } from 'react'
import { fireEvent, render, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useNavScroll } from '../src/navScroll'

// The sidebar's pages on a window too short for them: rows 44 high, a list
// that shows `height` of them, and jsdom told where each stands.
const PAGES = ['Library', 'Transfers', 'Search', 'Query', 'Stats', 'History', 'Agents']
function Nav({ view, pages = PAGES }: { view: string; pages?: string[] }) {
  const ref = useRef<HTMLDivElement>(null)
  useNavScroll(ref, view)
  return <div ref={ref} data-testid="list">{pages.map(p => <button key={p} className={`sidenav-item${p === view ? ' active' : ''}`}>{p}</button>)}</div>
}
function layout(height: number) {
  const list = (e: Element) => (e as HTMLElement).dataset.testid === 'list'
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) { return list(this) ? height : 44 })
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function (this: Element) { return list(this) ? PAGES.length * 44 : 44 })
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    if (list(this)) return new DOMRect(0, 0, 200, height)
    const at = PAGES.indexOf(this.textContent ?? '')
    return new DOMRect(0, at * 44 - (this.parentElement?.scrollTop ?? 0), 200, 44)
  })
}
afterEach(() => vi.restoreAllMocks())

describe('the sidebar\'s pages on a short window', () => {
  it('says at which edges the list goes on, and nothing where it fits', () => {
    layout(200)
    const { getByTestId } = render(<Nav view="Library" />)
    const list = getByTestId('list')
    expect(list.dataset.more).toBe('below')
    list.scrollTop = 50; fireEvent.scroll(list)
    expect(list.dataset.more).toBe('above below')
    list.scrollTop = 108; fireEvent.scroll(list)
    expect(list.dataset.more).toBe('above')
    vi.restoreAllMocks()
    layout(PAGES.length * 44)
    list.scrollTop = 0; fireEvent.scroll(list)
    expect(list.dataset.more).toBeUndefined()
  })

  it('brings the open page into view, clear of the fade, however it was opened', () => {
    layout(200)
    const { getByTestId, getByText, rerender } = render(<Nav view="Library" />)
    expect(getByTestId('list').scrollTop).toBeLessThanOrEqual(0)
    rerender(<Nav view="History" />)
    let r = getByText('History').getBoundingClientRect()
    expect(r.bottom).toBeLessThanOrEqual(200 - 44)
    rerender(<Nav view="Transfers" />)
    r = getByText('Transfers').getBoundingClientRect()
    expect(r.top).toBeGreaterThanOrEqual(44)
  })

  it('brings it into view when its row arrives later, with the settings', async () => {
    layout(200)
    const { getByTestId, getByText, rerender } = render(<Nav view="Agents" pages={PAGES.slice(0, 6)} />)
    expect(getByTestId('list').scrollTop).toBe(0)
    rerender(<Nav view="Agents" />)
    await waitFor(() => expect(getByText('Agents').getBoundingClientRect().bottom).toBeLessThanOrEqual(200))
    expect(getByTestId('list').scrollTop).toBeGreaterThan(0)
  })

  it('fades the row at that edge, with a mask, which takes no press', () => {
    const css = readFileSync(resolve(__dirname, '../src/styles.css'), 'utf8')
    const list = '.sidenav > .sidenav-items[data-more'
    const rule = (sel: string) => css.split(sel + ' {')[1]?.split('}')[0]
    expect(rule(`${list}]`)).toMatch(/\smask-image: linear-gradient\(transparent, .*var\(--more-below\)\), transparent\)/)
    expect(rule(`${list}~='below']`)).toContain('--more-below: 40px')
    expect(rule(`${list}~='above']`)).toContain('--more-above: 40px')
  })
})
