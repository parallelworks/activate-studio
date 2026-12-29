import { useSyncExternalStore, type ReactNode, type Ref } from 'react'
import { createPortal } from 'react-dom'

/** A place in one part of the page that another part fills, which stays
 *  mounted where it is and keeps its state (a portal). */
export function makeSlot() {
  let host: HTMLElement | null = null
  const listeners = new Set<() => void>()
  const ref: Ref<HTMLDivElement> = el => {
    host = el
    for (const l of [...listeners]) l()
  }
  const subscribe = (l: () => void) => {
    listeners.add(l)
    return () => { listeners.delete(l) }
  }
  const useHost = () => useSyncExternalStore(subscribe, () => host, () => null)
  return {
    /** For the element that is the place. */
    ref,
    /** The place while it is on the page, else null. */
    useHost,
    /** Fills it; where there is no place, the fallback shows where this is. */
    Fill({ children, fallback = null }: { children: ReactNode; fallback?: ReactNode }) {
      const at = useHost()
      return at ? createPortal(children, at) : fallback
    },
  }
}
