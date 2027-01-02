/** A chat's messages as the server stores them: each names the one it
 *  follows. */
interface Linked { id: string; parentId?: string | null }

/**
 * A note the server adds to a chat (a transfer or a reading that ended)
 * follows its last message, but the chat's stored branch still ends at
 * that message: notes do not move it. The page sends its next message
 * after the end of that branch, so the message would be drawn beside the
 * notes, as a version of them, until the chat is read again. The server
 * puts such a message after the last note (conversations.afterNotes), and
 * this ends the branch where the server would put it: at the last of the
 * notes under its end, unless a reply already follows them, where a
 * message sent from there is a version of its own.
 */
export function followNotes<T extends { activeBranchId?: string | null; messages?: Linked[] }>(c: T): T {
  const start = c.activeBranchId
  const messages = c.messages ?? []
  if (!start) return c
  let cur = start
  for (;;) {
    let next = ''
    for (const m of messages) {
      if (m.parentId !== cur) continue
      if (!m.id.startsWith('note-')) {
        if (cur !== start) return c
        continue
      }
      next = m.id
    }
    if (!next) break
    cur = next
  }
  if (cur !== start) c.activeBranchId = cur
  return c
}
