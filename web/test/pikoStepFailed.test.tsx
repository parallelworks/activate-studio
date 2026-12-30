import { readFileSync } from 'node:fs'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, ChatThread, type ChatAdapter } from '@parallelworks/ui/ai'
import { markNotes } from '../src/adapter'
import { pikoStepFailed, stepOutcome } from '../src/pwcode/stepFailed'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// A piko step that failed is drawn as failed, in piko's own words, and one
// that went through as done, though its file or its command's output begins
// with the word Error. piko sends no flag for a call of its own tools that
// failed: the results below are those a real piko gave, built from its
// source and run with a model of the test's own, word for word.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const FAILED: [string, string][] = [
  ['WriteFile', 'Error executing WriteFile: path is required'],
  ['EditFile', 'Error executing EditFile: path is required'],
  ['WriteFiles', 'Error: unknown tool "WriteFiles"'],
  ['ReadFile', 'Error executing ReadFile: open file: openat nofolder/x.txt: no such file or directory'],
  ['WriteFile', 'Error executing WriteFile: create directories: mkdir /w/keep.txt: not a directory'],
  ['EditFile', 'Error executing EditFile: read file: open /w/nofolder/x.txt: no such file or directory'],
  ['WriteFile', 'Error executing WriteFile: open /usr/lib/.denied.txt.pw-tmp-1781024418: permission denied'],
  ['ReadFile', 'Error executing ReadFile: open file: open /etc/shadow: permission denied'],
  ['WriteFile', 'Error executing WriteFile: open /w/ro/.x.txt.pw-tmp-647258019: read-only file system'],
  ['WriteFile', 'Error executing WriteFile: write /w/full/.x.txt.pw-tmp-1275768617: no space left on device'],
  ['EditFile', 'Error: old_string not found in file. Make sure the string matches exactly, including whitespace and indentation.'],
  ['EditFile', 'Error: old_string found 2 times in file. It must be unique. Provide more surrounding context to make it unique, or set replace_all to true.'],
  ['Bash', 'Exit code: 3'],
  ['Bash', "STDERR:\nls: cannot access '/nofolder': No such file or directory\n\nExit code: 2"],
  ['Bash', 'STDERR:\nbash: line 1: nosuchcommand: command not found\n\nExit code: 127'],
  ['Bash', 'Error executing Bash: command is required'],
  ['Bash', 'Error: invalid workdir "/w/nofolder": stat /w/nofolder: no such file or directory'],
  ['Bash', 'Exit code: -1'],
  ['WebFetch', 'Error fetching URL: Get "http://192.0.2.4:9/": dial tcp 192.0.2.4:9: connect: connection refused'],
  ['WebFetch', 'HTTP 404: 404 File not found'],
  ['WebFetch', 'Error executing WebFetch: url must start with http:// or https://'],
  ['GrepSearch', 'ripgrep error (exit 2): rg: regex parse error:\n    (?:()\n    ^\nerror: unclosed group\n'],
  ['GrepSearch', 'ripgrep error (exit 2): rg: /w/nofolder: No such file or directory (os error 2)\n'],
]
const WENT_THROUGH: [string, string][] = [
  ['WriteFile', 'Wrote 39 bytes to /w/err.txt'],
  ['ReadFile', "     1\tError: this line is the file's content\n"],
  ['Bash', 'Error: printed by a command that succeeded\n'],
  ['Bash', 'Error: printed by a command that succeeded\n\n(OS sandbox selected: landlock: file creation, removal and content writes limited to allowed folders; metadata and protected paths within those folders not locked; pw state not hidden; new sockets blocked)'],
  ['Bash', 'Error: printed with no line end\n(OS sandbox selected: landlock: file creation, removal and content writes limited to allowed folders; metadata and protected paths within those folders not locked; pw state not hidden; new sockets blocked)'],
  ['Bash', "Error: this line is the file's content\n"],
  ['Bash', 'Error: one\nError: two\n'],
  ['Bash', 'STDERR:\nError: on stderr\n'],
  ['Bash', 'Error executing WriteFile: path is required\n'],
  ['Bash', '(no output)'],
  ['WebFetch', 'HTTP 200\n\nError: served by the page\n'],
  ['GrepSearch', 'Found 1 file\nerr.txt'],
  ['EditFile', 'Edited /w/err.txt: replaced 1 occurrence(s)'],
  ['ReadFile', '     1\tError executing nothing: this is text\n'],
  ['GlobSearch', 'No files matched the pattern.'],
]

// A command's result as piko gives one over its 50 KB limit (pw v8.6.0 and
// piko's source, for 100 KB of output): its head, what was left out, its
// tail with the exit code, and piko's notice after it.
const cutByPiko = (first: string, last: string, notice = 'Full output saved to: /home/alex/.local/state/pw/code-tool-output/tool-2948216665.txt\nUse ReadFile with offset/limit to inspect it.') => {
  const lines = 'x\n'.repeat(12000)
  return `${first}\n${lines}\n\n... 48931 bytes omitted ...\n\n${lines}${last}\n\n... output truncated to 50KB ...\n\n${notice}`
}
const BUILD_FAILED = cutByPiko('Error: build failed', '\n\nExit code: 2')
/** What the Studio keeps of a step's result in a chat: its first 4,000 characters. */
const kept = (result: string) => Array.from(result).slice(0, 4000).join('')

describe("piko's words for a step", () => {
  it.each(FAILED)('%s %j failed', (name, result) => { expect(pikoStepFailed(name, result)).toBe(true) })
  it.each(WENT_THROUGH)('%s %j went through', (name, result) => { expect(pikoStepFailed(name, result)).toBe(false) })

  it('reads the exit code piko keeps before its notice on a result it cut', () => {
    expect(pikoStepFailed('Bash', BUILD_FAILED)).toBe(true)
    expect(pikoStepFailed('Bash', cutByPiko('compiling', '\n\nExit code: 1', 'Use a narrower tool call to inspect the omitted content.'))).toBe(true)
    expect(pikoStepFailed('Bash', cutByPiko('Error: build log follows', 'done\n'))).toBe(false)
  })

  it('never takes the red from a command whose result may have been cut', () => {
    const step = (result: string, status = 'error') => ({ kind: 'tool_call', name: 'Bash', status, result })
    expect(stepOutcome(step(BUILD_FAILED))).toBeNull()
    expect(stepOutcome(step(kept(BUILD_FAILED)))).toBeNull()
    const short = 'Error: build failed\n' + 'x\n'.repeat(5000) + '\nExit code: 2'
    expect(stepOutcome(step(kept(short)))).toBeNull()
    expect(stepOutcome(step(BUILD_FAILED, 'ok'))).toBe('error')
    expect(stepOutcome(step('Error: printed by a command that succeeded\n'))).toBe('ok')
  })

  it('leaves a call that did not run as it is drawn: declined, or stopped', () => {
    for (const result of ['Error: user denied WriteFile: not now', 'Error: user denied Bash: not now\nuse the other folder',
      "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file).",
      'The user interrupted Bash before it finished.']) {
      for (const [name, status] of [['WriteFile', 'ok'], ['Bash', 'ok'], ['Bash', 'error']]) {
        expect(stepOutcome({ kind: 'tool_call', name, status, result }), `${name} ${status} ${result}`).toBeNull()
      }
    }
  })
})

const at = '2026-12-30T09:30:05.000Z'
const WRITE_ARGS = '{"file_path":"/home/alex/notes/plan.txt","content":"written by the model\\n"}'
const ECHO_ARGS = '{"command":"echo \'Error: printed by a command that succeeded\'"}'
const WROTE = 'Error executing WriteFile: path is required'
const ECHOED = 'Error: printed by a command that succeeded\n'

// The rule stepFailed.css adds, as the app has it.
beforeAll(() => {
  const style = document.createElement('style')
  style.textContent = readFileSync('src/pwcode/stepFailed.css', 'utf8')
  document.head.append(style)
  if (!Element.prototype.scrollTo) Element.prototype.scrollTo = function scrollTo() {}
})

/** The words a person sees in el: none of a part left out. */
function seen(el: Element): string {
  if (getComputedStyle(el).display === 'none') return ''
  return [...el.childNodes].map(n => (n.nodeType === Node.TEXT_NODE ? n.textContent ?? '' : n instanceof Element ? seen(n) : '')).join('')
}

/** Each step's row: its tool, what its dot says, and the words seen in it. */
function rows() {
  return screen.queryAllByTestId('tool-call-part').map(row => ({
    tool: row.querySelector('.font-semibold')?.textContent,
    dot: row.querySelector('.sr-only')?.textContent,
    text: seen(row),
  }))
}

/** How the one command is drawn: on a row of its own, or folded into a
 *  run's line, which counts the commands that failed. */
function command() {
  const row = rows().find(r => r.tool === 'Bash')
  if (row) return row.dot === 'Failed' ? 'failed' : 'done'
  const run = screen.queryByTestId('tool-rollup')?.textContent ?? ''
  return /Ran 1 shell command/.test(run) ? (/1 failed/.test(run) ? 'failed' : 'done') : null
}

/** The failed write is red with piko's words, without "Wrote" or its
 *  content drawn as written; the command that printed Error is done, on a
 *  row of its own or folded with the steps that went through. */
async function expectDrawnRight() {
  await waitFor(() => expect(rows()[0]?.dot).toBe('Failed'), { timeout: 5000 })
  const write = rows()[0]
  expect(write.tool).toBe('Write')
  expect(write.text).toContain(WROTE)
  expect(write.text).not.toMatch(/Wrote \d+ line/)
  expect(write.text).not.toContain('written by the model')
  const echo = rows()[1]
  if (echo) expect(echo).toMatchObject({ tool: 'Bash', dot: 'Done' })
  else expect(screen.getByTestId('tool-rollup')).toHaveTextContent(/^●Ran 1 shell command$/)
  expect(screen.queryByTestId('failed-output')).toBeNull()
}

describe('the Studio chat, opened again', () => {
  afterEach(() => cleanup())
  const adapterWith = (conversation: unknown) => ({
    conversations: {
      list: async () => [{ id: 'c1', title: 'notes', createdAt: at, updatedAt: at, isOwner: true, canCollaborate: true }],
      get: async () => conversation, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
    },
    models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
    streamCompletion: async () => ({ content: '', messageId: 'x', toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] }),
  }) as unknown as ChatAdapter
  // As the Studio saved them before: the write ok, the command failed.
  const saved = () => markNotes({
    id: 'c1', title: 'notes', activeBranchId: 'pwc-1', createdAt: at, isOwner: true, canCollaborate: true,
    messages: [
      { id: 'u1', role: 'user', content: 'write plan.txt', parentId: null, timestamp: at },
      { id: 'pwc-1', role: 'assistant', content: 'WriteFile said it failed.', parentId: 'u1', timestamp: at, model: 'piko · m', parts: [
        { kind: 'tool_call', id: 'call_1', name: 'WriteFile', args: WRITE_ARGS, status: 'ok', result: WROTE },
        { kind: 'tool_call', id: 'call_2', name: 'Bash', args: ECHO_ARGS, status: 'error', result: ECHOED },
      ] },
    ],
  })

  it('keeps a failed command red whose result the Studio kept only the start of', async () => {
    render(
      <ChatProvider adapter={adapterWith(markNotes({
        id: 'c1', title: 'notes', activeBranchId: 'pwc-1', createdAt: at, isOwner: true, canCollaborate: true,
        messages: [
          { id: 'u1', role: 'user', content: 'build it', parentId: null, timestamp: at },
          { id: 'pwc-1', role: 'assistant', content: 'It failed.', parentId: 'u1', timestamp: at, model: 'piko · m', parts: [
            { kind: 'tool_call', id: 'call_1', name: 'Bash', args: '{"command":"make"}', status: 'error', result: kept(BUILD_FAILED) },
          ] },
        ],
      }))} currentUser={{ id: 'u', username: 'alex', name: 'Alex' } as never}
        navigation={{ toConversation: () => {}, toNewChat: () => {} }} activeConversationId="c1">
        <ChatThread conversationId="c1" />
      </ChatProvider>,
    )
    await waitFor(() => expect(command()).toBe('failed'), { timeout: 5000 })
  })

  it('draws the failed write as failed and the command that printed Error as done', async () => {
    render(
      <ChatProvider adapter={adapterWith(saved())} currentUser={{ id: 'u', username: 'alex', name: 'Alex' } as never}
        navigation={{ toConversation: () => {}, toNewChat: () => {} }} activeConversationId="c1">
        <ChatThread conversationId="c1" />
      </ChatProvider>,
    )
    await expectDrawnRight()
  })
})

const MODEL = 'inference-server/stand/bed-coder'
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
let sid = 's0'
const HELLO = [
  { kind: 'user', text: 'Say hello', messageId: 'm1', turnId: 't1' },
  { kind: 'assistant', text: 'Hello from the model.', replyId: 'm1', turnId: 't1' },
  { kind: 'turn_end', turnId: 't1', turnEnd: { durationMs: 1000, endedAt: at } },
]
const STEPS = [
  { kind: 'user', text: 'write plan.txt', messageId: 'm2', turnId: 't2' },
  { kind: 'tool_call', toolName: 'WriteFile', toolArgs: WRITE_ARGS, callId: 'call_1', replyId: 'm2', turnId: 't2' },
  { kind: 'tool_result', text: WROTE, callId: 'call_1', replyId: 'm2', turnId: 't2' },
  { kind: 'tool_call', toolName: 'Bash', toolArgs: ECHO_ARGS, callId: 'call_2', replyId: 'm2', turnId: 't2' },
  { kind: 'tool_result', text: ECHOED, callId: 'call_2', replyId: 'm2', turnId: 't2' },
  { kind: 'assistant', text: 'WriteFile said it failed.', replyId: 'm2', turnId: 't2' },
  { kind: 'turn_end', turnId: 't2', turnEnd: { durationMs: 1000, endedAt: at } },
]
let detail: Record<string, unknown>
const detailOf = (history: unknown[]) => ({
  id: sid, machineId: 'studio', workspace: '/home/alex/notes', model: MODEL, status: 'idle', permissionMode: 'bypass-permissions',
  createdAt: at, updatedAt: at, messages: history.filter(h => (h as { kind: string }).kind === 'user').length, lastSeq: 3, history,
})

const feeds: FakeSocket[] = []
class FakeSocket extends EventTarget {
  static readonly CONNECTING = 0; static readonly OPEN = 1; static readonly CLOSING = 2; static readonly CLOSED = 3
  readyState = 0
  url: string
  onopen: ((e: Event) => void) | null = null
  onclose: ((e: Event) => void) | null = null
  onmessage: ((e: Event) => void) | null = null
  onerror: ((e: Event) => void) | null = null
  constructor(url: string) {
    super()
    this.url = url
    feeds.push(this)
    setTimeout(() => { if (this.readyState === 0) { this.readyState = 1; this.fire(new Event('open')) } }, 5)
  }
  private fire(e: Event) {
    this.dispatchEvent(e)
    const h = (this as unknown as Record<string, ((e: Event) => void) | null>)[`on${e.type}`]
    h?.call(this, e)
  }
  say(ev: Record<string, unknown>) { this.fire(new MessageEvent('message', { data: JSON.stringify(ev) })) }
  send() {}
  close() { if (this.readyState === 3) return; this.readyState = 3; this.fire(Object.assign(new Event('close'), { code: 1000, reason: '', wasClean: true })) }
}

function studio() {
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const listed = { machineId: 'studio', id: sid, name: 'notes', status: 'idle', workspace: '/home/alex/notes', model: MODEL, createdAt: at, updatedAt: at, messageCount: 1 }
    switch (path) {
      case '/api/piko/models': return json({ models: [{ id: MODEL, endpoint: 'stand', host: '127.0.0.1:7790', ours: true }], failed: [] })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [listed] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case `/api/code/machines/studio/sessions/${sid}`: return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`: return json({ tail: detail, from: 0, total: (detail.history as unknown[]).length })
    }
    return json({})
  }))
}

describe('the Code page', () => {
  beforeEach(() => { sid = `s${Number(sid.slice(1)) + 1}`; localStorage.clear(); forgetChat('c1'); feeds.length = 0; studio() })
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })
  const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
  const view = () => (
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ push: () => {}, replace: () => {} } as never}>
      <PWCodeSession machine="studio" sessionId={sid} username="alex" />
    </ChatProvider>
  )

  it('draws them so when the session is opened again', async () => {
    detail = detailOf([...HELLO, ...STEPS])
    render(view())
    await screen.findByText('WriteFile said it failed.', {}, { timeout: 5000 })
    await expectDrawnRight()
  }, 20000)

  it('draws them so while the turn runs', async () => {
    detail = detailOf(HELLO)
    render(view())
    await screen.findByText('Hello from the model.', {}, { timeout: 5000 })
    await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes(`/sessions/${sid}`))).toBe(true), { timeout: 5000 })
    const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
    let seq = 3
    const say = (ev: Record<string, unknown>) => act(async () => { feed.say({ seq: ++seq, turnId: 't2', ...ev }); await new Promise(r => setTimeout(r, 40)) })
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'write plan.txt', messageId: 'm2' })
    // As piko sends them: no isError for its own tools.
    await say({ type: 'tool_start', name: 'WriteFile', args: WRITE_ARGS, callId: 'call_1' })
    await say({ type: 'tool_end', name: 'WriteFile', result: WROTE, callId: 'call_1' })
    await say({ type: 'tool_start', name: 'Bash', args: ECHO_ARGS, callId: 'call_2' })
    await say({ type: 'tool_end', name: 'Bash', result: ECHOED, callId: 'call_2' })
    await expectDrawnRight()
    expect(within(document.body).queryByText('Hello from the model.')).toBeInTheDocument()
  }, 20000)

  const BUILD = [
    { kind: 'user', text: 'build it', messageId: 'm2', turnId: 't2' },
    { kind: 'tool_call', toolName: 'Bash', toolArgs: '{"command":"make"}', callId: 'call_1', replyId: 'm2', turnId: 't2' },
    { kind: 'tool_result', text: BUILD_FAILED, callId: 'call_1', replyId: 'm2', turnId: 't2' },
    { kind: 'assistant', text: 'The build failed.', replyId: 'm2', turnId: 't2' },
    { kind: 'turn_end', turnId: 't2', turnEnd: { durationMs: 1000, endedAt: at } },
  ]

  it('keeps a failed command red whose output piko cut, opened again', async () => {
    detail = detailOf([...HELLO, ...BUILD])
    render(view())
    await screen.findByText('The build failed.', {}, { timeout: 5000 })
    await waitFor(() => expect(command()).toBe('failed'), { timeout: 5000 })
  }, 20000)

  it('keeps a failed command red whose output piko cut, while the turn runs', async () => {
    detail = detailOf(HELLO)
    render(view())
    await screen.findByText('Hello from the model.', {}, { timeout: 5000 })
    await waitFor(() => expect(feeds.some(f => f.readyState === 1 && f.url.includes(`/sessions/${sid}`))).toBe(true), { timeout: 5000 })
    const feed = feeds.filter(f => f.url.includes(`/sessions/${sid}`)).at(-1)!
    let seq = 3
    const say = (ev: Record<string, unknown>) => act(async () => { feed.say({ seq: ++seq, turnId: 't2', ...ev }); await new Promise(r => setTimeout(r, 40)) })
    await say({ type: 'turn_start' })
    await say({ type: 'user_message', content: 'build it', messageId: 'm2' })
    await say({ type: 'tool_start', name: 'Bash', args: '{"command":"make"}', callId: 'call_1' })
    await say({ type: 'tool_end', name: 'Bash', result: BUILD_FAILED, callId: 'call_1' })
    await waitFor(() => expect(command()).toBe('failed'), { timeout: 5000 })
  }, 20000)
})
