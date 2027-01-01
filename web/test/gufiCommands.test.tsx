import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { ChatProvider, ChatThread, type ChatAdapter } from '@parallelworks/ui/ai'
import { GUFI_TOOL_RENDERERS, GufiCommands, GufiToolCommands, commandMeta, errorsLabel, gufiToolPresentation, shownCommand, shownNote, where, type GufiCommand } from '../src/components/GufiCommands'
import { createStudioAdapter } from '../src/adapter'

const at = '2026-10-28T09:30:05.000Z'
const ran: GufiCommand = { engine: 'gufi_query', command: "gufi_query -E 'SELECT 1;' /ix", ms: 18, at, exit: 0, stderr: '' }

afterEach(() => vi.restoreAllMocks())

describe('a GUFI command\'s record', () => {
  it('says where, when, how long and how it ended', () => {
    const time = new Date(at).toLocaleTimeString()
    expect(commandMeta(ran)).toBe(`on the Studio host, at ${time}, 18 ms, exit 0`)
    expect(commandMeta({ ...ran, exit: undefined, failed: 'ended by SIGKILL' })).toBe(`on the Studio host, at ${time}, 18 ms, ended by SIGKILL`)
    expect(where({ engine: 'gufi_query', command: 'x', site: 'cluster-a' })).toBe('on cluster-a, after pw ssh cluster-a')
    expect(where({ engine: 'gufi_query', command: 'x', site: 'alex@hpc.example:2222', shell: 'ssh -p 2222 alex@hpc.example' })).toBe('on alex@hpc.example:2222, after ssh -p 2222 alex@hpc.example')
    // A command shown before it runs (a saved query's) says only where.
    expect(commandMeta({ engine: 'gufi_query', command: 'x' })).toBe('on the Studio host')
  })

  it('counts its error output, less the expected lines', () => {
    expect(errorsLabel(ran)).toBeNull()
    expect(errorsLabel({ ...ran, expected: 12 })).toBeNull()
    expect(errorsLabel({ ...ran, stderr: 'Error: a\nError: b', expected: 1 })).toBe('Error output: 2 lines')
    expect(errorsLabel({ ...ran, stderr: 'Error: a' })).toBe('Error output: 1 line')
  })
})

describe('the GUFI commands panel', () => {
  it('shows each command, and its error output a click away, less the expected lines', () => {
    render(<GufiCommands commands={[
      { ...ran, stderr: 'Error: disk I/O error: /ix/a/db.db', stderrCut: true, expected: 3 },
      { ...ran, command: 'gufi_query /ix/c', exit: undefined, failed: 'the ssh session ended (255)', stderr: undefined, site: 'cluster-a' },
      { ...ran, command: 'gufi_query /ix/d' },
      { ...ran, command: 'gufi_query /ix/e', expected: 140 },
    ]} />)
    fireEvent.click(screen.getByRole('button', { name: /GUFI commands \(4\)/ }))
    expect(screen.getByText("gufi_query -E 'SELECT 1;' /ix")).toBeInTheDocument()
    expect(screen.getByText('Its error output is not kept.')).toBeInTheDocument()
    expect(screen.getByText('No error output.')).toBeInTheDocument()
    expect(screen.getByText('No errors.')).toBeInTheDocument()
    expect(screen.getByText(/on cluster-a, after pw ssh cluster-a, .*the ssh session ended \(255\)/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Error output: 1 line' }))
    expect(screen.getByText('Error: disk I/O error: /ix/a/db.db')).toBeInTheDocument()
    expect(screen.getByText('Only the end of its error output is kept.')).toBeInTheDocument()
    expect(screen.queryByText(/no such table/)).toBeNull()
  })
})

// A chat adapter that serves one stored conversation.
const adapterWith = (conversation: unknown) => ({
  conversations: {
    list: async () => [{ id: 'c1', title: 'storage', createdAt: at, updatedAt: at, isOwner: true, canCollaborate: true }],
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

  it('the adapter keeps a result\'s commands for its block, and passes the result on as before', async () => {
    const gufi = [{ ...ran, command: 'gufi_query /streamed' }]
    const sse = [
      `event: tool\ndata: ${JSON.stringify({ phase: 'call', id: 'call_9', name: 'search_kb', args: '{"query":"x"}' })}`,
      `event: tool\ndata: ${JSON.stringify({ phase: 'result', id: 'call_9', name: 'search_kb', summary: '4 hits', error: false, gufi })}`,
      `event: done\ndata: ${JSON.stringify({ finishReason: 'stop', messageId: 'srv-9' })}`,
    ].join('\n\n') + '\n\n'
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(sse, { status: 200 }))
    const parts: unknown[] = []
    await createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1', userMessageId: 'u9' }, { onContent: () => {}, onPart: d => parts.push(d) })
    expect(parts[1]).toEqual({ type: 'tool_end', id: 'call_9', result: '4 hits', isError: false })
    const part = { kind: 'tool_call' as const, id: 'call_9', name: 'search_kb', args: '{"query":"x"}', status: 'ok' as const, result: '4 hits' }
    const message = { id: 'srv-9', role: 'assistant' as const, content: '', parentId: null, timestamp: at, parts: [part] }
    render(<ChatProvider adapter={adapterWith(null)} currentUser={user} navigation={nav}><GufiToolCommands part={part} message={message as never} /></ChatProvider>)
    expect(screen.getByText('4 hits')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /GUFI command/ }))
    expect(screen.getByText('gufi_query /streamed')).toBeInTheDocument()
  })

  const slots = { toolRenderers: GUFI_TOOL_RENDERERS, toolPresentation: gufiToolPresentation }
  const stored = (parts: unknown[]) => ({
    id: 'c1', title: 'storage', activeBranchId: 'srv-1', createdAt: at, isOwner: true, canCollaborate: true,
    messages: [
      { id: 'u1', role: 'user', content: 'find storage notes', parentId: null, timestamp: at },
      { id: 'srv-1', role: 'assistant', content: 'Found them.', parentId: 'u1', timestamp: at, model: 'm', parts },
    ],
  })
  const thread = (conversation: unknown) => render(
    <ChatProvider adapter={adapterWith(conversation)} currentUser={user} navigation={nav} activeConversationId="c1" config={{ slots }}>
      <ChatThread conversationId="c1" />
    </ChatProvider>,
  )
  const call = (id: string, name: string, args: string, extra: object = {}) => ({ kind: 'tool_call', id, name, args, status: 'ok', result: '3 hits', ...extra })

  it('one stored call keeps its summary on its row and its commands inside it', async () => {
    thread(stored([call('call_1', 'search_kb', '{"query":"storage"}', { gufi: [{ ...ran, command: 'gufi_query /stored' }] })]))
    const row = await screen.findByRole('button', { name: /Searched for storage/ }, { timeout: 5000 })
    expect(screen.getByText('3 hits')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /GUFI command/ })).toBeNull()
    await act(async () => { fireEvent.click(row) })
    await act(async () => { fireEvent.click(await screen.findByRole('button', { name: /GUFI command/ })) })
    await waitFor(() => expect(screen.getByText('gufi_query /stored')).toBeInTheDocument())
  })

  const mail = 'papers, code and data/slow/mail'
  const months = Array.from({ length: 12 }, (_, i) => ({ path: `${mail}/2025-${String(i + 1).padStart(2, '0')}`, dir: true as const }))

  it('a stored listing call shows the folder\'s entries inside its row', async () => {
    thread(stored([call('call_1', 'list_kb_dir', `{"path":"${mail}"}`, { result: '12 entries', listing: { total: 12, entries: months } })]))
    const row = await screen.findByRole('button', { name: new RegExp(`Listed ${mail}`) }, { timeout: 5000 })
    expect(screen.queryByText('2025-01/')).toBeNull()
    await act(async () => { fireEvent.click(row) })
    await waitFor(() => expect(screen.getByText('2025-01/')).toBeInTheDocument())
    expect(screen.getByText('2025-12/')).toBeInTheDocument()
    expect(screen.getByText('2025-01/').closest('li')).toHaveAttribute('title', `${mail}/2025-01`)
  })

  it('the adapter keeps a listing for its block: files open in the viewer, and a long folder says how many more', async () => {
    const dir = `${mail}/2025-03`
    const listing = {
      library: 'archive', total: 214,
      entries: [{ path: `${dir}/attachments`, dir: true }, { path: `${dir}/2025-03-04 pump service.eml`, size: 2150 }],
    }
    const sse = [
      `event: tool\ndata: ${JSON.stringify({ phase: 'call', id: 'call_7', name: 'list_kb_dir', args: JSON.stringify({ path: dir, library: 'archive' }) })}`,
      `event: tool\ndata: ${JSON.stringify({ phase: 'result', id: 'call_7', name: 'list_kb_dir', summary: '214 entries', error: false, listing })}`,
      `event: done\ndata: ${JSON.stringify({ finishReason: 'stop', messageId: 'srv-7' })}`,
    ].join('\n\n') + '\n\n'
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(sse, { status: 200 }))
    await createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1', userMessageId: 'u7' }, { onContent: () => {}, onPart: () => {} })
    const part = { kind: 'tool_call' as const, id: 'call_7', name: 'list_kb_dir', args: JSON.stringify({ path: dir }), status: 'ok' as const, result: '214 entries' }
    const message = { id: 'srv-7', role: 'assistant' as const, content: '', parentId: null, timestamp: at, parts: [part] }
    render(<ChatProvider adapter={adapterWith(null)} currentUser={user} navigation={nav}><GufiToolCommands part={part} message={message as never} /></ChatProvider>)
    expect(screen.getByText('attachments/')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '2025-03-04 pump service.eml' })).toHaveAttribute('href', '#open=file:papers%2C%20code%20and%20data/slow/mail/2025-03/2025-03-04%20pump%20service.eml&lib=archive')
    expect(screen.getByText('2.1 KB', { exact: false })).toBeInTheDocument()
    expect(screen.getByText('and 212 more')).toBeInTheDocument()
  })

  const pumpHits = {
    entries: [
      { path: 'plant/notes/2025-03-04 pump service.md', kinds: ['fts', 'vector'], snippet: 'The [pump] on line 2 was serviced on March 4.' },
      { path: 'reports/site survey.docx', library: 'shelf', kinds: ['vector'], snippet: 'The pump house floods in spring.' },
      { path: 'pump.md', kinds: ['name'] },
    ],
  }

  it('a stored search call shows the files it found inside its row: where each is, how it was found and what matched', async () => {
    thread(stored([call('call_1', 'search_kb', '{"query":"pump"}', { hits: pumpHits })]))
    const row = await screen.findByRole('button', { name: /Searched for pump/ }, { timeout: 5000 })
    expect(screen.queryByText('2025-03-04 pump service.md')).toBeNull()
    await act(async () => { fireEvent.click(row) })
    const first = await screen.findByRole('link', { name: '2025-03-04 pump service.md' })
    // Found by its words, so the viewer opens with them in its find bar.
    expect(first).toHaveAttribute('href', '#open=file:plant/notes/2025-03-04%20pump%20service.md&q=pump')
    expect(screen.getByText('· words, meaning')).toHaveAttribute('title', 'Found by its words and its meaning')
    expect(screen.getByText('plant/notes')).toBeInTheDocument()
    expect(screen.getByText('The [pump] on line 2 was serviced on March 4.')).toBeInTheDocument()
    // Found by its meaning only, in another library: no find bar.
    expect(screen.getByRole('link', { name: 'site survey.docx' })).toHaveAttribute('href', '#open=file:reports/site%20survey.docx&lib=shelf')
    expect(screen.getByText('shelf: reports')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'pump.md' })).toHaveAttribute('href', '#open=file:pump.md')
  })

  it('the adapter keeps a search\'s hits for its block', async () => {
    const sse = [
      `event: tool\ndata: ${JSON.stringify({ phase: 'call', id: 'call_8', name: 'search_kb', args: '{"query":"pump"}' })}`,
      `event: tool\ndata: ${JSON.stringify({ phase: 'result', id: 'call_8', name: 'search_kb', summary: '3 hits', error: false, hits: pumpHits })}`,
      `event: done\ndata: ${JSON.stringify({ finishReason: 'stop', messageId: 'srv-8' })}`,
    ].join('\n\n') + '\n\n'
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(sse, { status: 200 }))
    await createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1', userMessageId: 'u8' }, { onContent: () => {}, onPart: () => {} })
    const part = { kind: 'tool_call' as const, id: 'call_8', name: 'search_kb', args: '{"query":"pump"}', status: 'ok' as const, result: '3 hits' }
    const message = { id: 'srv-8', role: 'assistant' as const, content: '', parentId: null, timestamp: at, parts: [part] }
    render(<ChatProvider adapter={adapterWith(null)} currentUser={user} navigation={nav}><GufiToolCommands part={part} message={message as never} /></ChatProvider>)
    expect(screen.getByRole('link', { name: 'site survey.docx' })).toBeInTheDocument()
    expect(screen.getByText('The pump house floods in spring.')).toBeInTheDocument()
  })

  it('a reply\'s finished calls fold into one row, GUFI tools with the rest, and their commands stay reachable', async () => {
    const parts = [
      ...Array.from({ length: 6 }, (_, i) => call(`s${i}`, 'search_kb', `{"query":"q${i}"}`, { gufi: [{ ...ran, command: `gufi_query /s${i}` }] })),
      ...Array.from({ length: 5 }, (_, i) => call(`r${i}`, 'read_kb_file', `{"path":"f${i}.md"}`)),
      call('l0', 'list_kb_dir', '{"path":"notes"}'),
      call('o0', 'read_original', '{"path":"f.pdf"}'),
    ]
    thread(stored(parts))
    const fold = await screen.findByRole('button', { name: /Ran 6 searches, read 5 files, listed 1 folder, ran 1 tool/ }, { timeout: 5000 })
    expect(screen.getAllByTestId('tool-rollup')).toHaveLength(1)
    // Nothing of the calls is drawn beside the folded row.
    expect(screen.queryByTestId('tool-call-group')).toBeNull()
    expect(screen.queryByRole('button', { name: /GUFI command/ })).toBeNull()
    await act(async () => { fireEvent.click(fold) })
    await act(async () => { fireEvent.click(await screen.findByRole('button', { name: /Searched for q3/ })) })
    await act(async () => { fireEvent.click(await screen.findByRole('button', { name: /GUFI command/ })) })
    await waitFor(() => expect(screen.getByText('gufi_query /s3')).toBeInTheDocument())
  })

  it('a running call and a failed one keep their own rows between folded ones', async () => {
    const ok = (id: string) => call(id, 'read_kb_file', `{"path":"${id}.md"}`)
    thread(stored([
      ok('a'), ok('b'),
      call('bad', 'search_kb', '{"query":"broken"}', { status: 'error', result: 'the index is locked', gufi: [{ ...ran, command: 'gufi_query /failed', exit: 1 }] }),
      ok('c'), ok('d'),
      call('live', 'query_corpus', '{"canned":"largest"}', { status: 'running', result: undefined }),
    ]))
    const failed = await screen.findByRole('button', { name: /Searched for broken/ }, { timeout: 5000 })
    expect(screen.getAllByTestId('tool-rollup')).toHaveLength(2)
    expect(screen.getByText(/the index is locked/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Querying the index: largest/ })).toBeInTheDocument()
    await act(async () => { fireEvent.click(failed) })
    // Open, the reason is still there, with the commands behind the failure.
    expect(await screen.findByText(/the index is locked/)).toBeInTheDocument()
    await act(async () => { fireEvent.click(await screen.findByRole('button', { name: /GUFI command/ })) })
    await waitFor(() => expect(screen.getByText('gufi_query /failed')).toBeInTheDocument())
  })

  it('a row of calls says what was done, and only what was tried where all of them failed', async () => {
    const bad = (id: string, name = 'list_kb_dir') => call(id, name, `{"path":"no/${id}"}`, { status: 'error', result: `no/${id} is not in Projects.` })
    const ok = (id: string, name = 'list_kb_dir') => call(id, name, `{"path":"${id}"}`)
    const text = async (parts: unknown[]) => {
      const { unmount } = thread(stored(parts))
      const row = await screen.findByTestId('tool-call-group', undefined, { timeout: 5000 })
      const said = row.querySelector('button')?.textContent?.replace(/^●?(?:Failed|Done)?/, '')
      unmount()
      return said
    }
    expect(await text([bad('a'), bad('b')])).toBe('Tried to list 2 folders · 2 failed')
    expect(await text([ok('a'), bad('b'), ok('c')])).toBe('Listed 2 folders · 1 failed')
    expect(await text([bad('a', 'read_kb_file'), bad('b', 'read_kb_file')])).toBe('Tried to read 2 files · 2 failed')
    expect(await text([bad('a', 'search_kb'), bad('b', 'search_kb')])).toBe('Tried 2 searches · 2 failed')
    expect(await text([bad('a', 'query_corpus'), bad('b', 'query_corpus')])).toBe('Tried 2 index queries · 2 failed')
    // The same in a piko chat, whose calls are named for the Studio's server.
    expect(await text([bad('a', 'mcp__studio__list_kb_dir'), bad('b', 'mcp__studio__list_kb_dir')])).toBe('Tried to list 2 folders · 2 failed')
  })

  it('names the GUFI tools only, and copes with arguments still streaming', () => {
    const part = (name: string, args: string, status: 'running' | 'ok' = 'running') => ({ kind: 'tool_call' as const, id: 'x', name, args, status })
    // A call still running is not in the past tense.
    expect(gufiToolPresentation(part('search_kb', '{"qu'))?.label).toBe('Searching')
    expect(gufiToolPresentation(part('search_kb', '{"text":"pumps"}'))?.label).toBe('Searching for pumps')
    expect(gufiToolPresentation(part('list_kb_dir', '{}'))?.label).toBe('Listing the top folder')
    expect(gufiToolPresentation(part('read_kb_file', '{"path":"a.md"}'))?.label).toBe('Reading a.md')
    expect(gufiToolPresentation(part('search_kb', '{"text":"pumps"}', 'ok'))?.label).toBe('Searched for pumps')
    expect(gufiToolPresentation(part('list_kb_dir', '{}', 'ok'))?.label).toBe('Listed the top folder')
    expect(gufiToolPresentation(part('read_kb_file', '{"path":"a.md"}', 'ok'))?.label).toBe('Read a.md')
    expect(gufiToolPresentation(part('search_kb', '{}'))?.group?.(2)).toBe('Ran 2 searches')
    expect(gufiToolPresentation(part('read_original', '{}'))).toBeUndefined()
    // piko's calls of the Studio's tools read as the Studio's own.
    expect(gufiToolPresentation(part('mcp__studio__search_kb', '{"text":"pumps"}'))?.label).toBe('Searching for pumps')
  })

  it('gives show_in_viewer words, not its raw call, in the Studio\'s chat and through piko', () => {
    const part = (name: string, args: string, status: 'running' | 'ok', result?: string) => ({ kind: 'tool_call' as const, id: 'x', name, args, status, result })
    const args = '{"kind":"file","target":"letters/survey-03.pdf"}'
    for (const name of ['show_in_viewer', 'mcp__studio__show_in_viewer', 'mcp__studio-relay__show_in_viewer']) {
      expect(gufiToolPresentation(part(name, args, 'running'))?.label).toBe('Opening survey-03.pdf')
      expect(gufiToolPresentation(part(name, args, 'ok'))?.label).toBe('Opened survey-03.pdf')
    }
    expect(gufiToolPresentation(part('show_in_viewer', '{"kind":"workflow_dag","target":"mesh"}', 'running'))?.label).toBe('Opening the mesh diagram')
    expect(gufiToolPresentation(part('show_in_viewer', '{"kind":"fi', 'running'))?.label).toBe('Opening a file')
    // A chat from before keeps the summary of its day: the file was shown.
    // The forms the server stores now are in showInViewerRows.test.tsx.
    expect(gufiToolPresentation(part('show_in_viewer', args, 'ok', 'inline page + link for letters/survey-03.pdf in Papers'))?.label).toBe('Opened survey-03.pdf')
    expect(gufiToolPresentation(part('show_in_viewer', args, 'ok'))?.group?.(3)).toBe('Opened 3 files')
  })
})

describe('a command as the page shows it', () => {
  const hex = 'ab12'.repeat(768)
  const q = "'\\''"
  const quoted = `gufi_query -I 'CREATE TABLE qv (pat TEXT, qe BLOB);' -E 'INSERT INTO qv VALUES (${q}m${q}, X${q}${hex}${q}), (${q}n${q}, X${q}${hex}${q});' /ix`
  const heredoc = `gufi_sqlite3 <<'SQL'\nCREATE TABLE temp.qo AS SELECT X'${hex}' AS qe;\nSQL`

  it('shortens each query vector, inside shell quotes or a here-document, and reads the quotes as SQL', () => {
    const shown = shownCommand(quoted)
    expect(shown.vectors).toBe(2)
    expect(shown.quotes).toBe(true)
    expect(shown.text).toBe(`gufi_query -I 'CREATE TABLE qv (pat TEXT, qe BLOB);' -E 'INSERT INTO qv VALUES ('m', X'ab12ab12…' (384-value query vector)), ('n', X'ab12ab12…' (384-value query vector));' /ix`)
    expect(shownCommand(heredoc).text).toBe(`gufi_sqlite3 <<'SQL'\nCREATE TABLE temp.qo AS SELECT X'ab12ab12…' (384-value query vector) AS qe;\nSQL`)
  })

  it('leaves a command with nothing to shorten alone, and a short blob too', () => {
    expect(shownCommand("gufi_query -E 'SELECT 1;' /ix")).toEqual({ text: "gufi_query -E 'SELECT 1;' /ix", vectors: 0, quotes: false })
    expect(shownCommand("gufi_query -E 'SELECT X;' X'ab12'").vectors).toBe(0)
    expect(shownCommand(`x X'${'ab'.repeat(33)}'`).text).toBe(`x X'abababab…' (33-byte value)`)
  })

  it('says what it changed, once, and nothing where it changed nothing', () => {
    expect(shownNote([quoted, heredoc])).toBe('Query vectors are shortened on screen and shell quote escapes left out. Copy has the full command.')
    expect(shownNote([heredoc])).toBe('Query vectors are shortened on screen. Copy has the full command.')
    expect(shownNote([`a 'b${q}c'`])).toBe('Shell quote escapes are left out on screen. Copy has the command as it runs.')
    expect(shownNote(['gufi_query /ix'])).toBeNull()
  })

  it('shows the short form with one note, and Copy gives the whole command', async () => {
    const writeText = vi.fn(async () => {})
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    render(<GufiCommands commands={[{ ...ran, command: quoted }, { ...ran, command: heredoc }]} />)
    fireEvent.click(screen.getByRole('button', { name: /GUFI commands \(2\)/ }))
    expect(document.body.textContent).not.toContain(hex)
    expect(screen.getAllByText(/384-value query vector/)).toHaveLength(2)
    expect(screen.getAllByText(/Copy has the full command/)).toHaveLength(1)
    await act(async () => { fireEvent.click(screen.getAllByRole('button', { name: /Copy GUFI command/ })[0]) })
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(quoted))
  })
})
