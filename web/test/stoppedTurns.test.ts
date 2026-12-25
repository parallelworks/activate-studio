import { describe, expect, it } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { awaitsReply, endsStopped, lastTyped, STOPPED_ROW, stoppedTurnsOf, useKeptRecall, useStopSeen, withoutTaken, withStopped } from '../src/pwcode/session/stoppedTurns'

const PIKO = 'piko · inference-server/stand/bed-coder'
const msg = (id: string, role: string, content: string, parentId: string | null, more = {}) => ({ id, role, content, parentId, ...more })
const asked = (id: string, text: string, piko: string, parent: string | null = null, more = {}) => msg(id, 'user', text, parent, { pikoMessage: piko, ...more })
const answer = (id: string, text: string, parent: string, more = {}) => msg(id, 'assistant', text, parent, { model: PIKO, ...more })
const view = (...rows: [string, 'user' | 'assistant', string][]): ChatMessage[] => rows.map(([id, role, content]) => ({ id, role, content }) as ChatMessage)
const ids = (list: readonly ChatMessage[] | undefined) => (list ?? []).map(m => m.id)

describe("the record's turns stopped before piko's first word", () => {
  it("are those whose one reply is piko's \"Stopped.\"", () => {
    const record = [
      asked('u1', 'one', 'm1'), answer('a1', 'One.', 'u1'),
      asked('u2', 'two', 'm2', 'a1'), answer('a2', 'Stopped.', 'u2'),
      // Stopped after words: its reply is the words.
      asked('u3', 'three', 'm3', 'a2'), answer('a3', 'Thr', 'u3'),
      // The Studio assistant's, not piko's.
      asked('u4', 'four', 'm4', 'a3'), msg('a4', 'assistant', 'Stopped.', 'u4', { model: 'bed-coder' }),
      // Kept as not sent, or never piko's.
      asked('u5', 'five', 'm5', 'a4', { unsent: true }), answer('a5', 'Stopped.', 'u5'),
      msg('u6', 'user', 'six', 'a5'), answer('a6', 'Stopped.', 'u6'),
      // piko's turn that did not finish.
      asked('u7', 'seven', 'm7', 'a6'), answer('a7', 'Stopped.', 'u7', { finishReason: 'unfinished' }),
      asked('u8', 'eight', 'm8', 'a7'), answer('a8', 'Stopped.', 'u8'),
    ]
    const turns = stoppedTurnsOf(record)
    expect(turns.map(t => t.message.id)).toEqual(['u2', 'u8'])
    expect(turns[0]).toMatchObject({ message: { text: 'two' }, reply: { id: 'a2' }, own: ['u:m2', 'earlier-u2'] })
    expect(turns[0]!.before).toEqual(['u:m1', 'earlier-u1'])
    expect(turns[1]!.before.slice(0, 2)).toEqual(['u:m7', 'earlier-u7'])
  })

  it('are drawn after the turn of the nearest earlier message the view has, before the next of the person\'s', () => {
    const record = [
      asked('u1', 'one', 'm1'), answer('a1', 'One.', 'u1'),
      asked('u2', 'two', 'm2', 'a1'), answer('a2', 'Stopped.', 'u2'),
      asked('u3', 'two', 'm3', 'a2'), answer('a3', 'Two.', 'u3'),
    ]
    const shown = view(['u:m1', 'user', 'one'], ['x1', 'assistant', 'One.'], ['x2', 'assistant', 'And more.'], ['u:m3', 'user', 'two'], ['x3', 'assistant', 'Two.'])
    const out = withStopped(shown, stoppedTurnsOf(record))
    expect(ids(out)).toEqual(['u:m1', 'x1', 'x2', `${STOPPED_ROW}u2`, `${STOPPED_ROW}a2`, 'u:m3', 'x3'])
    expect(out![3]).toMatchObject({ role: 'user', content: 'two' })
    expect(out![4]).toMatchObject({ role: 'assistant', parts: [{ kind: 'notice', text: 'Stopped.' }] })
  })

  it('are drawn last where nothing later is drawn, and in their order where several follow one turn', () => {
    const record = [
      asked('u1', 'one', 'm1'), answer('a1', 'One.', 'u1'),
      asked('u2', 'two', 'm2', 'a1'), answer('a2', 'Stopped.', 'u2'),
      asked('u3', 'three', 'm3', 'a2'), answer('a3', 'Stopped.', 'u3'),
    ]
    const out = withStopped(view(['u:m1', 'user', 'one'], ['x1', 'assistant', 'One.']), stoppedTurnsOf(record))
    expect(ids(out)).toEqual(['u:m1', 'x1', `${STOPPED_ROW}u2`, `${STOPPED_ROW}a2`, `${STOPPED_ROW}u3`, `${STOPPED_ROW}a3`])
  })

  it("are drawn first where the chat's first message is one, and after a turn drawn from the record", () => {
    const first = [asked('u1', 'one', 'm1'), answer('a1', 'Stopped.', 'u1'), asked('u2', 'two', 'm2', 'a1'), answer('a2', 'Two.', 'u2')]
    expect(ids(withStopped(view(['u:m2', 'user', 'two'], ['x2', 'assistant', 'Two.']), stoppedTurnsOf(first))))
      .toEqual([`${STOPPED_ROW}u1`, `${STOPPED_ROW}a1`, 'u:m2', 'x2'])
    const carried = [msg('u0', 'user', 'zero', null), msg('a0', 'assistant', 'Zero.', 'u0', { model: 'bed-coder' }), asked('u1', 'one', 'm1', 'a0'), answer('a1', 'Stopped.', 'u1')]
    expect(ids(withStopped(view(['earlier-u0', 'user', 'zero'], ['earlier-studio-a0', 'assistant', 'Zero.']), stoppedTurnsOf(carried))))
      .toEqual(['earlier-u0', 'earlier-studio-a0', `${STOPPED_ROW}u1`, `${STOPPED_ROW}a1`])
  })

  it('are left to the view where it has the message after all, and leave the list as it is where none is drawn', () => {
    const record = [asked('u1', 'one', 'm1'), answer('a1', 'One.', 'u1'), asked('u2', 'two', 'm2', 'a1'), answer('a2', 'Stopped.', 'u2')]
    const shown = view(['u:m1', 'user', 'one'], ['x1', 'assistant', 'One.'], ['u:m2', 'user', 'two'], ['x2', 'assistant', ''])
    expect(withStopped(shown, stoppedTurnsOf(record))).toBe(shown)
    expect(withStopped(shown, [])).toBe(shown)
    expect(withStopped(undefined, stoppedTurnsOf(record))).toBeUndefined()
  })
})

describe('a stop seen in the feed', () => {
  it('is a done or an error that says the turn was stopped', () => {
    expect(endsStopped({ type: 'done', interrupted: true })).toBe(true)
    expect(endsStopped({ type: 'error', content: 'stream error: context canceled', interrupted: true })).toBe(true)
    expect(endsStopped({ type: 'error', content: 'stream error: context canceled' })).toBe(true)
    expect(endsStopped({ type: 'done' })).toBe(false)
    expect(endsStopped({ type: 'error', content: 'model refused' })).toBe(false)
  })

  it("notes the view's last message of the person's as typed", () => {
    const carried = 'In this conversation since your last reply:\n\nStudio: hi\n\nThe person\'s new message:\n\nCount them'
    expect(lastTyped(view(['u1', 'user', 'one'], ['a1', 'assistant', 'One.'], ['u2', 'user', carried]))).toBe('Count them')
    expect(lastTyped([])).toBeNull()
  })

  it('lets go of that message only, once, as a take answers: what else waits comes back', () => {
    const taken = [{ text: 'queued words' }, { text: 'Count them', shown: false }, { text: 'Count them', shown: false }]
    expect(withoutTaken(taken, 'Count them')).toEqual([{ text: 'queued words' }, { text: 'Count them', shown: false }])
    // A failed turn's message still drawn where it was sent is not it.
    const failed = [{ text: 'Count them', shown: true }]
    expect(withoutTaken(failed, 'Count them')).toBe(failed)
  })
})

describe("the composer's recall around a stop", () => {
  type Taken = { text: string; shown?: boolean }
  function composer(waiting: Taken[][]) {
    const recall = { available: true, take: async () => waiting.shift() ?? [], placed: undefined }
    const shown = view(['u1', 'user', 'Count them'])
    return renderHook(() => {
      const seen = useStopSeen(() => {}, shown)
      return { onEvent: seen.onEvent, recall: useKeptRecall(recall as never, seen.stopped) }
    })
  }

  it("gives back a message waiting with the stopped one's words as a Stop takes it, and lets go of the stopped one only", async () => {
    // A message queued with the same words comes back as Stop takes back
    // what waits, before the stop is seen; then the stopped one is given back.
    const { result } = composer([[{ text: 'Count them' }], [{ text: 'Count them', shown: false }]])
    expect(await result.current.recall.take()).toEqual([{ text: 'Count them' }])
    act(() => { result.current.onEvent({ type: 'done', interrupted: true } as never) })
    expect(await result.current.recall.take()).toEqual([])
  })

  it('lets go of the stopped one where it comes back with what else waits, and of nothing once the next turn starts', async () => {
    const { result } = composer([[{ text: 'Count them', shown: false }, { text: 'Count them' }], [{ text: 'Count them', shown: false }]])
    act(() => { result.current.onEvent({ type: 'done', interrupted: true } as never) })
    expect(await result.current.recall.take()).toEqual([{ text: 'Count them' }])
    act(() => { result.current.onEvent({ type: 'done', interrupted: true } as never) })
    act(() => { result.current.onEvent({ type: 'turn_start' } as never) })
    expect(await result.current.recall.take()).toEqual([{ text: 'Count them', shown: false }])
  })
})

describe('the record read again after a stop', () => {
  it("is read until its last message of the person's has a reply", () => {
    const m = (id: string, role: 'user' | 'assistant', parentId?: string) => ({ id, role, content: 'x', parentId }) as unknown as ChatMessage
    expect(awaitsReply([m('u1', 'user'), m('a1', 'assistant', 'u1'), m('u2', 'user', 'a1')])).toBe(true)
    expect(awaitsReply([m('u1', 'user'), m('a1', 'assistant', 'u1'), m('u2', 'user', 'a1'), m('a2', 'assistant', 'u2')])).toBe(false)
    expect(awaitsReply([m('u1', 'user'), m('a1', 'assistant', 'u1'), m('note-1', 'user')])).toBe(false)
    expect(awaitsReply(undefined)).toBe(false)
  })
})
