import { describe, expect, it } from 'vitest'
import { markNotes } from '../src/adapter'
import { RECOVERED_NOTE } from '../src/recoveredSteps'

// Calls stored as ok before the server marked a refusal failed: the
// Studio's own row keeps the summary "error", piko's keeps the text
// "Tool error: ...". Opened again, each is failed, as an edit that said it
// failed always was, and a call that went through stays ok.
const part = (id: string, name: string, status: string, result: string, path = 'a.md') =>
  ({ kind: 'tool_call', id, name, args: JSON.stringify({ path, library: 'ext-ro' }), status, result })

describe('a stored call the tool refused with an error', () => {
  it('is failed when the chat is opened again', () => {
    const chat = markNotes({ messages: [{ id: 'a1', content: 'Done.', parts: [
      part('r1', 'rename_kb_file', 'ok', 'error'),
      part('m1', 'mcp__studio__move_kb_files', 'ok', 'Tool error: ext-ro is read only here.', 'b.md'),
      part('e1', 'edit_kb_file', 'error', 'error', 'c.md'),
      part('l1', 'list_kb_dir', 'ok', '3 entries', ''),
      part('w1', 'write_kb_file', 'ok', 'wrote notes/error.md', 'notes/error.md'),
    ] }] })
    const status = Object.fromEntries(chat.messages[0]!.parts!.map(p => [p.id, p.status]))
    expect(status).toEqual({ r1: 'error', m1: 'error', e1: 'error', l1: 'ok', w1: 'ok' })
  })

  it('is folded as any failed step is when a later call on the same file went through', () => {
    const chat = markNotes({ messages: [{ id: 'a1', content: 'Done.', parts: [
      part('r1', 'rename_kb_file', 'ok', 'error'),
      part('r2', 'rename_kb_file', 'ok', 'renamed a.md'),
    ] }] })
    expect(chat.messages[0]!.parts![0]).toMatchObject({ status: 'ok', result: `${RECOVERED_NOTE}error` })
  })
})
