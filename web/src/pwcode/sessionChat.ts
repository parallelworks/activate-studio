/**
 * The chat each piko session a chat's view shows is for, by machine and
 * session. The page names it on each request to the session (api.ts), so
 * the Studio holds a request for a chat no longer there to the chat
 * stream's rule before anything reaches piko (server-go
 * chat/pwcodegonechat.go). A session no chat's view shows here (the Code
 * page's own pane) is named with none, and goes on as before.
 */
const chats = new Map<string, string>()
const key = (machine: string, session: string) => `${machine}/${session}`

/** The chat's view shows the session; returns the way to stop. */
export function showSessionOf(chat: string, machine: string, session: string): () => void {
  const k = key(machine, session)
  chats.set(k, chat)
  return () => { if (chats.get(k) === chat) chats.delete(k) }
}

/** The chat a session is shown for, if a chat's view shows it. */
export function chatOfSession(machine: string, session: string): string | undefined {
  return chats.get(key(machine, session))
}
