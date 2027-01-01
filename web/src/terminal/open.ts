import { useSyncExternalStore } from 'react'

/** Whether the terminal's drawer is open, as the panel says (TerminalPanel),
 *  for the buttons that open and close it. */
let open = false
const listeners = new Set<() => void>()
if (typeof window !== 'undefined') {
  window.addEventListener('ade:terminal-open', e => {
    open = Boolean((e as CustomEvent<{ open?: boolean }>).detail?.open)
    for (const l of [...listeners]) l()
  })
}
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }
export const useTerminalOpen = () => useSyncExternalStore(subscribe, () => open, () => false)
export const toggleTerminal = () => window.dispatchEvent(new Event('ade:toggle-terminal'))
