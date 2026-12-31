import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { beforeAll, describe, expect, it } from 'vitest'
import { ChatProvider, ChatThread, toolSummary, type ChatAdapter, type ToolCallPart } from '@parallelworks/ui/ai'
import { GUFI_TOOL_RENDERERS, gufiToolPresentation, listedFolder, studioBlock } from '../src/components/GufiCommands'
// What pw 8.6 kept as the results of piko's calls of the Studio's tools,
// with the block the Studio's tool server gave (mcprow.go): from its
// session file on a bed, the saved output's path in the last made neutral.
import recorded from './fixtures/piko-studio-rows.json'

const at = '2026-12-27T15:45:24.000Z'
const real = (name: string, args: string) => {
  const r = recorded.find(x => x.name === name && x.args === args)
  if (!r) throw new Error(`no recorded ${name} ${args}`)
  return r.result
}
const SEARCH = real('mcp__studio__search_kb', '{"query":"pump"}')
const LIST = real('mcp__studio__list_kb_dir', '{"path":"reports"}')
const TOP = real('mcp__studio__list_kb_dir', '{}')
const READ = real('mcp__studio__read_kb_file', '{"path":"reports/pump-seal.md"}')
const QUERY = real('mcp__studio__query_corpus', '{"canned":"largest"}')
const BIG = real('mcp__studio__list_kb_dir', '{"path":"big"}')
/** The same answer as a Studio from before the block gives it. */
const before = (result: string) => result.slice(0, result.lastIndexOf('\n\n{'))
/** The row's words for that answer, as piko's package words any tool's. */
const asBefore = toolSummary('mcp__studio__search_kb', '{"query":"pump"}', before(SEARCH), false)

const part = (name: string, args: string, result: string, extra: object = {}): ToolCallPart =>
  ({ kind: 'tool_call', id: `${name}-1`, name, args, status: 'ok', result, ...extra }) as unknown as ToolCallPart

describe("the block of a Studio tool's answer to piko", () => {
  it("is read from what pw keeps: the Studio's summary, and a search's files", () => {
    const s = studioBlock('mcp__studio__search_kb', SEARCH)
    expect(s?.block).toEqual({
      summary: '3 hits',
      hits: { entries: [
        { path: 'pump.txt', kinds: ['fts', 'name'] },
        { path: 'reports/pump-seal.md', kinds: ['fts', 'name'] },
        { path: 'reports/pump-curve.txt', kinds: ['fts', 'name'] },
      ] },
    })
    // The text the model read, without the block.
    expect(s?.text).toBe(before(SEARCH))
    expect(s?.text.endsWith('[reports/pump-curve.txt](#open=file:reports/pump-curve.txt)')).toBe(true)
    expect(studioBlock('mcp__studio__list_kb_dir', LIST)?.block).toEqual({ summary: '2 entries' })
    expect(studioBlock('mcp__studio__read_kb_file', READ)?.block).toEqual({ summary: '37 chars (index)' })
    expect(studioBlock('mcp__studio__query_corpus', QUERY)?.block).toEqual({ summary: '4 rows in 6 ms' })
    // A Studio reached over a relay gives the same.
    expect(studioBlock('mcp__studio-relay__search_kb', SEARCH)?.block.summary).toBe('3 hits')
  })

  it('is read before the note pw adds to an answer it cut, which the text keeps', () => {
    expect(BIG.length).toBeGreaterThan(50_000)
    expect(BIG).toContain('bytes omitted')
    const s = studioBlock('mcp__studio__list_kb_dir', BIG)
    expect(s?.block).toEqual({ summary: '3000 entries' })
    expect(s?.text).not.toContain('{"summary"')
    expect(s?.text).toMatch(/\n\n\.\.\. output truncated to 50KB \.\.\.\n\nFull output saved to: .*\nUse ReadFile with offset\/limit to inspect it\.$/)
    // Its listing is not whole, so the row does not draw it.
    expect(listedFolder(s!.text, s!.block)).toBeUndefined()
  })

  it('is not read where there is none, or where it is not exactly its shape', () => {
    // A Studio from before the block, and another server's tool.
    expect(studioBlock('mcp__studio__search_kb', before(SEARCH))).toBeUndefined()
    expect(studioBlock('mcp__lab__search_kb', SEARCH)).toBeUndefined()
    expect(studioBlock('search_kb', SEARCH)).toBeUndefined()
    // Not last: text after it.
    expect(studioBlock('mcp__studio__search_kb', SEARCH + '\nmore')).toBeUndefined()
    expect(studioBlock('mcp__studio__search_kb', SEARCH + '\n\nmore')).toBeUndefined()
    const text = before(SEARCH)
    const not = [
      '{"summary":"3 hits","score":1}',
      '{"hits":{"entries":[{"path":"a.md"}]}}',
      '{"summary":""}',
      '{"summary":3}',
      '{"summary":"3 hits","hits":{"entries":[]}}',
      '{"summary":"3 hits","hits":{"entries":[{"path":"a.md","snippet":"x"}]}}',
      '{"summary":"3 hits","hits":{"entries":[{"path":"a.md","kinds":["guess"]}]}}',
      '{"summary":"3 hits","hits":{"entries":[{"path":""}]}}',
      '{"summary":"3 hits","hits":{"entries":[{"path":"a.md"}],"more":0}}',
      '{"summary":"3 hits","hits":{"entries":[{"path":"a.md"}],"more":1.5}}',
      '{"summary":"3 hits","library":"archive"}',
      '{"summary":"3 hits"',
      '["3 hits"]',
    ]
    for (const tail of not) expect(studioBlock('mcp__studio__search_kb', `${text}\n\n${tail}`), tail).toBeUndefined()
    // A read's answer has no files in its block, and a listing's only its
    // library.
    expect(studioBlock('mcp__studio__read_kb_file', `${text}\n\n{"summary":"3 hits","hits":{"entries":[{"path":"a.md"}]}}`)).toBeUndefined()
    expect(studioBlock('mcp__studio__list_kb_dir', `${text}\n\n{"summary":"1 entries","library":"archive"}`)?.block.library).toBe('archive')
    // A cut answer whose note is not pw's.
    expect(studioBlock('mcp__studio__list_kb_dir', `${LIST}\n\n... output truncated ...`)).toBeUndefined()
  })
})

describe("a listing's text", () => {
  it('is drawn where every line reads as the Studio writes it, as many as its summary says', () => {
    const s = studioBlock('mcp__studio__list_kb_dir', TOP)!
    expect(listedFolder(s.text, s.block)).toEqual({ total: 3, entries: [
      { path: 'reports', dir: true },
      { path: 'boundary.txt', size: 37 },
      { path: 'pump.txt', size: 45 },
    ] })
    const l = studioBlock('mcp__studio__list_kb_dir', LIST)!
    expect(listedFolder(l.text, { ...l.block, library: 'archive' })?.library).toBe('archive')
  })

  it("is the text up to its first blank line, so a note of the Studio's after it leaves the folders drawn", () => {
    const note = "[the Studio's note: the computer the Studio runs on has /shared too, outside every library; what is above is the library's.]"
    // Folders only: no links to cite, so the note is the last paragraph.
    expect(listedFolder(`d shared/proj/\nd shared/old/\n\n${note}`, { summary: '2 entries' })).toEqual({ total: 2, entries: [
      { path: 'shared/proj', dir: true },
      { path: 'shared/old', dir: true },
    ] })
    // With a file, the links to cite come after the note.
    expect(listedFolder(`d shared/proj/\n- shared/r.txt (4b)\n\n${note}\n\nTo cite these files, copy their links:\n- [shared/r.txt](#open=file:shared/r.txt)`, { summary: '2 entries' })?.entries).toEqual([
      { path: 'shared/proj', dir: true },
      { path: 'shared/r.txt', size: 4 },
    ])
  })

  it('is not drawn where a line reads otherwise or the count differs', () => {
    expect(listedFolder('- a.md (3b)\n- b.md', { summary: '2 entries' })).toBeUndefined()
    expect(listedFolder('- a.md (3b)', { summary: '2 entries' })).toBeUndefined()
    // A name holding a line break reads as more lines than entries.
    expect(listedFolder('- a (1b)\n- b.md (3b)', { summary: '1 entries' })).toBeUndefined()
    expect(listedFolder('(empty)', { summary: '0 entries' })).toBeUndefined()
    expect(listedFolder('- a.md (3b)', { summary: 'error' })).toBeUndefined()
    // A name with its own "(3b)" keeps it.
    expect(listedFolder('- a (3b) (5b)', { summary: '1 entries' })?.entries).toEqual([{ path: 'a (3b)', size: 5 }])
  })
})

describe("piko's row of a Studio tool's call", () => {
  it("reads the Studio's summary where the answer has the block, and as before where not", () => {
    expect(gufiToolPresentation(part('mcp__studio__search_kb', '{"query":"pump"}', SEARCH))?.summary).toBe('3 hits')
    expect(gufiToolPresentation(part('mcp__studio__list_kb_dir', '{"path":"big"}', BIG))?.summary).toBe('3000 entries')
    expect(gufiToolPresentation(part('mcp__studio__query_corpus', '{"canned":"largest"}', QUERY))?.summary).toBe('4 rows in 6 ms')
    expect(gufiToolPresentation(part('mcp__studio__search_kb', '{"query":"pump"}', before(SEARCH)))?.summary).toBe(asBefore)
    expect(asBefore).toMatch(/^pump\.txt +\(\+10 lines\)$/)
  })
})

// A chat adapter that serves one stored conversation.
const adapterWith = (conversation: unknown) => ({
  conversations: {
    list: async () => [{ id: 'c1', title: 'pump', createdAt: at, updatedAt: at, isOwner: true, canCollaborate: true }],
    get: async () => conversation, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
  },
  models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: async () => ({ content: '', messageId: 'x', toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] }),
}) as unknown as ChatAdapter
const user = { id: 'u-alex', username: 'alex', name: 'Alex' } as never
const nav = { toConversation: () => {}, toNewChat: () => {} }

describe('in the chat', () => {
  beforeAll(() => {
    if (!Element.prototype.scrollTo) Element.prototype.scrollTo = function scrollTo() {}
    if (!globalThis.ResizeObserver) globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as never
  })
  const slots = { toolRenderers: GUFI_TOOL_RENDERERS, toolPresentation: gufiToolPresentation }
  const thread = (parts: unknown[]) => render(
    <ChatProvider adapter={adapterWith({
      id: 'c1', title: 'pump', activeBranchId: 'a1', createdAt: at, isOwner: true, canCollaborate: true,
      messages: [
        { id: 'u1', role: 'user', content: 'find the pump notes', parentId: null, timestamp: at },
        { id: 'a1', role: 'assistant', content: 'Found them.', parentId: 'u1', timestamp: at, model: 'm', parts },
      ],
    })} currentUser={user} navigation={nav} activeConversationId="c1" config={{ slots }}>
      <ChatThread conversationId="c1" />
    </ChatProvider>,
  )
  const open = async (name: RegExp) => {
    const row = await screen.findByRole('button', { name }, { timeout: 5000 })
    await act(async () => { fireEvent.click(row) })
    return row.closest('[data-testid="tool-call-part"]') as HTMLElement
  }

  it("a search's row has the count, and opened the files that open in the viewer, then the text without the block", async () => {
    thread([part('mcp__studio__search_kb', '{"query":"pump"}', SEARCH)])
    expect(await screen.findByText('3 hits', {}, { timeout: 5000 })).toBeInTheDocument()
    const row = await open(/Searched for pump/)
    const links = within(row).getAllByRole('link').map(a => a.getAttribute('href'))
    expect(links).toEqual(['#open=file:pump.txt&q=pump', '#open=file:reports/pump-seal.md&q=pump', '#open=file:reports/pump-curve.txt&q=pump'])
    expect(row.textContent).toContain('Maintenance log: [pump] seal replaced.')
    expect(row.textContent).not.toContain('"entries"')
  }, 20_000)

  it("a listing's row draws its folder where its text reads plainly", async () => {
    thread([part('mcp__studio__list_kb_dir', '{}', TOP)])
    expect(await screen.findByText('3 entries', {}, { timeout: 5000 })).toBeInTheDocument()
    const row = await open(/Listed the top folder/)
    expect(within(row).getAllByRole('link').map(a => a.getAttribute('href'))).toEqual(['#open=file:boundary.txt', '#open=file:pump.txt'])
    expect(row.textContent).not.toContain('"summary"')
  }, 20_000)

  it("a search with more hits than its block holds says how many more", async () => {
    const entries = Array.from({ length: 2 }, (_, i) => ({ path: `specs/p${i}.pdf`, library: 'archive', kinds: ['vector'] }))
    const text = '[library archive] specs/p0.pdf\n  pump'
    thread([part('mcp__studio__search_kb', '{"query":"pump"}', `${text}\n\n${JSON.stringify({ hits: { entries, more: 28 }, summary: '30 hits, 2 libraries searched' })}`)])
    const row = await open(/Searched for pump/)
    expect(within(row).getByText('and 28 more')).toBeInTheDocument()
    expect(within(row).getAllByRole('link')[0].getAttribute('href')).toBe('#open=file:specs/p0.pdf&lib=archive')
  }, 20_000)

  it('a row from before the block is as it was: the first line, and opened the text', async () => {
    thread([part('mcp__studio__search_kb', '{"query":"pump"}', before(SEARCH))])
    expect(await screen.findByText(/^pump\.txt\s+\(\+10 lines\)$/, {}, { timeout: 5000 })).toBeInTheDocument()
    const row = await open(/Searched for pump/)
    expect(within(row).queryAllByRole('link')).toEqual([])
    expect([...row.querySelectorAll('pre')].at(-1)?.textContent).toBe(before(SEARCH).split('\n').slice(0, 12).join('\n'))
  }, 20_000)
})
