import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const chat = { id: 'c1' as string | null, streaming: false, loaded: [] as string[] }
vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({
    currentConversation: chat.id ? { id: chat.id } : null,
    isStreaming: chat.streaming,
    loadConversation: async (id: string) => { chat.loaded.push(id) },
  }),
}))
// The readings are handed in by the test, as the live socket would.
type W = { path: string; on: (v: unknown) => void; stopped: boolean }
let watched: W[] = []
vi.mock('../src/live', () => ({
  watch: (path: string, _every: number, on: (v: unknown) => void) => {
    const w: W = { path, on, stopped: false }
    watched.push(w)
    return { stop: () => { w.stopped = true }, every: () => {} }
  },
}))

import { PagesNoteWatcher } from '../src/components/PagesNoteWatcher'

const live = () => watched.filter(w => !w.stopped)
const reading = (noted: number) => act(() => { for (const w of live()) w.on({ noted }) })

beforeEach(() => { chat.id = 'c1'; chat.streaming = false; chat.loaded = []; watched = [] })
afterEach(() => cleanup())

describe('the note at the end of a reading of remaining pages', () => {
  it('reads the open chat again when its number of notes changes, not on the first reading', async () => {
    render(<PagesNoteWatcher />)
    expect(live().map(w => w.path)).toEqual(['/api/pages/read?chat=c1'])
    await reading(2)
    await reading(2)
    expect(chat.loaded).toEqual([])
    await reading(3)
    expect(chat.loaded).toEqual(['c1'])
    // A restart starts the number over: one reading more, no harm.
    await reading(0)
    expect(chat.loaded).toEqual(['c1', 'c1'])
  })

  it('does not look while a reply is written, and reads the chat once it is done', async () => {
    const view = render(<PagesNoteWatcher />)
    await reading(1)
    chat.streaming = true
    view.rerender(<PagesNoteWatcher />)
    expect(live()).toEqual([])
    chat.streaming = false
    view.rerender(<PagesNoteWatcher />)
    await reading(2)
    expect(chat.loaded).toEqual(['c1'])
  })

  it('starts over in another chat, and looks at none without one', async () => {
    const view = render(<PagesNoteWatcher />)
    await reading(4)
    chat.id = 'c2'
    view.rerender(<PagesNoteWatcher />)
    expect(live().map(w => w.path)).toEqual(['/api/pages/read?chat=c2'])
    await reading(1)
    expect(chat.loaded).toEqual([])
    chat.id = null
    view.rerender(<PagesNoteWatcher />)
    expect(live()).toEqual([])
  })
})
