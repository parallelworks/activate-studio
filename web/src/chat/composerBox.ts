/** The message boxes under root: the composers in the chat package's dock.
 *  The package gives the same class to the "Jump to latest" pill, the
 *  pinned prompt and the box that edits a sent message, for their edge and
 *  shadow, so the class alone also finds those: the pill comes first in a
 *  thread scrolled up, and a line placed beside it lies over the thread. */
export function dockedComposers(root: ParentNode): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>('.chat-composer-dock .chat-composer')]
}
