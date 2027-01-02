import { useEffect, useRef } from 'react'
import { useChat } from '@parallelworks/ui/ai'
import { watch } from '../live'

/** How often the open chat's number of notes is read. */
export const PAGES_NOTED_MS = 10_000

/**
 * An ask to read the remaining pages of a file ends with a note the server
 * adds to the chat it came from. The server counts the notes it wrote in a
 * chat for this person, once each is stored (GET /api/pages/read?chat=), so
 * this reads the open conversation again when that number changes, and the
 * note shows without a reload. As TransferNoteWatcher, it looks only while
 * no reply is streaming, so a reply being written is left alone.
 */
export function PagesNoteWatcher() {
  const { currentConversation, isStreaming, loadConversation } = useChat()
  const id = currentConversation?.id ?? null
  const seen = useRef<{ conversation: string | null; noted: number | null }>({ conversation: null, noted: null })

  useEffect(() => {
    if (!id || isStreaming) return
    if (seen.current.conversation !== id) seen.current = { conversation: id, noted: null }
    const w = watch<{ noted?: number }>(`/api/pages/read?chat=${encodeURIComponent(id)}`, PAGES_NOTED_MS, ({ noted }) => {
      const before = seen.current.noted
      seen.current.noted = noted ?? 0
      if (before !== null && seen.current.noted !== before) void loadConversation(id)
    })
    return () => w.stop()
  }, [id, isStreaming, loadConversation])

  return null
}
