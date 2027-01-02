import { describe, expect, it } from 'vitest'
import { followNotes } from '../src/notesBranch'

const m = (id: string, parentId: string | null) => ({ id, parentId })
const chat = (activeBranchId: string | null, ...messages: { id: string; parentId: string | null }[]) => ({ activeBranchId, messages })

// As conversations.afterNotes, where the server puts the next message.
describe('the branch a chat is read with, and its notes', () => {
  it('ends at the last note added under its end', () => {
    const c = chat('a1', m('u1', null), m('a1', 'u1'), m('note-x-1', 'a1'), m('note-pages-y-2', 'note-x-1'))
    expect(followNotes(c).activeBranchId).toBe('note-pages-y-2')
  })

  it('is left where a reply already follows the notes, or no note follows it', () => {
    const replied = chat('a1', m('u1', null), m('a1', 'u1'), m('note-x-1', 'a1'), m('u2', 'note-x-1'))
    expect(followNotes(replied).activeBranchId).toBe('a1')
    const older = chat('a0', m('u0', null), m('a0', 'u0'), m('u1', 'a0'), m('a1', 'u1'), m('note-x-1', 'a1'))
    expect(followNotes(older).activeBranchId).toBe('a0')
    const none = chat(null, m('u1', null), m('note-x-1', 'u1'))
    expect(followNotes(none).activeBranchId).toBeNull()
  })

  it('passes another version of the message after its end, as the server does', () => {
    const c = chat('a1', m('u1', null), m('a1', 'u1'), m('u2', 'a1'), m('note-x-1', 'a1'))
    expect(followNotes(c).activeBranchId).toBe('note-x-1')
  })
})
