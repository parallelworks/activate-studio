import { beforeEach, describe, expect, it } from 'vitest'
import { claimLostCopies, forgetLostCopies, withoutClaimed, type Unsent } from '../src/pwcode/session/NotSent'

// The session view's own copies of what it sent (ids "own-N") outlive a
// daemon that ended before piko kept them: shown as waiting, and later as a
// message piko never had. The chat's Not sent card claims, the first time
// the page sees it, at most one copy of its words there at that moment;
// only claimed copies are left out.
describe('a Not sent card claims the view\'s own copy that is there when the card is first seen', () => {
  beforeEach(() => forgetLostCopies())
  const card = (id: string, text: string): Unsent => ({ id, text, files: [] })

  it('claims one copy for each card, of the person\'s, and leaves piko\'s messages and the rest', () => {
    const queued = [{ id: 'own-1', role: 'user', content: 'bravo two' }, { id: 'own-2', role: 'user', content: 'bravo two' }]
    const messages = [
      { id: 'msg_1', role: 'user', content: 'alpha one' },
      { id: 'own-3', content: 'alpha one' },
      { id: 'own-4', role: 'assistant', content: 'alpha one' },
      { id: 'own-5', role: 'user', content: 'something else' },
    ]
    const claimed = claimLostCopies('c1', [card('u1', 'alpha one'), card('st-1', 'bravo two')], queued, messages)
    expect(withoutClaimed(queued, claimed).map(x => x.id)).toEqual(['own-2'])
    expect(withoutClaimed(messages, claimed).map(x => x.id)).toEqual(['msg_1', 'own-4', 'own-5'])
  })

  it('claims nothing, for good, where no copy is there when the card is first seen', () => {
    expect(claimLostCopies('c1', [card('f1', 'continue')], []).size).toBe(0)
    // Its Retry, or the words typed anew: a copy of this page's, shown.
    const later = [{ id: 'own-9', role: 'user', content: 'continue' }]
    const claimed = claimLostCopies('c1', [card('f1', 'continue')], later)
    expect(withoutClaimed(later, claimed)).toEqual(later)
  })

  it('keeps the claims for the chat, opened again', () => {
    claimLostCopies('c1', [card('f1', 'bravo two')], [{ id: 'own-1', role: 'user', content: 'bravo two' }])
    const again = [{ id: 'own-1', role: 'user', content: 'bravo two' }, { id: 'own-2', role: 'user', content: 'bravo two' }]
    expect(withoutClaimed(again, claimLostCopies('c1', [card('f1', 'bravo two')], again)).map(x => x.id)).toEqual(['own-2'])
    expect(claimLostCopies('c2', [card('f1', 'bravo two')], []).size).toBe(0)
  })
  it('gives a new set with each claim, and the same one where nothing was claimed', () => {
    const queued = [{ id: 'own-1', role: 'user', content: 'alpha one' }, { id: 'own-2', role: 'user', content: 'bravo two' }]
    const first = claimLostCopies('c1', [card('a1', 'alpha one')], queued)
    const same = claimLostCopies('c1', [card('a1', 'alpha one')], queued)
    expect(same).toBe(first)
    // bravo's card comes with a later read, the view's waiting messages as they were.
    const second = claimLostCopies('c1', [card('a1', 'alpha one'), card('b1', 'bravo two')], queued)
    expect(second).not.toBe(first)
    expect(withoutClaimed(queued, second)).toEqual([])
  })
})
