import { cachedChat, forgetChat } from '../chatRecord'
import { useWatch } from '../live'

/**
 * A pw code chat and its session keep one name. The Studio's server does
 * the keeping (server-go/internal/chat/pwcodenames.go); this has the page
 * read its chats again when a name changed, and when a read of a session
 * moved a chat's last turn.
 */

const said = new Map<string, string>()

const changed = () => window.dispatchEvent(new CustomEvent('ade:chats-changed'))

type NamesRead = { changed?: number; turned?: number }

// turned is how many times the Studio has moved a chat's last turn by a read
// of its session (as it was opened, or as piko's list said it went on
// elsewhere: server-go/internal/chat/pwcodelook.go), as the names last said.
// Before the first answer it is taken as 0: a page reads its chats and opens
// a chat side by side, and a move between the two is in the first answer
// (as is any since the Studio started), so a first answer above 0 reads the
// chats again.
let turned: number | undefined

/** Takes a read of the names: the chats are read again when a name changed,
 *  or when a read of a session moved a chat since the last one. */
function took(d: NamesRead | null | undefined): void {
  const moved = typeof d?.turned === 'number' && d.turned !== (turned ?? 0)
  if (typeof d?.turned === 'number') turned = d.turned
  if (d?.changed || moved) changed()
}

/** The chat's session is called name now: when this page has another title,
 *  the Studio reads the name too, and the chats are read again. */
export function announceName(conversationId: string, name: string): void {
  const before = said.get(conversationId) ?? (cachedChat(conversationId) as { title?: string } | undefined)?.title
  said.set(conversationId, name)
  if (before === name) return
  void readNames().finally(() => { forgetChat(conversationId); changed() })
}

/** Reads what the person's sessions are called now, and their chats again
 *  when one changed or a chat's last turn was moved. */
export async function readNames(): Promise<void> {
  const res = await fetch('/api/chat/pwcode/names', { method: 'POST' }).catch(() => null)
  took(res?.ok ? await res.json().catch(() => null) as NamesRead | null : null)
}

/** Follows the names, which the Notices page shows as well, and the moves of
 *  chats' last turns they count: the Studio reads them again at once on such
 *  a move. */
export function useNames(): void {
  useWatch<NamesRead>('/api/chat/pwcode/names', 30_000, true, took, undefined, true)
}
