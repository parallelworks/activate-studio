/** Whether the chat's message box has the focus now: the person was typing
 *  in it. */
export function boxHasFocus(): boolean {
  const now = document.activeElement
  return now instanceof HTMLTextAreaElement && !!now.closest('.chat-canvas')
}

/**
 * The page moved to another chat while the person was typing in the box
 * (a message kept in a new chat, chatGone.ts KEPT_IN_EVENT): the new chat's
 * box takes the focus, so the keys typed next are not lost. Its view is
 * drawn anew, maybe more than once as the chat loads (its piko session's
 * view after the thread's), so for a few seconds a box that went is
 * followed by the one that came. Where the person took the focus elsewhere
 * on the page, it stays there.
 */
export function followBoxFocus(chat: string, tries = 60): void {
  setTimeout(() => {
    const now = document.activeElement
    const free = !now || now === document.body || !now.isConnected
    if (!free && !boxHasFocus()) return
    if (free) {
      const view = [...document.querySelectorAll<HTMLElement>('.pwcode-session')].find(e => e.dataset.conversation === chat)
      const where = view ?? document.querySelector<HTMLElement>('.chat-canvas')
      const box = where?.querySelector<HTMLTextAreaElement>('.chat-composer-dock textarea:not([disabled])')
        ?? [...(where?.querySelectorAll<HTMLTextAreaElement>('textarea:not([disabled])') ?? [])].at(-1)
      box?.focus()
    }
    if (tries > 0) followBoxFocus(chat, tries - 1)
  }, 50)
}
