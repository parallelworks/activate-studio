import { useEffect, useRef, type RefObject } from 'react'

/**
 * The edges a person drags to size things, for a finger or a pencil: the
 * sidebar's, the Library tree's, the terminal drawer's and the chat list's,
 * which is the package's. Each edge takes pointer events for itself, as it
 * does for a mouse; here a touch is held back until it says what it is, so
 * all of them do the same with it:
 *  - it moves across the edge: a drag, which the edge gets from where the
 *    finger came down;
 *  - it moves along the edge: nothing, neither a size nor a scroll;
 *  - it does not move: a tap, which goes to what lies under the edge's
 *    target, or twice in a row the edge's double click;
 *  - it is cancelled: the size goes back to what it was.
 * The target and the mark are in styles.css, under data-finger.
 */
export const EDGES = '.sidenav-resize, .library .divider, .terminal-panel-grip, [role="separator"].cursor-col-resize'

/** How far a finger moves before it is a drag, and no longer a tap. */
const SLOP = 6
const TWICE_MS = 400
const TWICE_PX = 30
/** A mouse at rest this long gives the edges back their width for a finger. */
const MOUSE_REST_MS = 1000

/** What takes a tap, so that two taps on it are not the edge's. */
const TAKES = 'a[href], button, input, textarea, select, summary, label, [contenteditable="true"], .tree-row, .xterm, '
  + ['button', 'tab', 'link', 'option', 'switch', 'checkbox', 'radio', 'menuitem', 'treeitem'].map(r => `[role="${r}"]`).join(', ')
const TYPED = 'input, textarea, select, [contenteditable="true"]'

interface Held { edge: HTMLElement; id: number; x: number; y: number; dragging: boolean; moved: boolean }

const edgeOf = (t: EventTarget | null): HTMLElement | null => (t instanceof Element ? t.closest<HTMLElement>(EDGES) : null)
const byFinger = (e: PointerEvent) => e.pointerType === 'touch' || e.pointerType === 'pen'

/** A tap given to what is under the edge; whether that takes taps. */
function tapUnder(edge: HTMLElement, at: PointerEvent): boolean {
  const under = document.elementsFromPoint?.(at.clientX, at.clientY).find(el => !edge.contains(el))
  if (!under) return false
  const takes = under.closest<HTMLElement>(TAKES)
  const typed = takes?.matches('.xterm') ? takes.querySelector<HTMLElement>('textarea') : takes?.closest<HTMLElement>(TYPED)
  typed?.focus({ preventScroll: true })
  under.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, composed: true, detail: 1, clientX: at.clientX, clientY: at.clientY }))
  return !!takes
}

/** Whether the device has a touch screen, with a mouse or keys or without. */
export const hasFinger = (): boolean => typeof matchMedia === 'function' && matchMedia('(any-pointer: coarse)').matches

/**
 * The ref of an edge. Safari selects text and opens its menu from a long
 * touch unless the touch itself is taken, and what takes it may not be
 * passive. Safari asks the page before it scrolls anywhere such a listener
 * lies, so it is on the edges alone, never on the window.
 */
export function takeTouches(edge: HTMLElement | null): (() => void) | undefined {
  if (!edge) return undefined
  const take = (e: TouchEvent) => { if (e.cancelable) e.preventDefault() }
  edge.addEventListener('touchstart', take, { passive: false })
  edge.addEventListener('touchmove', take, { passive: false })
  return () => {
    edge.removeEventListener('touchstart', take)
    edge.removeEventListener('touchmove', take)
  }
}

/** The same for the edge the package draws in a chat list, inside the box
 *  of the returned ref. It comes and goes with the list's way of showing. */
export function useListEdge(shown: string): RefObject<HTMLDivElement | null> {
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => takeTouches(box.current?.querySelector<HTMLElement>('[role="separator"].cursor-col-resize') ?? null), [shown])
  return box
}

export function followEdges(touchDevice: () => boolean): () => void {
  const root = document.documentElement
  let held: Held | null = null
  let last: { edge: HTMLElement; t: number; x: number; y: number } | null = null
  let native = false // the edge's own double click is the mouse's alone
  let rest: ReturnType<typeof setTimeout> | undefined
  const ours = new WeakSet<Event>()

  const mark = () => { root.toggleAttribute('data-finger', hasFinger() || touchDevice()) }
  const give = (h: Held, type: string, x: number, y: number) => {
    const e = new PointerEvent(type, { bubbles: true, cancelable: true, composed: true, pointerId: h.id, pointerType: 'touch', isPrimary: true, button: type === 'pointermove' ? -1 : 0, buttons: type === 'pointerup' ? 0 : 1, clientX: x, clientY: y })
    ours.add(e)
    h.edge.dispatchEvent(e)
  }
  const letGo = () => {
    if (held && !held.edge.isConnected) { root.classList.remove('nav-resizing'); document.body.classList.remove('terminal-resizing') }
    held?.edge.removeAttribute('data-held')
    held = null
  }

  const down = (e: PointerEvent) => {
    if (ours.has(e)) return
    if (!byFinger(e)) { native = true; return }
    noMouse()
    const edge = edgeOf(e.target)
    if (!edge) return
    native = false
    e.stopPropagation()
    e.preventDefault()
    // An edge that went away while it was held (the sidebar folded, another
    // page) may never hear the finger lift.
    if (held?.edge.isConnected) return
    letGo()
    held = { edge, id: e.pointerId, x: e.clientX, y: e.clientY, dragging: false, moved: false }
    edge.setAttribute('data-held', '')
    // Kept when the finger leaves the edge, and over a file's own frame.
    try { edge.setPointerCapture?.(e.pointerId) } catch { /* gone already */ }
  }
  const move = (e: PointerEvent) => {
    if (ours.has(e)) return
    if (e.pointerType === 'mouse') mouse()
    const h = held
    if (!h || e.pointerId !== h.id) return
    e.stopPropagation()
    const flat = h.edge.getAttribute('aria-orientation') === 'horizontal'
    const across = Math.abs(flat ? e.clientY - h.y : e.clientX - h.x)
    const along = Math.abs(flat ? e.clientX - h.x : e.clientY - h.y)
    if (Math.max(across, along) > SLOP) h.moved = true
    if (!h.dragging) {
      if (across <= SLOP || across <= along) return
      h.dragging = true
      give(h, 'pointerdown', h.x, h.y)
    }
    give(h, 'pointermove', e.clientX, e.clientY)
  }
  const up = (e: PointerEvent) => {
    const h = held
    if (ours.has(e) || !h || e.pointerId !== h.id) return
    e.stopPropagation()
    letGo()
    if (h.dragging) { last = null; give(h, 'pointerup', e.clientX, e.clientY); return }
    if (h.moved) { last = null; return }
    if (tapUnder(h.edge, e)) { last = null; return }
    if (last && last.edge === h.edge && e.timeStamp - last.t < TWICE_MS && Math.hypot(e.clientX - last.x, e.clientY - last.y) < TWICE_PX) {
      last = null
      const twice = new MouseEvent('dblclick', { bubbles: true, cancelable: true, detail: 2, clientX: e.clientX, clientY: e.clientY })
      ours.add(twice)
      h.edge.dispatchEvent(twice)
    } else last = { edge: h.edge, t: e.timeStamp, x: e.clientX, y: e.clientY }
  }
  const cancel = (e: PointerEvent) => {
    const h = held
    if (ours.has(e) || !h || e.pointerId !== h.id) return
    e.stopPropagation()
    letGo()
    last = null
    if (!h.dragging) return
    give(h, 'pointermove', h.x, h.y)
    give(h, 'pointerup', h.x, h.y)
  }

  const menu = (e: Event) => { if (!native && edgeOf(e.target)) e.preventDefault() }
  const twice = (e: Event) => { if (!native && !ours.has(e) && edgeOf(e.target)) e.stopPropagation() }

  // Where there is a mouse too it has the edges as narrow as ever: it says
  // where it is before it presses, which a finger does not.
  const noMouse = () => { clearTimeout(rest); root.removeAttribute('data-by-mouse') }
  const mouse = () => {
    if (!root.hasAttribute('data-finger')) return
    if (!root.hasAttribute('data-by-mouse')) root.setAttribute('data-by-mouse', '')
    clearTimeout(rest)
    rest = setTimeout(noMouse, MOUSE_REST_MS)
  }

  mark()
  const stop = new AbortController()
  const on = { capture: true, signal: stop.signal }
  const mq = typeof matchMedia === 'function' ? matchMedia('(any-pointer: coarse)') : null
  mq?.addEventListener?.('change', mark, { signal: stop.signal })
  window.addEventListener('pointerdown', down, on)
  window.addEventListener('pointermove', move, on)
  window.addEventListener('pointerup', up, on)
  window.addEventListener('pointercancel', cancel, on)
  window.addEventListener('contextmenu', menu, on)
  window.addEventListener('dblclick', twice, on)
  return () => { stop.abort(); noMouse(); letGo(); root.removeAttribute('data-finger') }
}
