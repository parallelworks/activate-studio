import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessagePart } from '@parallelworks/ui/ai'
import { linkHeard, modelFound, modelHeard, noneRuns, replyBegan } from '../src/modelWait'

// What a reply that shows nothing is said to wait for, over the message
// box: the model by name, its thinking, a step, or nothing where the page
// does not know; and the line once the model has sent nothing for 20 s.

const chat = vi.hoisted(() => ({ isStreaming: true, parts: [] as unknown[], engine: 'studio' }))
vi.mock('@parallelworks/ui/ai', async load => ({
  ...await load<object>(),
  useChat: () => ({ isStreaming: chat.isStreaming, tools: [], models: [{ id: 'org/gw/stand-in-large', name: 'stand-in-large' }], selectedProvider: 'org/gw/stand-in-large' }),
  useChatStream: () => ({ streamingParts: chat.parts, streamingUsage: null }),
}))
vi.mock('../src/chatEngine', async load => ({ ...await load<object>(), useEngine: () => ({ current: chat.engine }) }))
const { nameCut, ReplyActivity } = await import('../src/components/ModelWaitLine')
const { useSessionWait } = await import('../src/pwcode/session/useSessionWait')

const START = new Date('2027-01-02T10:00:00Z')
beforeEach(() => { vi.useFakeTimers({ now: START }); chat.isStreaming = true; chat.parts = []; chat.engine = 'studio' })
afterEach(() => { cleanup(); vi.useRealTimers() })

/** Time goes by. The Studio's stream says every 3 s that it is there. */
const pass = (s: number, link = true) => act(() => {
  for (let i = 0; i < s; i++) { if (link) linkHeard('c1'); vi.advanceTimersByTime(1000) }
})
const line = () => screen.queryByTestId('reply-activity')?.textContent ?? ''
const quiet = () => screen.queryByTestId('model-quiet')?.textContent ?? ''
const tool = (name: string, status = 'running') => ({ kind: 'tool_call', id: 't', name, argsJson: '{}', status }) as unknown as MessagePart

describe('the line of a reply the page streams', () => {
  it('names the model until it sends something, and then says what comes', () => {
    replyBegan('c1')
    const view = render(<ReplyActivity conversationId="c1" />)
    act(() => modelHeard('c1', 'asked'))
    pass(18)
    expect(line()).toMatch(/Waiting for stand-in-large.*18 ?s/)
    expect(quiet()).toBe('')
    act(() => modelHeard('c1', 'thinks'))
    expect(line()).toMatch(/Thinking/)
    act(() => modelHeard('c1', 'writes'))
    expect(line()).not.toMatch(/Waiting for|Thinking…/)
    act(() => modelHeard('c1', 'again'))
    expect(line()).toMatch(/Trying again/)
    // A later step: the model has spoken, and the turn goes on.
    act(() => modelHeard('c1', 'asked'))
    expect(line()).not.toMatch(/Waiting for/)
    chat.parts = [tool('search_kb')]
    view.rerender(<ReplyActivity conversationId="c1" />)
    expect(line()).toMatch(/Search/)
    chat.parts = [{ kind: 'approval', id: 'a' }]
    view.rerender(<ReplyActivity conversationId="c1" />)
    expect(line()).toMatch(/Waiting for your answer/)
  })

  it('says after 20 s that nothing came, with the time since, and tells a screen reader once', () => {
    replyBegan('c1')
    render(<ReplyActivity conversationId="c1" />)
    act(() => modelHeard('c1', 'asked'))
    pass(19)
    expect(quiet()).toBe('')
    const said: string[] = []
    const status = () => screen.getAllByRole('status').map(e => e.textContent).filter(t => t?.startsWith('Nothing')).join()
    for (let i = 0; i < 12; i++) { pass(1); said.push(status()) }
    expect(quiet()).toBe('Nothing from stand-in-large for 31s. A model that is starting can take a few minutes.')
    expect(new Set(said).size).toBe(1)
    // It writes, and falls silent in the middle of the turn.
    act(() => modelHeard('c1', 'writes'))
    expect(quiet()).toBe('')
    pass(25)
    expect(quiet().trim()).toBe('Nothing from stand-in-large for 25s.')
  })

  it('says nothing where it is not the model that is waited for, or not known to be', () => {
    replyBegan('c1')
    const view = render(<ReplyActivity conversationId="c1" />)
    // Not told of (an outside harness).
    pass(40)
    expect(quiet()).toBe('')
    act(() => modelHeard('c1', 'asked'))
    for (const part of [tool('search_kb'), { kind: 'approval', id: 'a' }]) {
      chat.parts = [part]
      view.rerender(<ReplyActivity conversationId="c1" />)
      pass(40)
      expect(quiet()).toBe('')
    }
    chat.parts = []
    for (const phase of ['again', 'none'] as const) {
      act(() => modelHeard('c1', phase))
      view.rerender(<ReplyActivity conversationId="c1" />)
      pass(40)
      expect(quiet()).toBe('')
    }
    // The Studio is not heard either: the connection, not the model.
    act(() => modelHeard('c1', 'asked'))
    pass(40)
    expect(quiet()).not.toBe('')
    pass(17, false)
    expect(quiet()).toBe('')
  })

  it('goes on from where it was in a chat opened again, and runs nothing while it is away', () => {
    replyBegan('c1')
    act(() => modelHeard('c1', 'asked'))
    const first = render(<ReplyActivity conversationId="c1" />)
    pass(25)
    first.unmount()
    expect(vi.getTimerCount()).toBe(0)
    pass(10)
    render(<ReplyActivity conversationId="c1" />)
    expect(line()).toMatch(/35 ?s/)
    expect(quiet()).toBe('')
    pass(2)
    expect(quiet()).toMatch(/for 37s/)
  })

  it('takes both times from the Studio after a reload', () => {
    act(() => modelFound('c2', { phase: 'asked', spoke: false, beganMs: 50_000, heardMs: 42_000 }))
    render(<ReplyActivity conversationId="c2" />)
    act(() => { vi.advanceTimersByTime(2000) })
    expect(line()).toMatch(/Waiting for stand-in-large.*52 ?s/)
    expect(quiet()).toMatch(/for 44s/)
  })

  it('keeps nothing of a reply that ended, and a later one of the chat is its own', () => {
    const first = replyBegan('c1')
    const second = replyBegan('c1')
    act(() => modelHeard('c1', 'asked'))
    first()
    noneRuns('c1')
    const view = render(<ReplyActivity conversationId="c1" />)
    expect(line()).toMatch(/Waiting for/)
    act(() => second())
    view.rerender(<ReplyActivity conversationId="c1" />)
    expect(line()).not.toMatch(/Waiting for/)
  })

  it('cuts a long name in the middle', () => {
    const cut = nameCut('meridian-instruct-large-preview-2027-01')
    expect(cut.length).toBeLessThanOrEqual(26)
    expect(cut).toMatch(/^meridian.*….*01$/)
    expect(nameCut('stand-in-large')).toBe('stand-in-large')
  })

  it('says that piko starts before its session is there', () => {
    chat.engine = 'pwcode'
    replyBegan('c1')
    render(<ReplyActivity conversationId="c1" />)
    expect(line()).toMatch(/Starting piko/)
  })
})

describe('what a piko turn waits for', () => {
  type Args = Parameters<typeof useSessionWait>[0]
  let say: (ev: object) => void
  const turn = (parts: unknown[] = [], more: Partial<Args> = {}): Args => ({
    conversation: { subagents: [], subscribe: ((fn: (ev: object) => void) => { say = fn; return () => {} }) } as unknown as Args['conversation'],
    transcript: { streaming: parts.length ? { parts } : null, turnPartsFrom: parts.length } as unknown as Args['transcript'],
    activity: { kind: 'working', startedAt: START.toISOString(), word: undefined, inputTokens: undefined, outputTokens: undefined } as Args['activity'],
    approvals: 0, model: 'stand-in-large', ...more,
  })
  const see = (args: Args) => {
    const hook = renderHook((a: Args) => useSessionWait(a), { initialProps: args })
    const view = render(<>{hook.result.current.quiet}</>)
    return { word: () => hook.result.current.word, set: (a: Args) => { hook.rerender({ ...a, conversation: { ...a.conversation, subscribe: args.conversation.subscribe } }); view.rerender(<>{hook.result.current.quiet}</>) }, redraw: () => view.rerender(<>{hook.result.current.quiet}</>) }
  }

  it('is the model until it is heard, then its thinking or its step', () => {
    const t = see(turn())
    expect(t.word()).toBe('Waiting for stand-in-large')
    act(() => say({ type: 'prompt_read', turnId: 't1' }))
    expect(t.word()).toBeUndefined()
    t.set(turn([{ kind: 'reasoning', text: 'Hm' }]))
    expect(t.word()).toBe('Thinking')
    t.set(turn([tool('Bash')]))
    expect(t.word()).toBe('Running a command')
    t.set(turn([tool('Read')]))
    expect(t.word()).toBe('Reading')
    t.set(turn([{ kind: 'notice', text: 'The request failed (429). Retrying in about 5s… (attempt 3/10)' }]))
    expect(t.word()).toBe('Trying again')
    t.set(turn([{ kind: 'text', text: 'The margin' }]))
    expect(t.word()).toBeUndefined()
  })

  it('claims no more than the page knows, and counts from what came last', () => {
    see(turn())
    pass(22)
    expect(quiet()).toBe('Nothing to show from stand-in-large for 22s. It may be starting, thinking or writing a long step.')
    act(() => say({ type: 'heartbeat' }))
    pass(1)
    expect(quiet()).toMatch(/for 23s/)
    act(() => say({ type: 'reasoning' }))
    pass(3)
    expect(quiet()).toBe('')
  })

  it('says nothing while a step, a subagent, an approval or piko\'s own wait holds the turn', () => {
    const running = { subagents: [{ status: 'running' }] } as unknown as Args['conversation']
    for (const args of [
      turn([tool('Bash')]),
      turn([{ kind: 'text', text: 'a' }], { conversation: running }),
      turn([], { approvals: 1 }),
      turn([{ kind: 'notice', text: 'Retrying in about 5s…' }]),
      turn([], { activity: { kind: 'reconnecting', text: 'x' } }),
      turn([], { activity: { kind: 'usageLimit', resumeAt: null, offersAccounts: false } }),
    ]) {
      const hook = renderHook(() => useSessionWait({ ...args, conversation: { ...args.conversation, subscribe: () => () => {} } }))
      expect(hook.result.current.quiet).toBeNull()
    }
  })
})
