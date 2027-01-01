import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { typedPart, withEarlier } from '../src/pwcode/carried'

const TOLD = '\n\nFrom ACTIVATE Studio, for this session (the person did not type this):\n\n'
const ONE = 'The user has scoped this conversation to one library: Site reports. search_kb and query_corpus search it, and only it: "all" means it.'
const LABELS = 'The person has scoped this conversation to material labeled: finance. search_kb is restricted to those labels.'
const CARRIED = "Earlier in this conversation, before you joined it:\n\nUser: hello\n\nThe person's new message:\n\n"

// A new chat's first message has the Scope after what the person typed,
// behind the Studio's head, and a chat made before had it first: the chat
// shows only what they typed, either way.
describe("A piko chat's first message", () => {
  it('shows what the person typed, with the Scope after it', () => {
    expect(typedPart('Find the survey.' + TOLD + ONE)).toBe('Find the survey.')
  })

  it("leaves out the opening a chat made before had, in each of its forms", () => {
    for (const opening of [ONE, LABELS, LABELS + '\n\n' + ONE, "the person's default libraries."]) {
      expect(typedPart("Scope from the Studio's chat bar: " + opening + '\n\nFind the survey.')).toBe('Find the survey.')
    }
    // With the chat's earlier turns after it, and a paragraph of their own.
    expect(typedPart("Scope from the Studio's chat bar: " + ONE + '\n\n' + CARRIED + 'Find it.\n\nThe older one too.')).toBe('Find it.\n\nThe older one too.')
    // Words like it that the person typed, not first, stay.
    expect(typedPart("Is this the Scope from the Studio's chat bar: " + ONE)).toBe("Is this the Scope from the Studio's chat bar: " + ONE)
  })

  it('keeps a message that begins as the opening did but is what the person typed', () => {
    for (const typed of ["Scope from the Studio's chat bar: what is this line?", "Scope from the Studio's chat bar: " + ONE]) {
      expect(typedPart(typed)).toBe(typed)
    }
  })

  it("leaves out only the Studio's own words, at the end: a quote of the head the person typed stays", () => {
    const END = '\n\n(End of what ACTIVATE Studio added for this session. 0123456789abcdef)'
    const quoted = 'What does' + TOLD + 'mean in the logs?'
    expect(typedPart(quoted)).toBe(quoted)
    expect(typedPart('Find it.' + TOLD + ONE + END)).toBe('Find it.')
    expect(typedPart(quoted + TOLD + ONE + END)).toBe(quoted)
    expect(typedPart(quoted + TOLD + ONE)).toBe(quoted)
    expect(typedPart('Find it.' + TOLD + ONE + END + ' More.')).toBe('Find it.' + TOLD + ONE + END + ' More.')
    expect(typedPart('Find it.' + TOLD + 'The library is closed today.')).toBe('Find it.' + TOLD + 'The library is closed today.')
  })

  it("is matched to the chat's record, so the earlier turns are drawn above it", () => {
    const record: ChatMessage[] = [
      { id: 'u1', role: 'user', content: 'hello' },
      { id: 'a1', role: 'assistant', content: 'Hi.' },
      { id: 'u2', role: 'user', content: 'Find it.' },
    ]
    const messages: ChatMessage[] = [{ id: 'pwc-1', role: 'user', content: "Scope from the Studio's chat bar: " + ONE + '\n\n' + CARRIED + 'Find it.' }]
    expect(withEarlier(messages, record).map(m => m.id)).toEqual(['earlier-u1', 'earlier-studio-a1', 'pwc-1'])
  })
})
