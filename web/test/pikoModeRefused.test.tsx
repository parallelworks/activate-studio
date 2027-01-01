import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { ChatProvider, ChatThread, PermissionPicker, type ChatAdapter } from '@parallelworks/ui/ai'
import { modeRefused } from '../src/pwcode/modeRefused'
import { PIKO_PERMISSION_WORDS } from '../src/pwcode/permissionWords'
import { PWCODE_TOOL_FOOTERS } from '../src/pwcode/session/toolFooters'

// A step piko refused because of the chat's own permission mode says so
// under the step, with a button that opens the chat's picker; the person
// picks, and nothing is sent by the button. Another failed step says
// nothing more. The results are piko's own words: those pw v8.6.0 (piko
// 0.17.0) gave in a real session, and the others in piko's source.

const at = '2026-12-30T09:30:05.000Z'
const READ_ONLY = 'Error: WriteFile is not available in read-only mode'
const READ_ONLY_SHELL = 'Error: read-only mode allows only non-mutating shell commands (file write with touch)'
const PLAN_FILE = 'Error: plan mode only allows edits to plan files (PLAN.md, plan.md, **/plans/**/*.md)'
const PLAN_TOOL = 'Error: NotebookEdit is not available in plan mode'
const PLAN_SHELL = 'Error: plan mode allows only non-mutating shell commands (output redirection)'
const STUDIO_TOOL = 'Error: mcp__studio__write_kb_file is not available in read-only mode'

describe('modeRefused', () => {
  it('reads the mode from piko\'s words, and nothing from another failure', () => {
    expect(modeRefused(READ_ONLY)).toBe('read-only')
    expect(modeRefused(READ_ONLY_SHELL)).toBe('read-only')
    expect(modeRefused(STUDIO_TOOL)).toBe('read-only')
    expect(modeRefused(PLAN_FILE)).toBe('plan')
    expect(modeRefused(PLAN_TOOL)).toBe('plan')
    expect(modeRefused(PLAN_SHELL)).toBe('plan')
    for (const other of [undefined, '', 'Error: open notes.txt: permission denied', 'Error: subagents not available in this mode',
      'Error: PermissionRequest hook denied WriteFile: not today', 'Wrote notes.txt. It is not available in read-only mode until saved.']) {
      expect(modeRefused(other)).toBeNull()
    }
  })
})

const adapterWith = (conversation: unknown) => ({
  conversations: {
    list: async () => [{ id: 'c1', title: 'notes', createdAt: at, updatedAt: at, isOwner: true, canCollaborate: true }],
    get: async () => conversation, create: async () => ({ id: 'c2' }), rename: async () => {}, remove: async () => {},
  },
  models: { list: async () => ({ models: [{ id: 'm', name: 'Model' }], unreachableSessions: [], providerIssues: [] }) },
  streamCompletion: async () => ({ content: '', messageId: 'x', toolCalls: [], finishReason: 'stop', model: 'm', reasoning: '', responsesOutput: [] }),
}) as unknown as ChatAdapter
const user = { id: 'u-alex', username: 'alex', name: 'Alex' } as never
const nav = { toConversation: () => {}, toNewChat: () => {} }
const stored = (parts: unknown[]) => ({
  id: 'c1', title: 'notes', activeBranchId: 'pwc-1', createdAt: at, isOwner: true, canCollaborate: true,
  messages: [
    { id: 'u1', role: 'user', content: 'please write notes.txt', parentId: null, timestamp: at },
    { id: 'pwc-1', role: 'assistant', content: 'I could not write it.', parentId: 'u1', timestamp: at, model: 'piko · m', parts },
  ],
})
const step = (id: string, name: string, result: string) => ({ kind: 'tool_call', id, name, args: '{"path":"notes.txt","content":"hello"}', status: 'error', result })

let picked: string[] = []
const chat = (parts: unknown[], mode = 'read-only', withPicker = true) => render(
  <ChatProvider adapter={adapterWith(stored(parts))} currentUser={user} navigation={nav} activeConversationId="c1"
    config={{ slots: { toolFooters: PWCODE_TOOL_FOOTERS }, strings: { permissions: PIKO_PERMISSION_WORDS } }}>
    <div className="chat-canvas">
      <ChatThread conversationId="c1" />
      {withPicker && <PermissionPicker mode={mode} ceiling="auto" accepted={['read-only', 'accept-edits', 'auto', 'plan']} onPick={m => picked.push(m)} />}
    </div>
  </ChatProvider>,
)

describe('a step the chat\'s mode refused', () => {
  beforeAll(() => {
    if (!Element.prototype.scrollTo) Element.prototype.scrollTo = function scrollTo() {}
    if (!globalThis.ResizeObserver) globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as never
  })
  afterEach(() => { cleanup(); picked = []; vi.restoreAllMocks() })

  it('says under the step that the chat reads only and nothing changed', async () => {
    chat([step('call_1', 'WriteFile', READ_ONLY)])
    const note = await screen.findByTestId('mode-refused', {}, { timeout: 5000 })
    expect(note).toHaveTextContent('Not run: this chat was set to Reads only, so nothing was changed.')
    expect(within(note).getByRole('button', { name: 'Change what piko may do' })).toBeInTheDocument()
  })

  it('opens the chat\'s picker, where the person picks; the button sends nothing', async () => {
    const fetches = vi.spyOn(globalThis, 'fetch')
    chat([step('call_1', 'WriteFile', READ_ONLY)])
    const button = await screen.findByRole('button', { name: 'Change what piko may do' }, { timeout: 5000 })
    expect(screen.queryByRole('listbox')).toBeNull()
    await act(async () => { fireEvent.click(button) })
    const list = await screen.findByRole('listbox')
    expect(within(list).getByRole('option', { name: /Reads only/ })).toHaveAttribute('aria-selected', 'true')
    expect(picked).toEqual([])
    expect(fetches).not.toHaveBeenCalled()
  })

  it('names Plans only for a step refused while planning, a shell command too', async () => {
    chat([step('call_1', 'WriteFile', PLAN_FILE), step('call_2', 'Bash', PLAN_SHELL)], 'plan')
    await waitFor(() => expect(screen.getAllByTestId('mode-refused')).toHaveLength(2), { timeout: 5000 })
    for (const note of screen.getAllByTestId('mode-refused')) expect(note).toHaveTextContent('Not run: this chat was set to Plans only, so nothing was changed.')
  })

  it('says nothing more under a step that failed for another reason', async () => {
    chat([step('call_1', 'WriteFile', 'Error: open notes.txt: permission denied'), { ...step('call_2', 'Bash', 'done'), status: 'ok' }])
    await screen.findByText('Error: open notes.txt: permission denied', {}, { timeout: 5000 })
    expect(screen.queryByTestId('mode-refused')).toBeNull()
  })

  it('has no button where the chat has no picker, such as a chat the person may only read', async () => {
    chat([step('call_1', 'WriteFile', READ_ONLY_SHELL)], 'read-only', false)
    expect(await screen.findByTestId('mode-refused', {}, { timeout: 5000 })).toHaveTextContent('Reads only')
    expect(screen.queryByRole('button', { name: 'Change what piko may do' })).toBeNull()
  })
})
