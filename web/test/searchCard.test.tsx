import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { GufiToolCommands } from '../src/components/GufiCommands'
import { forgetAppConfigForTests } from '../src/config'

const at = '2026-10-28T09:30:05.000Z'
const adapter = {
  conversations: { list: async () => [], get: async () => null, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {} },
  models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: async () => ({ content: '', messageId: 'x', toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] }),
} as unknown as ChatAdapter
const user = { id: 'u-alex', username: 'alex', name: 'Alex' } as never
const nav = { toConversation: () => {}, toNewChat: () => {} }

// A library on another computer, reached by ssh, as /api/config lists it.
const libraries = [
  { id: 'kb', label: 'My library', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: true }, meaning: 'on' },
  { id: 'u-labhost-labq', label: 'Lab queue', primary: false, writable: false, pinned: false, source: true, caps: { index: true, fullText: true, vectors: true }, meaning: 'on' },
]

function card(hits: unknown) {
  const part = { kind: 'tool_call' as const, id: 'call_1', name: 'search_kb', args: '{"query":"seal leakage","passages":3}', status: 'ok' as const, result: '2 hits', hits }
  const message = { id: 'srv-1', role: 'assistant' as const, content: '', parentId: null, timestamp: at, parts: [part] }
  return render(<ChatProvider adapter={adapter} currentUser={user} navigation={nav}><GufiToolCommands part={part} message={message as never} /></ChatProvider>)
}

beforeEach(() => {
  forgetAppConfigForTests()
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.startsWith('/api/config')) return new Response(JSON.stringify({ libraries }), { status: 200 })
    return new Response('{}', { status: 200 })
  })
})
afterEach(() => { vi.restoreAllMocks(); forgetAppConfigForTests() })

describe('the opened card of a search', () => {
  it('names a library on another computer by its name, not its id', async () => {
    card({ entries: [{ path: 'seals/pump-a.md', library: 'u-labhost-labq', kinds: ['fts'], snippet: 'The [seal] leaked at the shaft.' }] })
    await waitFor(() => expect(screen.getByText('Lab queue: seals')).toBeInTheDocument())
    expect(screen.queryByText(/u-labhost-labq/)).toBeNull()
  })

  it('shows each passage of a file the search gave several of, the others folded under the first', async () => {
    card({
      entries: [
        { path: 'quotes/seal-report.md', kinds: ['fts', 'vector'], snippet: 'Seal leakage at the shaft rose.', passages: ['It fell when the flush was set.', 'Within the limit of ten drops.'] },
        { path: 'quotes/seal-notes.txt', kinds: ['fts'], snippet: 'Checked on the mechanical seal.', passages: ['One more line on it.'] },
        { path: 'pump.txt', kinds: ['vector'], snippet: 'The pump margin is 4.2 m.' },
      ],
    })
    expect(screen.getByText('Seal leakage at the shaft rose.')).toBeVisible()
    const more = screen.getByText('2 more passages')
    expect(more.closest('details')).not.toHaveAttribute('open')
    expect(screen.getByText('1 more passage')).toBeInTheDocument()
    await act(async () => { fireEvent.click(more) })
    expect(more.closest('details')).toHaveAttribute('open')
    expect(screen.getByText('It fell when the flush was set.')).toBeInTheDocument()
    expect(screen.getByText('Within the limit of ten drops.')).toBeInTheDocument()
    // A file with one passage, as a plain search gives, has nothing to open.
    expect(screen.getByText('The pump margin is 4.2 m.').closest('li')!.querySelector('details')).toBeNull()
  })
})

describe('a step\'s row in a Studio chat', () => {
  // jsdom has no layout, so this reads the rules: the row wraps, and the
  // result summary is not held to a share of the line, so where the step's
  // words and it do not both fit, it goes to the next line whole.
  const css = readFileSync('src/styles.css', 'utf8')
  it('lets the summary drop to the next line rather than cut both halves', () => {
    expect(css).toMatch(/\[data-testid="tool-call-part"\]:where\(:not\(\.pwcode-session \*, \.code-page \*\)\) \{[^}]*flex-wrap: wrap/)
    const summary = /\[data-testid="tool-call-part"\] > :first-child \+ div:where\(:not\(\.pwcode-session \*, \.code-page \*\)\) \{([^}]*)\}/.exec(css)
    expect(summary?.[1]).toMatch(/max-width: calc\(100% - 20px\)/)
    expect(summary?.[1]).not.toMatch(/max-width: 45%/)
  })

  it('wraps the step\'s own words where they alone are wider than the row', () => {
    const words = /\[data-testid="tool-call-part"\] > :first-child > button > span\.truncate:where\([^{]*\{([^}]*)\}/.exec(css)
    expect(words?.[1]).toMatch(/white-space: normal/)
    expect(words?.[1]).toMatch(/-webkit-line-clamp: 4/)
  })

  it('leaves room for a scrollbar beside the opened search\'s passages', () => {
    expect(/\.gufi-hits \{([^}]*)\}/.exec(css)?.[1]).toMatch(/padding: 0 14px 0 1\.6em/)
  })
})
