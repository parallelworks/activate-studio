import { readFileSync } from 'node:fs'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, ChatThread, type ChatAdapter } from '@parallelworks/ui/ai'
import { commandFailure } from '../src/pwcode/commandFailure'
import { PWCODE_TOOL_FOOTERS } from '../src/pwcode/session/toolFooters'
import { CODE_CHAT_CONFIG } from '../src/code/CodePage'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { forgetChat } from '../src/chatRecord'

// A shell command that failed says why under its row: its exit code first,
// then the last lines it wrote to STDERR, or of its output; never the first
// line of a long output, nor piko's "[output truncated]". The results are
// those a real piko gave (built from its source, with a model of the test's
// own), rebuilt here byte for byte.

vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const seq = (n: number) => Array.from({ length: n }, (_, i) => `${i + 1}\n`).join('')
const SANDBOX = '(OS sandbox selected: landlock: file creation, removal and content writes limited to allowed folders; metadata and protected paths within those folders not locked; pw state not hidden; new sockets blocked)'

// seq 1 1200; echo last line; exit 3
const SEQ_1200 = `${seq(1200)}last line\n\nExit code: 3`
// The same in a sandboxed mode: piko's note before the exit code.
const SEQ_1200_SANDBOXED = `${seq(1200)}last line\n\n${SANDBOX}\nExit code: 3`
// seq 1 20000; echo last line; exit 4: piko keeps the first 100 KB of the
// output, then cuts the result over 50 KB in its middle.
const SEQ_20000 = (() => {
  const full = `[output truncated]\n${`${seq(20000)}last line\n`.slice(0, 102400)}\nExit code: 4`
  return `${full.slice(0, 25502)}\n\n... 51428 bytes omitted ...\n\n${full.slice(25502 + 51428)}\n\n... output truncated to 50KB ...\n\nFull output saved to: /home/alex/.local/state/piko/code-tool-output/tool-3656197958.txt\nUse ReadFile with offset/limit to inspect it.`
})()
// seq 1 3000; echo 'make: *** [all] Error 2' >&2; exit 2
const BUILD = `${seq(3000)}\nSTDERR:\nmake: *** [all] Error 2\n\nExit code: 2`
// echo starting; ls /nonexistent-folder
const LS = "starting\n\nSTDERR:\nls: cannot access '/nonexistent-folder': No such file or directory\n\nExit code: 2"
// What the Studio kept of a failed command's result in a chat before it
// kept the end: its first 4,000 characters, without the exit code.
const KEPT_START = SEQ_1200.slice(0, 4000)

describe('why a command failed', () => {
  it('gives the exit code and the last lines of the output', () => {
    expect(commandFailure(SEQ_1200)).toEqual({ code: 3, lines: ['1197', '1198', '1199', '1200', 'last line'] })
    expect(commandFailure(SEQ_1200_SANDBOXED)).toEqual({ code: 3, lines: ['1197', '1198', '1199', '1200', 'last line'] })
  })

  it('gives the last lines of STDERR where the command wrote there', () => {
    expect(commandFailure(BUILD)).toEqual({ code: 2, lines: ['make: *** [all] Error 2'] })
    expect(commandFailure(LS)).toEqual({ code: 2, lines: ["ls: cannot access '/nonexistent-folder': No such file or directory"] })
    expect(commandFailure(`STDERR:\ntoo many arguments\n\n${SANDBOX}\nExit code: 1`)).toEqual({ code: 1, lines: ['too many arguments'] })
  })

  it('gives no lines from an output piko kept only the start of, and the code past its cut', () => {
    expect(commandFailure(SEQ_20000)).toEqual({ code: 4, lines: [] })
    expect(commandFailure(`[output truncated]\n${seq(40)}\n[stderr truncated]\nSTDERR:\n${seq(9)}\nExit code: 1`)).toEqual({ code: 1, lines: [] })
  })

  it('gives the end of an output piko cut only in its middle', () => {
    const cut = `${seq(9000).slice(0, 25000)}\n\n... 9000 bytes omitted ...\n\n${seq(9000).slice(-25000)}\nExit code: 2\n\n... output truncated to 50KB ...\n\nUse a narrower tool call to inspect the omitted content.`
    expect(commandFailure(cut)).toEqual({ code: 2, lines: ['8996', '8997', '8998', '8999', '9000'] })
  })

  it('says only that it ended with an error where the code was not kept', () => {
    expect(commandFailure(KEPT_START)).toEqual({ code: null, lines: [] })
  })

  it('reads nothing into a short result without an exit code', () => {
    expect(commandFailure('Exit code: 3')).toEqual({ code: 3, lines: [] })
    expect(commandFailure('Error: read-only mode allows only non-mutating shell commands (file write with touch)')).toBeNull()
    expect(commandFailure('Error: printed by a command that went through\n')).toBeNull()
    expect(commandFailure('')).toBeNull()
  })
})

// The rules FailedCommand.css adds, as the app has them.
beforeAll(() => {
  const style = document.createElement('style')
  style.textContent = readFileSync('src/pwcode/session/FailedCommand.css', 'utf8')
  document.head.append(style)
  if (!Element.prototype.scrollTo) Element.prototype.scrollTo = function scrollTo() {}
})

/** The words a person sees in el: none of a part left out. */
function seen(el: Element): string {
  if (getComputedStyle(el).display === 'none') return ''
  return [...el.childNodes].map(n => (n.nodeType === Node.TEXT_NODE ? n.textContent ?? '' : n instanceof Element ? seen(n) : '')).join('')
}
const rowOf = (command: string) => screen.getAllByTestId('tool-call-part').find(r => r.textContent?.includes(command))!

const at = '2026-12-30T09:30:05.000Z'
const step = (id: string, command: string, result: string, status = 'error') => ({ kind: 'tool_call', id, name: 'Bash', args: JSON.stringify({ command }), status, result })

describe('a failed command in a chat', () => {
  afterEach(() => cleanup())
  const adapterWith = (parts: unknown[]) => ({
    conversations: {
      list: async () => [], create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
      get: async () => ({
        id: 'c1', title: 'notes', activeBranchId: 'a1', createdAt: at, isOwner: true, canCollaborate: true,
        messages: [
          { id: 'u1', role: 'user', content: 'run them', parentId: null, timestamp: at },
          { id: 'a1', role: 'assistant', content: 'They failed.', parentId: 'u1', timestamp: at, model: 'piko · m', parts },
        ],
      }),
    },
    models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
    streamCompletion: async () => ({}),
  }) as unknown as ChatAdapter
  const chat = (parts: unknown[]) => render(
    <ChatProvider adapter={adapterWith(parts)} currentUser={{ id: 'u-alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} }}
      activeConversationId="c1" config={{ slots: { toolFooters: PWCODE_TOOL_FOOTERS } }}>
      <ChatThread conversationId="c1" />
    </ChatProvider>,
  )

  it('gives the exit code and the last lines, never the first line of a long output', async () => {
    chat([step('b1', 'seq 1 1200; echo last line; exit 3', SEQ_1200_SANDBOXED), step('b2', 'seq 1 20000; echo last line; exit 4', SEQ_20000), step('b3', 'make', BUILD)])
    await screen.findByText('They failed.', {}, { timeout: 5000 })
    await waitFor(() => expect(screen.getAllByTestId('command-failure')).toHaveLength(3))
    const long = seen(rowOf('seq 1 1200'))
    expect(long).toContain('Failed: exit code 3')
    expect(long).toContain('1200\nlast line')
    expect(long).not.toContain('Failed: 1')
    expect(long).not.toMatch(/^\s*1\n2\n/m)
    const cut = seen(rowOf('seq 1 20000'))
    expect(cut).toContain('Failed: exit code 4')
    expect(cut).not.toContain('[output truncated]')
    expect(seen(rowOf('make'))).toContain('Failed: exit code 2make: *** [all] Error 2')
  })

  it('says it ended with an error where the Studio kept only the start of the result', async () => {
    chat([step('b1', 'seq 1 1200; echo last line; exit 3', KEPT_START)])
    await screen.findByText('They failed.', {}, { timeout: 5000 })
    const row = seen(rowOf('seq 1 1200'))
    expect(row).toContain('Failed: the command ended with an error')
    expect(row).not.toContain('Failed: 1')
  })

  it('gives the exit code above the output of the step opened', async () => {
    chat([step('b1', 'seq 1 1200; echo last line; exit 3', SEQ_1200)])
    await screen.findByText('They failed.', {}, { timeout: 5000 })
    const row = rowOf('seq 1 1200')
    await act(async () => { fireEvent.click(within(row).getByRole('button', { expanded: false })) })
    await waitFor(() => expect(within(row).getByTestId('command-output')).toBeInTheDocument())
    expect(seen(within(row).getByTestId('command-failure'))).toBe('Failed: exit code 3')
    const panel = within(row).getByTestId('command-output').parentElement!
    expect(getComputedStyle(panel).order).toBe('2')
    expect(getComputedStyle(within(row).getByTestId('command-failure').parentElement!).order).toBe('1')
  })

  it('leaves a command that went through, and one the chat\'s mode refused, as they are', async () => {
    chat([step('b1', 'echo Error: fine', 'Error: fine\n', 'ok'), step('b2', 'touch x', 'Error: read-only mode allows only non-mutating shell commands (file write with touch)')])
    await screen.findByText('They failed.', {}, { timeout: 5000 })
    expect(screen.queryByTestId('command-failure')).toBeNull()
  })
})

// The Code page: a session opened again, its command folded into a run's
// line until the run is opened.
let sid = 's100'
const MODEL = 'inference-server/stand/coder'
const machine = { id: 'studio', name: 'This computer', kind: 'studio', status: 'online' }
const HISTORY = [
  { kind: 'user', text: 'count', messageId: 'm1', turnId: 't1' },
  { kind: 'tool_call', toolName: 'Bash', toolArgs: '{"command":"seq 1 1200; echo last line; exit 3"}', callId: 'call_1', replyId: 'm1', turnId: 't1' },
  { kind: 'tool_result', text: SEQ_1200, callId: 'call_1', replyId: 'm1', turnId: 't1' },
  { kind: 'assistant', text: 'The count failed.', replyId: 'm1', turnId: 't1' },
  { kind: 'turn_end', turnId: 't1', turnEnd: { durationMs: 1000, endedAt: at } },
]

function studio() {
  vi.stubGlobal('WebSocket', class extends EventTarget { readyState = 0; send() {} close() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    const detail = { id: sid, machineId: 'studio', workspace: '/home/alex/notes', model: MODEL, status: 'idle', permissionMode: 'bypass-permissions', createdAt: at, updatedAt: at, messages: 1, lastSeq: 3, history: HISTORY }
    switch (path) {
      case '/api/piko/models': return json({ models: [{ id: MODEL, endpoint: 'stand', host: '127.0.0.1:7790', ours: true }], failed: [] })
      case '/api/code/sessions': return json({ machines: [machine], sessions: [{ machineId: 'studio', id: sid, name: 'notes', status: 'idle', workspace: '/home/alex/notes', model: MODEL, createdAt: at, updatedAt: at, messageCount: 1 }] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case `/api/code/machines/studio/sessions/${sid}`: return json(detail)
      case `/api/code/machines/studio/sessions/${sid}/transcript`: return json({ tail: detail, from: 0, total: HISTORY.length })
    }
    return json({})
  }))
}

describe('a failed command on the Code page', () => {
  beforeEach(() => { sid = `s${Number(sid.slice(1)) + 1}`; localStorage.clear(); forgetChat('c1'); studio() })
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })

  it('gives the exit code and the last lines in the run opened', async () => {
    const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
    render(
      <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ push: () => {}, replace: () => {} } as never} config={CODE_CHAT_CONFIG}>
        <PWCodeSession machine="studio" sessionId={sid} username="alex" />
      </ChatProvider>,
    )
    await screen.findByText('The count failed.', {}, { timeout: 5000 })
    const run = await screen.findByTestId('tool-rollup', {}, { timeout: 5000 })
    expect(run).toHaveTextContent('1 failed')
    if (!screen.queryByTestId('command-failure')) await act(async () => { fireEvent.click(within(run).getAllByRole('button')[0]) })
    const why = await screen.findByTestId('command-failure', {}, { timeout: 5000 })
    expect(seen(why)).toContain('Failed: exit code 3')
    expect(seen(why)).toContain('1200\nlast line')
    expect(seen(why.closest('[data-testid="tool-call-part"]')!)).not.toContain('Failed: 1')
  }, 20000)
})
