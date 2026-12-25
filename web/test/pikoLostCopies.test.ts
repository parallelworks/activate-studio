import { describe, expect, it } from 'vitest'
import { keptUnsentTexts, withoutLost } from '../src/pwcode/session/NotSent'

// The session view's own copies of what it sent (ids "own-N") outlive a
// daemon that ended before piko kept them: shown as waiting, and later as a
// message piko never had. The chat keeps each as not sent, with Retry, and
// the view leaves out its copy, one for each kept, and nothing of piko's.
describe('the view leaves out its own copy of a message the chat keeps as not sent', () => {
  const record = [
    { id: 'u1', role: 'user', content: 'alpha one', unsent: true },
    { id: 'st-1', role: 'user', content: 'bravo two', unsent: true },
    { id: 'u3', role: 'user', content: 'sent fine' },
    { id: 'note-1', role: 'user', content: 'a note', unsent: true },
    { id: 'a1', role: 'assistant', content: 'bravo two', unsent: true },
  ]

  it('takes the texts of the person\'s messages kept as not sent', () => {
    expect(keptUnsentTexts(record)).toEqual(['alpha one', 'bravo two'])
    expect(keptUnsentTexts(undefined)).toEqual([])
  })

  it('drops one own copy for each, and keeps piko\'s messages and the rest', () => {
    const shown = [
      { id: 'msg_1', role: 'user', content: 'bravo two' },
      { id: 'own-1', role: 'user', content: 'bravo two' },
      { id: 'own-2', role: 'user', content: 'bravo two' },
      { id: 'own-3', content: 'alpha one' },
      { id: 'own-4', role: 'assistant', content: 'alpha one' },
      { id: 'own-5', role: 'user', content: 'something else' },
    ]
    expect(withoutLost(shown, keptUnsentTexts(record)).map(x => x.id)).toEqual(['msg_1', 'own-2', 'own-4', 'own-5'])
  })

  it('leaves the list as it is with nothing kept', () => {
    const shown = [{ id: 'own-1', role: 'user', content: 'bravo two' }]
    expect(withoutLost(shown, [])).toBe(shown)
  })
})
