/**
 * A chat's turn kept on the Studio: the person's message is in the chat's
 * record now, so its last turn moved. The chat list reads itself again on
 * it (components/ChatList.tsx), as the page marks a chat working before
 * the server has kept the message that started the turn.
 */
export const CHAT_TURN_EVENT = 'studio:chat-turn'

export function chatTurned(conversationId: string): void {
  window.dispatchEvent(new CustomEvent(CHAT_TURN_EVENT, { detail: conversationId }))
}
