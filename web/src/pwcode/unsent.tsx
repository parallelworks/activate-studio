import { useSyncExternalStore } from 'react'

/** What ssh said of the last message that did not reach a chat's machine,
 *  by the chat's id, until the next one is sent. */
const said = new Map<string, string>()
const listeners = new Set<() => void>()

export function setUnsent(conversationId: string | null | undefined, detail: string): void {
  if (!conversationId || (said.get(conversationId) ?? '') === detail) return
  if (detail) said.set(conversationId, detail)
  else said.delete(conversationId)
  for (const l of [...listeners]) l()
}

/** Over the thread, folded: the error in the chat says in plain words
 *  that the machine took no connection, and this is what ssh said. */
export function PWCodeUnsentDetail({ conversationId }: { conversationId: string | null }) {
  const detail = useSyncExternalStore(l => { listeners.add(l); return () => { listeners.delete(l) } }, () => said.get(conversationId ?? '') ?? '')
  if (!detail) return null
  return (
    <div className="cred-banner pwcode-notice">
      <details className="pwcode-unsent muted" data-testid="pwcode-unsent-detail">
        <summary>Details of the message that was not sent</summary>
        <code>{detail}</code>
      </details>
    </div>
  )
}
