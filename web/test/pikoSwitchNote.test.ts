import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { SWITCH_NOTE, withEarlier, withoutCarried } from '../src/pwcode/carried'

// Install and use gives the open chat to piko, and a chat with messages
// gets a line saying who answers from here on: piko's view of the chat
// draws it with the turns before, where other notes are left out.
describe("The line Install and use's Done adds", () => {
  it('is drawn in the session view among the turns before piko joined; other notes are not', () => {
    const record: ChatMessage[] = [
      { id: 'u1', role: 'user', content: 'what is in my library?' },
      { id: 'a1', role: 'assistant', content: 'notes.txt', model: 'stand/coder' } as ChatMessage,
      { id: 'note-engine-1', role: 'assistant', content: 'A fallback note.' },
      { id: `${SWITCH_NOTE}x1`, role: 'assistant', content: 'piko answers this chat from here on, with your endpoint lab.example.org. [About switching](#view=help:chat?note=engine)' },
      { id: 'u2', role: 'user', content: 'Draft I am still typing' },
      { id: 'pwc-2', role: 'assistant', content: 'Done.', model: 'piko · coder' } as ChatMessage,
    ]
    const session: ChatMessage[] = [
      { id: 's1', role: 'user', content: "Earlier in this conversation, before you joined it:\n\nThe person: what is in my library?\n\nThe Studio: notes.txt\n\nThe person's new message:\n\nDraft I am still typing" },
      { id: 's2', role: 'assistant', content: 'Done.' },
    ]
    expect(withoutCarried(withEarlier(session, record)).map(m => m.id)).toEqual(['earlier-u1', 'earlier-studio-a1', `earlier-studio-${SWITCH_NOTE}x1`, 's1', 's2'])
  })
})
