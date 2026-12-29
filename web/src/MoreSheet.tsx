import { type ReactNode, useRef } from 'react'
import { useNavScroll } from './navScroll'

/** What the phone's bar has no room for, over the bar. On a window too short
 *  for it, it scrolls, with the open page's row in view as it opens. */
export function MoreSheet({ view, children }: { view: string; children: ReactNode }) {
  const list = useRef<HTMLDivElement>(null)
  useNavScroll(list, view)
  return (
    <div className="nav-more-sheet card">
      <div ref={list} className="nav-more-list">{children}</div>
    </div>
  )
}
