import { useEffect } from 'react'
import { useChat } from '@parallelworks/ui/ai'
import { answersNow, useEngine } from '../chatEngine'
import { useNewChatModel } from '../pwcode/useNewChatModel'
import { modelLabel, share } from '../statusShare'
import { shortModel, useSession } from './PWCodeEngine'

/**
 * Tells the status panel which model the open chat runs on, the one place
 * that does. A chat the Studio or an outside harness answers runs on the
 * composer's pick, which is the package's default until the viewer picks
 * one. One pw code answers runs on its session's model, as the chat bar
 * names it, or before it has a session on the one its composer shows. With
 * the chat page off screen no chat is open, and it is the composer's pick.
 *
 * `known` is whether the chat's record has been read and `sessionShown`
 * whether its pw code session is drawn (useChatLink).
 */
export function ModelShare({ conversationId, onScreen, known, sessionShown }: {
  conversationId: string | null; onScreen: boolean; known: boolean; sessionShown: boolean
}) {
  const { selectedProvider, models } = useChat()
  const engine = useEngine(conversationId)
  const session = useSession(conversationId)
  const next = useNewChatModel(conversationId).model
  const m = models.find(x => x.id === selectedProvider)

  const pwcode = onScreen && (sessionShown || answersNow(engine) === 'pwcode')
  // Until what answers the chat is known, and for pw code its session, the
  // panel keeps what it shows: no other chat's model in between.
  const waiting = onScreen && (pwcode ? !known && !session.model : !engine.current && engine.info === undefined)
  const id = session.model ?? (session.session ? '' : next)
  const model = pwcode ? (id ? shortModel(id) : "pw code's own model") : m ? modelLabel(m) : selectedProvider ? modelLabel({ id: selectedProvider }) : null
  const modelProvider = pwcode ? 'pw code' : m?.provider ?? null
  const modelTitle = pwcode ? [id, session.modelNote].filter(Boolean).join('\n') || null : null
  const modelSub = pwcode && !id ? 'or the one Settings names' : null
  useEffect(() => {
    if (!waiting) share({ model, modelProvider, modelTitle, modelSub })
  }, [waiting, model, modelProvider, modelTitle, modelSub])
  return null
}
