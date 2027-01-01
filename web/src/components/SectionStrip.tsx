import { createPortal } from 'react-dom'
import { sectionsSlot, setDrawer, useOneColumn } from '../oneColumn'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FocusEvent, type ReactNode, type RefObject } from 'react'

/** Room left at each edge for the arrow, so a section brought into view is not under it. */
const ARROW = 44

/**
 * The section rail of Settings and the user guide. Beside the page it is a
 * column; up to 860px (styles.css) it is a strip along the
 * top that scrolls sideways with its scrollbar hidden. The strip shows an
 * arrow over each edge it has more sections past, which moves it along, and
 * a section reached with Tab is brought into view clear of the arrows.
 * Without them a strip wider than the window ended mid-word with nothing to
 * say it went on. Each time `active` changes, the section marked `.active`
 * is brought into view the same way, so a page opened from a link or the
 * address shows in the strip.
 *
 * In the one-column layout it is in the column instead, under Back to
 * Studio, while its page is the one shown: a list at every width.
 */
export function SectionStrip({ navRef, active, shown = true, label, children }: { navRef?: RefObject<HTMLElement | null>; active?: string; shown?: boolean; label?: string; children: ReactNode }) {
  const oneColumn = useOneColumn()
  const column = sectionsSlot.useHost()
  const own = useRef<HTMLElement>(null)
  const ref = navRef ?? own
  const [more, setMore] = useState({ before: false, after: false })

  const measure = useCallback(() => {
    const nav = ref.current
    if (!nav) return
    const sideways = nav.scrollWidth > nav.clientWidth + 1
    const before = sideways && nav.scrollLeft > 1
    const after = sideways && nav.scrollLeft + nav.clientWidth < nav.scrollWidth - 1
    setMore(m => (m.before === before && m.after === after ? m : { before, after }))
  }, [ref])

  // After every render (the sections listed arrive with the account and the
  // settings, and a group opens in place) and whenever the strip's width changes.
  useLayoutEffect(measure)
  useEffect(() => {
    const nav = ref.current
    if (!nav || typeof ResizeObserver !== 'function') return
    const watch = new ResizeObserver(measure)
    watch.observe(nav)
    return () => watch.disconnect()
  }, [measure, ref])

  const move = (direction: -1 | 1) => {
    const nav = ref.current
    if (!nav) return
    nav.scrollLeft += direction * Math.max(nav.clientWidth - 2 * ARROW, ARROW)
    measure()
  }

  // Only the strip moves, never the page around it.
  const bring = useCallback((el: Element) => {
    const nav = ref.current
    if (!nav || nav.scrollWidth <= nav.clientWidth + 1) return
    const a = el.getBoundingClientRect(), n = nav.getBoundingClientRect()
    if (a.left < n.left + ARROW) nav.scrollLeft -= n.left + ARROW - a.left
    else if (a.right > n.right - ARROW) nav.scrollLeft += a.right - (n.right - ARROW)
    measure()
  }, [measure, ref])
  const reveal = (event: FocusEvent<HTMLElement>) => bring(event.target as HTMLElement)

  // The section being read, once its group has opened in this render, and
  // again as the groups around it finish opening and closing, which moves it.
  useLayoutEffect(() => {
    if (active === undefined) return
    const nav = ref.current
    const again = () => { const el = nav?.querySelector('.active'); if (el) bring(el) }
    again()
    if (!nav || typeof ResizeObserver !== 'function') return
    const watch = new ResizeObserver(again)
    for (const el of nav.querySelectorAll(':scope > *, :scope > * > *')) watch.observe(el)
    const stop = setTimeout(() => watch.disconnect(), 1000)
    return () => { clearTimeout(stop); watch.disconnect() }
  }, [active, bring, ref])

  if (oneColumn) {
    if (!shown || !column) return null
    return createPortal(
      // A section picked in the drawer closes it; a group only opens.
      <nav className="help-nav" aria-label={label} ref={ref as RefObject<HTMLElement>}
        onClick={e => { const b = (e.target as Element).closest('button'); if (b && !b.hasAttribute('aria-expanded')) setDrawer(false) }}>{children}</nav>,
      column,
    )
  }
  return (
    <div className="section-strip">
      <nav className="help-nav" ref={ref as RefObject<HTMLElement>} onScroll={measure} onFocus={reveal}>{children}</nav>
      {more.before && (
        <button type="button" className="strip-more strip-more-before" tabIndex={-1} aria-label="Show earlier sections" onClick={() => move(-1)}>
          <span className="strip-more-dot"><svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="m10 4-4 4 4 4"/></svg></span>
        </button>
      )}
      {more.after && (
        <button type="button" className="strip-more strip-more-after" tabIndex={-1} aria-label="Show more sections" onClick={() => move(1)}>
          <span className="strip-more-dot"><svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="m6 4 4 4-4 4"/></svg></span>
        </button>
      )}
    </div>
  )
}
