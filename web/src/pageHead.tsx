import type { ReactNode } from 'react'
import { makeSlot } from './slot'

/** The end of the page header (App.tsx), where the page in front puts its
 *  own controls. */
const end = makeSlot()

export function PageHeadSlot() {
  return <div className="page-head-actions" ref={end.ref} />
}

/** Controls for the page header; where there is none, they show in place. */
export function PageHeadActions({ children }: { children: ReactNode }) {
  return <end.Fill fallback={<div className="page-head-actions">{children}</div>}>{children}</end.Fill>
}
