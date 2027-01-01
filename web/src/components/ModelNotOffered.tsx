import { useEffect, useRef, useState } from 'react'
import { Callout } from '@parallelworks/ui'
import { InfoIcon } from '@parallelworks/ui/icons'
import { useChat, type ChatMessage } from '@parallelworks/ui/ai'
import { modelLabel } from '../statusShare'
import { pikoReply } from '../pwcode/pikoReply'

/** Whether a reply is one the Studio's own assistant gave: not piko's (its
 *  model names piko, or its id is of a piko session's record) and not an
 *  outside harness's (its id's prefix, server-go chat harnessReplyPrefix). */
const studioReply = (m: ChatMessage) =>
  !m.id.startsWith('pwc-') && !m.id.startsWith('pwh-') && !m.id.startsWith('hns-') && !pikoReply(m.model)

/** The model that gave a chat's last reply, where the Studio's own assistant
 *  gave it; null where the last reply is piko's or a harness's, or there is
 *  none. The chat's notes are not replies, nor is one of the Studio's that
 *  names no model. */
export function lastReplyModel(messages: readonly ChatMessage[] | undefined): string | null {
  for (let i = (messages?.length ?? 0) - 1; i >= 0; i--) {
    const m = messages![i]!
    if (m.role !== 'assistant' || m.id.startsWith('note-')) continue
    if (!studioReply(m)) return null
    if (m.model) return m.model
  }
  return null
}

/** Whether the last listing could not be read in full (the server's
 *  partial): it is not a list of what is offered, so it says nothing of a
 *  model it leaves out. */
let listingPartial = false
export function setListingPartial(partial: boolean): void { listingPartial = partial }

/** Whether model is of a session the gateway names as not answering now
 *  (session:<owner>:<name>/<model>): its models drop out of the list for
 *  that while. */
export function ofSessionNotAnswering(model: string, unreachable: readonly unknown[] | undefined): boolean {
  const m = /^session:([^:]+):([^/]+)\//.exec(model)
  if (!m) return false
  return (unreachable ?? []).some(s => {
    const x = s as { owner?: unknown; name?: unknown }
    return x.owner === m[1] && x.name === m[2]
  })
}

/** What a chat says where its box shows another model than the one that
 *  gave its last reply, since that one is not offered now. */
export const notOfferedLine = (was: string, now: string) => `${was} is not offered now. This chat goes on with ${now}.`

/** The same line where the list could not be read in full, or the model's
 *  session is not answering, and the box shows another model: a model the
 *  server knew from before stays listed instead, and no line is said. */
export const notAnsweringLine = (was: string, now: string) => `${was} is not answering now. This chat goes on with ${now}.`

/**
 * One quiet line in a chat whose last reply's model is not offered now (its
 * endpoint's address changed, the model was taken down), where the box
 * shows another model in its place: the chat goes on with that one, and
 * nothing else says so. Where the list could not be read in full, or the
 * model's session is not answering now, the server keeps a model it knew
 * listed, marked as not answering, so the chat keeps it and nothing is
 * said; one it did not know yet (the Studio started while it was down)
 * gets notAnsweringLine. Only for a reply
 * the Studio's own assistant gave,
 * and only in a chat of the viewer's, where it goes on. Not in a chat with
 * no reply yet, and not once the person picks a model in its box while the
 * line is up, or closes it; the next reply, by the model the box shows,
 * takes it away.
 */
export function ModelNotOffered({ conversationId }: { conversationId: string | null }) {
  const { currentConversation, models, hasLoadedModels, selectedProvider, unreachableSessions } = useChat()
  const open = conversationId && currentConversation?.id === conversationId && currentConversation.isOwner !== false ? currentConversation : null
  const was = lastReplyModel(open?.messages)
  const now = selectedProvider ? models.find(m => m.id === selectedProvider) : undefined
  // A list not read in full, or a session not answering, is not a model
  // taken down: said as not answering (quiet).
  const shown = open && was && hasLoadedModels && now && now.id !== was && !models.some(m => m.id === was)
    ? { chat: open.id, was, now, quiet: listingPartial || ofSessionNotAnswering(was, unreachableSessions) }
    : null
  // The box as the line first showed it in this chat: another model in it
  // since, while the line is up, is the person's pick.
  const first = useRef<{ chat: string; now: string } | null>(null)
  const [closed, setClosed] = useState<ReadonlySet<string>>(() => new Set())
  const chat = shown?.chat
  const nowId = shown?.now.id
  useEffect(() => {
    if (!chat || !nowId) return
    if (first.current?.chat !== chat) { first.current = { chat, now: nowId }; return }
    if (first.current.now !== nowId) setClosed(c => new Set(c).add(chat))
  }, [chat, nowId])
  if (!shown || closed.has(shown.chat)) return null
  return (
    <div className="cred-banner" data-testid="model-not-offered">
      <Callout variant="bar" tone="muted" icon={<InfoIcon />} onDismiss={() => setClosed(c => new Set(c).add(shown.chat))}>
        {(shown.quiet ? notAnsweringLine : notOfferedLine)(modelLabel({ id: shown.was }), modelLabel(shown.now))}
      </Callout>
    </div>
  )
}
