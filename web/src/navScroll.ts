import { type RefObject, useLayoutEffect } from 'react'

/** The height of the fade over a page row (styles.css), so an open page
 *  brought into view is clear of it. */
const FADE = 44

/**
 * The sidebar's page list where the window is too short for it: it scrolls,
 * and data-more says at which edges ("above", "below" or both) it goes on,
 * where styles.css fades the last row in view. The open page's row is
 * brought into view as the page changes, since a link, Ctrl K or the
 * address opens one without a press here.
 */
export function useNavScroll(ref: RefObject<HTMLElement | null>, view: string): void {
  useLayoutEffect(() => {
    const list = ref.current
    if (!list) return
    const mark = () => {
      const above = list.scrollTop > 1
      const below = list.scrollTop + list.clientHeight < list.scrollHeight - 1
      const more = [above && 'above', below && 'below'].filter(Boolean).join(' ')
      if (more) list.dataset.more = more
      else delete list.dataset.more
    }
    mark()
    list.addEventListener('scroll', mark, { passive: true })
    const watch = typeof ResizeObserver === 'function' ? new ResizeObserver(mark) : null
    // Its own height with the window's, and its rows' as a group opens or
    // the pages arrive with the settings.
    const rows = () => { watch?.disconnect(); watch?.observe(list); for (const el of list.children) watch?.observe(el); mark() }
    rows()
    const seen = new MutationObserver(rows)
    seen.observe(list, { childList: true })
    return () => { list.removeEventListener('scroll', mark); watch?.disconnect(); seen.disconnect() }
  }, [ref])

  useLayoutEffect(() => {
    const list = ref.current
    if (!list) return
    // Only the list moves, never the page around it.
    const bring = () => {
      const row = list.querySelector('.active')
      if (!row || list.scrollHeight <= list.clientHeight + 1) return
      const r = row.getBoundingClientRect(), l = list.getBoundingClientRect()
      if (r.top < l.top + FADE) list.scrollTop -= l.top + FADE - r.top
      else if (r.bottom > l.bottom - FADE) list.scrollTop += r.bottom - (l.bottom - FADE)
    }
    bring()
    // Again while the first second's settings and status lines settle, and
    // whenever pages arrive (they come with the settings). A mark or a count
    // added to a row is no page, and moves nothing under the reader.
    const watch = typeof ResizeObserver === 'function' ? new ResizeObserver(bring) : null
    const rows = () => { watch?.disconnect(); watch?.observe(list); for (const el of list.children) watch?.observe(el) }
    let stop = 0
    const settle = () => { rows(); clearTimeout(stop); stop = window.setTimeout(() => watch?.disconnect(), 1000) }
    settle()
    const pages = new MutationObserver(all => {
      if (!all.some(m => [...m.addedNodes].some(n => n instanceof Element && n.matches('.sidenav-item, .sidenav-group')))) return
      bring()
      settle()
    })
    pages.observe(list, { childList: true, subtree: true })
    return () => { clearTimeout(stop); watch?.disconnect(); pages.disconnect() }
  }, [ref, view])
}
