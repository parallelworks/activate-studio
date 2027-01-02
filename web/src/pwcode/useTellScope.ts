import { useCallback, useEffect, useRef } from 'react'
import { tellChatScope } from './sentScope'
import { rescopeHeld } from './session/heldSends'

/**
 * Tells the open chat of a change of its Scope, where piko or an outside
 * harness answers it: it counts from the chat's next tool call, not its next
 * message (sentScope.ts). A new chat is at work before the page knows what
 * answers it, so a change made by then is told once the page does.
 */
export function useTellScope(conversationId: string | null, told: boolean): () => void {
  const now = useRef({ conversationId, told })
  now.current = { conversationId, told }
  const waits = useRef<string | null>(null)
  const tell = useCallback(() => {
    const { conversationId: id, told: can } = now.current
    waits.current = can ? null : id
    if (!id || !can) return
    rescopeHeld(id)
    tellChatScope(id)
  }, [])
  useEffect(() => {
    // Of a chat left meanwhile, nothing: the Scope is the open chat's now.
    if (waits.current !== conversationId) waits.current = null
    else if (conversationId && told) tell()
  }, [conversationId, told, tell])
  return tell
}
