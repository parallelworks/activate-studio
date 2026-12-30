import { act, fireEvent, render, screen } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { useRef, useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { NavResize } from '../src/components/NavResize'
import { TreeResize } from '../src/components/TreeResize'
import { followEdges, useListEdge } from '../src/edgeTouch'

class PointerEventShim extends MouseEvent {
  pointerType: string; pointerId: number
  constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? ''; this.pointerId = init.pointerId ?? 1 }
}

const css = readFileSync(resolve(__dirname, '../src/styles.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
/** The body of the rule whose selector is this one. */
const rule = (selector: string): string => {
  const at = css.indexOf(`\n${selector} {`)
  expect(at, selector).toBeGreaterThan(-1)
  return css.slice(css.indexOf('{', at) + 1, css.indexOf('}', at))
}
const px = (body: string, prop: string) => Number(new RegExp(`(?:^|[;\\s])${prop}:\\s*(-?[\\d.]+)px`).exec(body)?.[1])

let stop = () => {}
const saved = vi.fn()
const puts: unknown[] = []
const under = vi.fn()
let below: Element[] = []

function Page({ folded }: { folded?: boolean }) {
  const rail = useRef<HTMLElement>(null)
  const [width, setWidth] = useState(320)
  return (
    <>
      <nav className="sidenav" />{!folded && <NavResize width={240} />}
      <div className="library">
        <aside ref={rail} data-testid="rail" style={{ width }}><button onClick={under}>materials</button></aside>
        <TreeResize width={width} max={720} rail={() => rail.current} onWidth={w => { saved(w); setWidth(w) }} />
      </div>
    </>
  )
}
const tree = () => screen.getByRole('separator', { name: 'Tree width' })
const nav = () => screen.getByRole('separator', { name: 'Sidebar width' })
const drawn = () => screen.getByTestId('rail').style.width
const send = (el: Element, type: string, x: number, y: number, pointerType = 'touch') =>
  act(() => { el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerType, pointerId: 5, button: 0, clientX: x, clientY: y })) })
const tap = (el: Element, x: number, y: number) => { send(el, 'pointerdown', x, y); send(el, 'pointerup', x, y) }

beforeEach(() => {
  vi.stubGlobal('PointerEvent', PointerEventShim)
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(any-pointer: coarse)', addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (_: string, init?: RequestInit) => { if (init?.body) puts.push(JSON.parse(String(init.body))); return new Response('{"effective":{}}', { headers: { 'Content-Type': 'application/json' } }) }))
  Object.assign(document, { elementsFromPoint: () => below })
  saved.mockReset(); under.mockReset(); puts.length = 0; below = []
  stop = followEdges(() => false)
})
afterEach(() => {
  stop()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(document, 'elementsFromPoint')
})

describe('an edge dragged with a finger', () => {
  it('follows it from where it came down, and saves once, as it is let go', () => {
    render(<Page />)
    send(tree(), 'pointerdown', 310, 400)
    expect(tree()).toHaveAttribute('data-held')
    send(tree(), 'pointermove', 340, 402)
    // The finger is off the edge by now; the edge keeps it.
    send(document.body, 'pointermove', 400, 410)
    expect(drawn()).toBe('410px')
    expect(saved).not.toHaveBeenCalled()
    send(document.body, 'pointerup', 400, 410)
    expect(saved.mock.calls).toEqual([[410]])
    expect(tree()).not.toHaveAttribute('data-held')
    expect(document.documentElement).not.toHaveClass('nav-resizing')
  })

  it('keeps the size it had when the drag is cancelled in the middle', () => {
    render(<Page />)
    send(tree(), 'pointerdown', 320, 400)
    send(tree(), 'pointermove', 420, 400)
    expect(drawn()).toBe('420px')
    send(tree(), 'pointercancel', 0, 0)
    expect(drawn()).toBe('320px')
    expect(saved).not.toHaveBeenCalled()
    send(nav(), 'pointerdown', 240, 400)
    send(nav(), 'pointermove', 300, 400)
    expect(document.documentElement.style.getPropertyValue('--nav-w')).toBe('300px')
    send(nav(), 'pointercancel', 0, 0)
    expect(document.documentElement.style.getPropertyValue('--nav-w')).toBe('240px')
    expect(puts).toEqual([])
    expect(document.documentElement).not.toHaveClass('nav-resizing')
  })

  it('stays as it is while the finger moves along it', () => {
    render(<Page />)
    send(tree(), 'pointerdown', 320, 400)
    for (let k = 1; k <= 10; k++) send(tree(), 'pointermove', 320 + 3 * k, 400 - 20 * k)
    send(tree(), 'pointerup', 350, 200)
    expect(drawn()).toBe('320px')
    expect(saved).not.toHaveBeenCalled()
  })

  it('takes two taps for a double click, and one for nothing', async () => {
    render(<Page />)
    tap(nav(), 240, 700)
    expect(puts).toEqual([])
    tap(nav(), 243, 704)
    await vi.waitFor(() => expect(puts).toEqual([{ navWidth: 240 }]))
  })

  it('gives a tap to what lies under it, twice in a row too', () => {
    render(<Page />)
    below = [nav(), screen.getByRole('button', { name: 'materials' })]
    tap(nav(), 246, 100)
    tap(nav(), 246, 100)
    expect(under).toHaveBeenCalledTimes(2)
    expect(puts).toEqual([])
  })

  it('takes the touch on the edges alone: nothing on the window holds a scroll back', () => {
    stop()
    const wide: string[] = []
    const add = EventTarget.prototype.addEventListener
    const spy = vi.spyOn(EventTarget.prototype, 'addEventListener').mockImplementation(function (this: EventTarget, type, fn, options) {
      if (/^(touch|wheel)/.test(type) && !(this instanceof Element && this.getAttribute('role') === 'separator') && !(typeof options === 'object' && options.passive)) {
        if (this === window || this === document || this === document.body || this === document.documentElement) wide.push(type)
      }
      add.call(this, type, fn, options)
    })
    stop = followEdges(() => false)
    render(<Page />)
    expect(wide).toEqual([])
    spy.mockRestore()
    for (const edge of [tree(), nav()]) for (const type of ['touchStart', 'touchMove'] as const) expect(fireEvent[type](edge)).toBe(false)
  })

  it('works on another edge after the one held went away', () => {
    const { rerender } = render(<Page />)
    send(nav(), 'pointerdown', 240, 400)
    send(nav(), 'pointermove', 280, 400)
    expect(document.documentElement).toHaveClass('nav-resizing')
    rerender(<Page folded />)
    expect(screen.queryByRole('separator', { name: 'Sidebar width' })).toBeNull()
    send(tree(), 'pointerdown', 320, 400)
    expect(document.documentElement).not.toHaveClass('nav-resizing')
    send(tree(), 'pointermove', 380, 400)
    send(tree(), 'pointerup', 380, 400)
    expect(saved.mock.calls).toEqual([[380]])
  })

  it('takes the touch on the chat list\'s edge, which the package draws, as it comes and goes', () => {
    function List({ collapsed }: { collapsed: boolean }) {
      const box = useListEdge(String(collapsed))
      return <div ref={box}>{!collapsed && <div role="separator" aria-label="Chats width" className="cursor-col-resize" />}</div>
    }
    const { rerender } = render(<List collapsed={false} />)
    const edge = () => screen.getByRole('separator', { name: 'Chats width' })
    expect(fireEvent.touchStart(edge())).toBe(false)
    rerender(<List collapsed />)
    rerender(<List collapsed={false} />)
    expect(fireEvent.touchStart(edge())).toBe(false)
  })

  it('selects no text and opens no menu on a long touch', () => {
    render(<Page />)
    send(tree(), 'pointerdown', 320, 400)
    expect(fireEvent.touchStart(tree())).toBe(false)
    expect(fireEvent.contextMenu(tree())).toBe(false)
    send(tree(), 'pointerup', 320, 400)
    expect(fireEvent.touchStart(screen.getByRole('button', { name: 'materials' }))).toBe(true)
  })

  it('leaves the mouse the edge as it was, narrow while the mouse moves', () => {
    vi.useFakeTimers()
    render(<Page />)
    const root = document.documentElement
    expect(root).toHaveAttribute('data-finger')
    send(document.body, 'pointermove', 100, 100, 'mouse')
    expect(root).toHaveAttribute('data-by-mouse')
    send(tree(), 'pointerdown', 320, 400, 'mouse')
    send(tree(), 'pointermove', 323, 400, 'mouse')
    expect(drawn()).toBe('323px')
    send(tree(), 'pointerup', 323, 400, 'mouse')
    vi.advanceTimersByTime(1500)
    expect(root).not.toHaveAttribute('data-by-mouse')
  })
})

// jsdom lays nothing out, so the sizes are read from the stylesheet.
describe('the target of an edge on a touch screen', () => {
  const ALL = ".sidenav-resize, .library .divider, .terminal-panel-grip, [role='separator'].cursor-col-resize"
  const SIDE = ".sidenav-resize, .library .divider, [role='separator'].cursor-col-resize"

  it('is the edge\'s alone, whatever the finger does', () => {
    const body = rule(`:root[data-finger] :is(${ALL})`)
    expect(body).toMatch(/touch-action: none/)
    expect(body).toMatch(/-webkit-touch-callout: none/)
    expect(body).toMatch(/-webkit-user-select: none/)
  })

  it('is 24 pixels along the edge, 12 on each side of the line, and 44 by 44 at the mark', () => {
    const side = rule(`:root[data-finger]:not([data-by-mouse]) :is(${SIDE})::before`)
    expect(px(side, 'width')).toBe(44)
    expect(px(side, 'right')).toBe(-32)
    expect(rule(':root[data-finger]')).toContain('polygon(0 0, 24px 0, 24px calc(50% - 22px), 44px calc(50% - 22px), 44px calc(50% + 22px), 24px calc(50% + 22px), 24px 100%, 0 100%)')
    const drawer = rule(':root[data-finger]:not([data-by-mouse]) .terminal-panel-grip::before')
    expect(px(drawer, 'height')).toBe(44)
    expect(drawer).toContain('polygon(0 20px, calc(50% - 22px) 20px, calc(50% - 22px) 0, calc(50% + 22px) 0, calc(50% + 22px) 20px, 100% 20px, 100% 100%, 0 100%)')
  })

  it('has a mark that always shows, and grows while it is held', () => {
    const mark = rule(`:root[data-finger] :is(${SIDE})::after`), held = rule(`:root[data-finger] :is(${SIDE})[data-held]::after`)
    expect(mark).toMatch(/opacity: 1/)
    expect(px(mark, 'height')).toBeGreaterThanOrEqual(48)
    expect(px(held, 'height')).toBeGreaterThan(px(mark, 'height'))
    expect(rule(':root[data-finger] .terminal-panel-grip::after')).toMatch(/opacity: 1/)
  })

  it('is the line itself for a mouse too: the chat list does not cut off half of its edge', () => {
    expect(rule("aside:has(> [role='separator'].cursor-col-resize)")).toMatch(/overflow: visible/)
  })
})
