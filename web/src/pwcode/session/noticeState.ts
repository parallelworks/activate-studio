import { useEffect, useRef } from 'react'
import { chatTurned } from '../../chatTurn'
import { refreshNotices, setReplying } from '../../notices'

/** How long after a turn ends the Studio has stored its reply. */
const STORED_MS = 1500

/** How many messages of the person's a session's transcript holds, from
 *  the page or typed into piko elsewhere; undefined before it is read. */
export function personsMessages(messages: readonly { role?: string }[] | undefined): number | undefined {
  return messages?.reduce((n, m) => (m.role === 'user' ? n + 1 : n), 0)
}

/** Tells the notices when the session's turn starts or ends, and when it
 *  asks or is answered, rather than leaving them to their next read. A
 *  chat that starts or stops working has the list of chats read again,
 *  which moves it by its last turn.
 *
 *  A turn the page never saw running (begun and ended between two of its
 *  draws, as a short one typed into piko in a terminal is) changes no such
 *  state, so a new message of the person's in the transcript (`said`
 *  grown, the turn not running then or before) has the list read again
 *  itself: the server moved the chat's last turn as the message passed on
 *  its way to the page. Each happens once per turn, and nothing is read
 *  on a timer. */
export function useNoticeState(conversationId: string | undefined, running: boolean, waiting: number, said?: number) {
  const was = useRef({ running, waiting })
  useEffect(() => {
    if (conversationId) setReplying(conversationId, running && waiting === 0)
    const ended = was.current.running && !running
    if (ended || was.current.waiting !== waiting) refreshNotices({ after: ended ? STORED_MS : undefined })
    was.current = { running, waiting }
  }, [conversationId, running, waiting])
  useEffect(() => () => { if (conversationId) setReplying(conversationId, false) }, [conversationId])

  const seen = useRef<{ chat?: string; said?: number; running: boolean }>({ running })
  useEffect(() => {
    const before = seen.current
    seen.current = { chat: conversationId, said, running }
    // The first read of a chat's transcript is no turn.
    if (!conversationId || said === undefined || before.chat !== conversationId || before.said === undefined) return
    if (said > before.said && !running && !before.running) chatTurned(conversationId)
  }, [conversationId, said, running])
}
