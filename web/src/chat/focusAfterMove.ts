/** Whether the chat's message box has the focus now: the person was typing
 *  in it. */
export function boxHasFocus(): boolean {
  const now = document.activeElement
  return now instanceof HTMLTextAreaElement && !!now.closest('.chat-canvas')
}

/** Drawn on the page: under nothing hidden. A page keeps the piko views
 *  it showed last drawn but hidden (ChatView's kept sessions, under React's
 *  Activity), and a hidden box does not take the focus. */
function shown(e: HTMLElement): boolean {
  for (let x: HTMLElement | null = e; x; x = x.parentElement) {
    if (x.hidden || getComputedStyle(x).display === 'none') return false
  }
  return true
}

/** The boxes under root that are drawn and take words. */
const open = (root: HTMLElement | null | undefined, selector: string) =>
  [...(root?.querySelectorAll<HTMLTextAreaElement>(selector) ?? [])].filter(shown)

/** Where the keys go nowhere: the page's body, a box gone, hidden or
 *  disabled (a browser leaves the focus on it a moment, and drops the
 *  keys). */
function loose(e: Element | null): boolean {
  if (!e || e === document.body || !e.isConnected) return true
  return e instanceof HTMLTextAreaElement && !!e.closest('.chat-canvas') && (e.disabled || !shown(e))
}

/** The chat's box that takes words now: its piko view's where that is
 *  shown, else its thread's. The view left behind is still drawn, hidden,
 *  and is passed over. */
function boxOf(chat: string): HTMLTextAreaElement | undefined {
  const view = [...document.querySelectorAll<HTMLElement>('.pwcode-session')].find(e => e.dataset.conversation === chat && shown(e))
  const where = view ?? document.querySelector<HTMLElement>('.chat-canvas')
  return open(where, '.chat-composer-dock textarea:not([disabled])')[0] ?? open(where, 'textarea:not([disabled])').at(-1)
}

/** The focus in the box, the caret after its words (words carried there
 *  from the box left, carryKept.ts), and the keys held meanwhile typed
 *  there. */
function focusAtEnd(box: HTMLTextAreaElement, held: string): void {
  box.focus()
  const end = box.value.length
  box.setSelectionRange(end, end)
  if (!held) return
  // As typed, so the composer reads them as its own; where the browser
  // types none, set as React's input reads a change.
  const before = box.value
  if (typeof document.execCommand === 'function') document.execCommand('insertText', false, held)
  if (box.value !== before) return
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(box, before + held)
  box.dispatchEvent(new Event('input', { bubbles: true }))
}

/**
 * The page moved to another chat while the person was typing in the box
 * (a message kept in a new chat, chatGone.ts KEPT_IN_EVENT), or reads the
 * chat again, its box disabled meanwhile: the chat's box takes the focus
 * again, so the keys typed next are not lost. Its view is drawn anew,
 * maybe more than once as the chat loads (its piko session's view after
 * the thread's), so for a few seconds a box that went is followed by the
 * one that came. A key typed while no box takes it is held, and typed in
 * the box once there is one. Where the person took the focus elsewhere on
 * the page, it stays there, and a press outside a box ends it: one on the
 * page's text leaves the focus on the body, and some browsers give a link
 * or a button none, so the focus alone does not say so.
 */
export function followBoxFocus(chat: string, tries = 60): void {
  stopFollowing()
  let held = ''
  const onKey = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.isComposing || e.ctrlKey || e.metaKey || e.altKey || !loose(document.activeElement)) return
    const box = boxOf(chat)
    // The key's own character goes to the box focused as it is pressed.
    if (box) { focusAtEnd(box, held); held = ''; return }
    if (e.key.length === 1) { held += e.key; e.preventDefault() }
  }
  const onPress = (e: Event) => { if (!(e.target instanceof HTMLTextAreaElement)) stop() }
  window.addEventListener('keydown', onKey, true)
  window.addEventListener('pointerdown', onPress, true)
  let timer: ReturnType<typeof setTimeout>
  const stop = () => {
    clearTimeout(timer)
    window.removeEventListener('keydown', onKey, true)
    window.removeEventListener('pointerdown', onPress, true)
    if (stopFollowing === stop) stopFollowing = () => {}
  }
  const step = (left: number) => { timer = setTimeout(() => {
    const now = document.activeElement
    if (!loose(now) && !boxHasFocus()) left = 0
    else if (loose(now)) {
      const box = boxOf(chat)
      if (box) { focusAtEnd(box, held); held = '' }
    }
    if (left > 0) step(left - 1)
    else stop()
  }, 50) }
  stopFollowing = stop
  step(tries)
}

/** Ends the follow under way: one at a time, the last chat's. */
export let stopFollowing: () => void = () => {}
