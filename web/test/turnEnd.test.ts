import { describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { endedLast, withoutTurnEnds } from '../src/pwcode/turnEnd'

const reply = (text: string, model?: string) => ({ id: 'a', role: 'assistant', content: 'Done.', ...(model ? { model } : {}), parts: [{ kind: 'text', text: 'Done.' }, { kind: 'notice', turnEnd: true, text }] }) as unknown as ChatMessage

describe("a reply's own line of how long it took", () => {
  it('goes to its details, with the model', () => {
    const [m] = withoutTurnEnds([reply('✻ Worked for 12s · done 3:12 PM', 'coder')])
    expect(JSON.stringify(m.parts)).not.toContain('Worked for')
    expect(m.model).toMatch(/^coder.*Worked for 12s, done 3:12 PM$/)
  })

  it('says nothing of the time where that is no seconds', () => {
    const [m] = withoutTurnEnds([reply('✻ Worked for 0s · done 3:12 PM', 'coder')])
    expect(m.model).toBe('coder · Done 3:12 PM')
  })

  it('is said of the last reply once its turn ends, and not while another runs', () => {
    const done = reply('✻ Worked for 12s · done 3:12 PM', 'coder'), user = { id: 'u', role: 'user', content: 'And then?' } as ChatMessage
    expect(endedLast([user, done])).toBe(true)
    expect(endedLast([done, user])).toBe(false)
    expect(endedLast([user, reply('✻ Worked for 12s · 1 shell still running')])).toBe(false)
    expect(endedLast([])).toBe(false)
  })

  it('stays where it says more, such as what still runs', () => {
    const [m] = withoutTurnEnds([reply('✻ Worked for 12s · 1 shell still running')])
    expect(JSON.stringify(m.parts)).toContain('1 shell still running')
  })
})
