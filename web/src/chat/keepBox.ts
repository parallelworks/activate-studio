// Keeping what a person types while a message box is drawn anew. Two pieces,
// for any composer of the Studio's:
//
// - catchPageKeys: while no box has the keyboard (it fell to the page as the
//   old box went and before the new one takes it), the letters typed reach
//   only the document. They are caught there, to be put in the new box.
// - putInBox: text goes into a box as the browser's own edit when the box has
//   the keyboard, so the composer takes it as typing (and undo has it).

/** Whether the keyboard is on nothing the person chose: the page itself, with no selection. */
export function onThePage(): boolean {
  const a = document.activeElement
  const sel = typeof window.getSelection === 'function' ? window.getSelection() : null
  return (!a || a === document.body || a === document.documentElement) && !(sel && !sel.isCollapsed && sel.toString())
}

export interface PageKeys {
  /** What was typed on the page since the catch began or was last taken. */
  take(): string
  /** Whether the person put the keyboard somewhere of their own meanwhile. */
  readonly moved: boolean
  stop(): void
}

export interface CatchOptions {
  /** Focus there is not the person's choice (the boxes being swapped): it
   *  does not count as moved. */
  ours?: (el: Element) => boolean
}

/** Catches the letters typed while the keyboard is on the page: printable
 *  keys, and Backspace for one of them; none with Ctrl, Meta or Alt, or while
 *  composing, and never Enter (see below). Keys that reach a field are that
 *  field's. Until stop(). */
export function catchPageKeys({ ours }: CatchOptions = {}): PageKeys {
  let typed = ''
  let moved = false
  const key = (e: KeyboardEvent) => {
    if (!onThePage() || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return
    if (e.key.length === 1) typed += e.key
    else if (e.key === 'Backspace') typed = typed.slice(0, -1)
    // Enter is left out on purpose: no box shows the text while the keyboard
    // is on the page, so nothing is sent unseen; the text waits in the box,
    // and the person sends it from there.
  }
  const focus = (e: FocusEvent) => {
    const t = e.target
    if (t instanceof Element && !ours?.(t)) moved = true
  }
  document.addEventListener('keydown', key, true)
  document.addEventListener('focusin', focus, true)
  return {
    take: () => { const t = typed; typed = ''; return t },
    get moved() { return moved },
    stop: () => {
      document.removeEventListener('keydown', key, true)
      document.removeEventListener('focusin', focus, true)
    },
  }
}

/** Puts text at the end of a box's own, the cursor after it: as the
 *  browser's own edit where the box has the keyboard, else (nothing types
 *  there then) by its value and an input event. */
export function putInBox(box: HTMLTextAreaElement | HTMLInputElement, text: string): void {
  if (!text) return
  const end = box.value.length
  box.setSelectionRange(end, end)
  if (document.activeElement === box && typeof document.execCommand === 'function' && document.execCommand('insertText', false, text)) return
  const proto = box instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype
  const next = box.value + text
  Object.getOwnPropertyDescriptor(proto, 'value')?.set?.call(box, next)
  box.dispatchEvent(new Event('input', { bubbles: true }))
  box.setSelectionRange(next.length, next.length)
}
