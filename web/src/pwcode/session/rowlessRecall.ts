import type { usePwCodeComposer } from '@parallelworks/piko'
import type { SessionViewHandle } from '@parallelworks/ui/ai'
import { type KeyboardEvent, type RefObject, useCallback, useMemo } from 'react'

type Recall = ReturnType<typeof usePwCodeComposer>['recall']

/**
 * The composer's `recall` where what ↑ takes back has no row of its own: a
 * message whose picture still uploads is drawn in the conversation, so the
 * box does not say "Press ↑ to edit queued messages" of it. ↑ in the empty
 * box takes it back all the same, by `onKeyDownCapture` on what holds the
 * composer, since the box itself leaves ↑ alone then.
 */
export function useRowlessRecall(recall: Recall, hasRow: boolean, view: RefObject<SessionViewHandle | null>): { recall: Recall; onKeyDownCapture: (e: KeyboardEvent) => void } {
  const rowless = recall.available && !hasRow
  const shown = useMemo<Recall>(() => (rowless ? { ...recall, available: false } : recall), [recall, rowless])
  const onKeyDownCapture = useCallback((e: KeyboardEvent) => {
    if (!rowless || e.key !== 'ArrowUp' || e.shiftKey || e.altKey || e.metaKey || e.ctrlKey || e.nativeEvent.isComposing) return
    const box = e.target
    if (!(box instanceof HTMLTextAreaElement) || box.value.trim()) return
    e.preventDefault()
    e.stopPropagation()
    void view.current?.recall()
  }, [rowless, view])
  return { recall: shown, onKeyDownCapture }
}
