import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { ENDPOINT_AWAY, ENDPOINT_WAS_AWAY, shownMessages, shownParts, TRIES_ENDED } from '../src/pwcode/turnFailure'
import { keepWords, NO_KEPT_WORDS, withKeptWords, type FeedEvent, type KeptWords } from '../src/pwcode/keptWords'

// As piko 0.17.0 (pw v8.6.0) writes them with the endpoint stopped in a reply:
// a notice for each of its first ten tries, then a warning for each, with no end.
const REFUSED = 'executing request: Post "http://127.0.0.1:7790/v1/chat/completions": dial tcp 127.0.0.1:7790: connect: connection refused'
const tryAgain = (n: number) => `Connection interrupted (${REFUSED}).\nRetrying in about ${[1, 2, 4, 8, 19, 29, 28, 30, 34, 31][n - 1]}s… (attempt ${n}/10)`
const tryOn = (first: boolean, m: number) => `Connection interrupted (${REFUSED})${first ? ', even after 10 retries' : ' again'}. Trying again in about ${m}m. Stop the turn to cancel.`
const endpoint = { name: 'stand', ours: true }
const live = { live: true }

type Part = NonNullable<ChatMessage['parts']>[number]
const notice = (text: string): Part => ({ kind: 'notice', text })
const warning = (text: string): Part => ({ kind: 'warning', text })

describe('the endpoint goes away in a reply', () => {
  it("is one line in the Studio's words while piko tries again, replaced at each try, piko's own line behind it", () => {
    const tries = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10].map(n => notice(tryAgain(n)))
    expect(shownParts([...tries.slice(0, 1)], endpoint, live)).toEqual([{ kind: 'notice', text: ENDPOINT_AWAY, detail: tryAgain(1) }])
    expect(shownParts([...tries.slice(0, 6)], endpoint, live)).toEqual([{ kind: 'notice', text: ENDPOINT_AWAY, detail: tryAgain(6) }])
    // After its tenth, piko's warnings, one each minute or two: still the one line.
    const on = [...tries, warning(tryOn(true, 1)), warning(tryOn(false, 2)), warning(tryOn(false, 2))]
    expect(shownParts(on, endpoint, live)).toEqual([{ kind: 'notice', text: ENDPOINT_AWAY, detail: tryOn(false, 2) }])
  })

  it('goes once the reply lands, and once the turn ends', () => {
    const tries = [1, 2, 3].map(n => notice(tryAgain(n)))
    expect(shownParts([{ kind: 'text', text: 'Hello' }, ...tries, { kind: 'text', text: 'Hello from the model.' }], endpoint, live))
      .toEqual([{ kind: 'text', text: 'Hello' }, { kind: 'text', text: 'Hello from the model.' }])
    expect(shownParts([...tries, warning(tryOn(true, 1)), notice('Stopped.')], endpoint)).toEqual([notice('Stopped.')])
  })

  it("on a model that is not an endpoint's, piko's latest line, one and not stacked", () => {
    const on = [notice(tryAgain(9)), notice(tryAgain(10)), warning(tryOn(true, 1)), warning(tryOn(false, 2))]
    expect(shownParts(on, undefined, live)).toEqual([warning(tryOn(false, 2))])
  })

  it('in a reply that is over with its tries last (piko ended during them), says what was so, not that piko tries again', () => {
    const tries = [1, 2].map(n => notice(tryAgain(n)))
    expect(shownParts([{ kind: 'text', text: 'Hello' }, ...tries], endpoint)).toEqual([{ kind: 'text', text: 'Hello' }, { kind: 'notice', text: ENDPOINT_WAS_AWAY, detail: tryAgain(2) }])
    // On another model: no try again claimed either.
    expect(shownParts([...tries, warning(tryOn(true, 1))])).toEqual([{ kind: 'notice', text: TRIES_ENDED, detail: tryOn(true, 1) }])
    // A session's list is of replies that are over; the last one's end said
    // over the message box (piko ended mid-reply): not said twice.
    const list: ChatMessage[] = [
      { id: 'a1', role: 'assistant', content: '', parts: [...tries] },
      { id: 'u2', role: 'user', content: 'again' },
      { id: 'a2', role: 'assistant', content: '', parts: [{ kind: 'text', text: 'Hello' }, ...tries] },
    ]
    const drawn = shownMessages(list, endpoint, true)
    expect(drawn[0]!.parts).toEqual([{ kind: 'notice', text: ENDPOINT_WAS_AWAY, detail: tryAgain(2) }])
    expect(drawn[2]!.parts).toEqual([{ kind: 'text', text: 'Hello' }])
    expect(JSON.stringify(shownMessages(list, endpoint))).not.toContain(ENDPOINT_AWAY)
  })
})

describe('the words streamed before piko takes them back', () => {
  const feed = (evs: FeedEvent[], from: KeptWords = NO_KEPT_WORDS) => evs.reduce(keepWords, from)
  const chunks = (...w: string[]) => w.map(content => ({ type: 'chunk', content }))

  it('are kept while piko tries again, and give way to the next try of the reply', () => {
    const away = feed([...chunks('Hello ', 'from ', 'the '), { type: 'retract' }, { type: 'notice' }, { type: 'retract' }, { type: 'warning' }])
    expect(away.kept).toBe('Hello from the ')
    expect(feed(chunks('Hello '), away)).toEqual({ words: 'Hello ', kept: null })
    expect(feed([{ type: 'tool_start' }], away).kept).toBeNull()
    // Stopped, or failed: the turn ends with them, also with the done that
    // comes after, which has no words of its own.
    expect(feed([{ type: 'error', content: 'stream error: context canceled' }], away).kept).toBe('Hello from the ')
    expect(feed([{ type: 'error', content: 'stream error: context canceled' }, { type: 'done', content: '' }], away).kept).toBe('Hello from the ')
    expect(feed([{ type: 'done', content: '' }], away).kept).toBe('Hello from the ')
    // A done that is the reply takes them away.
    expect(feed([{ type: 'done', content: 'Hello from the model.' }], away).kept).toBeNull()
    // The next turn starts without them.
    expect(feed([{ type: 'user_message' }], away).kept).toBeNull()
  })

  it('are drawn where piko took them from: before its lines, after what came before them', () => {
    const m: ChatMessage = { id: 'a1', role: 'assistant', content: '', parts: [{ kind: 'tool_call', id: 't1', name: 'ReadFile', args: '{}', status: 'ok' }, notice(tryAgain(2))] }
    expect(withKeptWords(m, 'Hello from the ')?.parts).toEqual([m.parts![0], { kind: 'text', text: 'Hello from the ' }, notice(tryAgain(2))])
    expect(withKeptWords(m, null)).toBe(m)
    // Already there (the reply as piko's history keeps it): not twice.
    const had: ChatMessage = { ...m, parts: [{ kind: 'text', text: 'Hello from the ' }, notice('Stopped.')] }
    expect(withKeptWords(had, 'Hello from the ')?.parts).toEqual(had.parts)
  })
})
