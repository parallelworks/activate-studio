import { useMemo, useRef } from 'react'
import type { usePwCodeConversation } from '@parallelworks/piko'
import { NoticeBar, wholeReplyText } from '@parallelworks/ui/ai'

type Conversation = ReturnType<typeof usePwCodeConversation>

/** A machine, or the platform between, that does not know the routes the
 *  earlier messages are read by: the chat then shows its end only, as it
 *  did before there were any, and nothing is said of a failure. */
const unknownThere = (e: unknown): boolean => {
  const status = (e as { status?: unknown } | null)?.status
  return status === 404 || status === 405 || status === 501
}

/**
 * The messages before those a session's transcript was read with (its
 * last 200 items), for its SessionView: a page more as the person scrolls
 * up, back to a match as they find, and the start of a reply as they copy
 * it. `notice` is the line that says a page could not be read.
 */
export function useEarlierMessages({ earlier, transcript }: Pick<Conversation, 'earlier' | 'transcript'>, describeError: (e: unknown) => string) {
  const { onReachStart, loadingStart, failed, retry, loadReplyStart, findEarlier } = earlier
  const held = useRef(transcript?.messages)
  held.current = transcript?.messages
  const view = useMemo(() => ({
    onReachStart,
    loadReply: loadReplyStart && (async (id: string) => {
      const messages = await loadReplyStart(id).catch((e: unknown) => {
        if (!unknownThere(e)) throw e
        return held.current ?? []
      })
      return wholeReplyText(messages, id)
    }),
    findEarlier: findEarlier && ((query: string, signal: AbortSignal) => findEarlier(query, signal).catch((e: unknown) => {
      if (!unknownThere(e)) throw e
      return false
    })),
  }), [onReachStart, loadReplyStart, findEarlier])
  const notice = failed && !unknownThere(failed)
    ? <NoticeBar tone="warning" title="Earlier messages could not be read" action="Try again" onAction={retry}>{describeError(failed)}</NoticeBar>
    : null
  return { view, loadingStart, notice }
}
