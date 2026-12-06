import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { EditorView } from '@codemirror/view'
import { Viewer } from '../src/components/Viewer'
import { Explorer } from '../src/components/Explorer'
import { FOLLOW_MS } from '../src/api'

// The open file is shown as it is now: Reload reads it again, and it is
// followed, so a change made by someone else, the assistant or a sync shows
// without a click. Under an edit the change is said and the text kept.

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })

interface Doc { text: string; mtime: number; ns: number }
/** A library with these files, which the test rewrites. */
function library(files: Record<string, Doc>) {
  const state = { files: new Map(Object.entries(files)), calls: [] as string[] }
  const ver = (s: string) => `v${[...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7)}`
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    state.calls.push(url)
    const u = new URL(url, 'http://x')
    const p = u.searchParams.get('path') ?? ''
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/kb/tree')) {
      const seen = new Map<string, unknown>()
      for (const [k, d] of state.files) {
        if (p && !k.startsWith(`${p}/`)) continue
        const name = k.slice(p ? p.length + 1 : 0).split('/')[0]
        const path = p ? `${p}/${name}` : name
        seen.set(name, path === k
          ? { name, path, type: 'file', kind: 'text', size: d.text.length, mtime: d.mtime }
          : { name, path, type: 'dir', kind: 'dir', size: 0, mtime: 0 })
      }
      return json({ path: p, entries: [...seen.values()] })
    }
    const d = state.files.get(p)
    if (!d) return json({ error: 'no such file' }, 404)
    if (url.startsWith('/api/kb/stat')) return json({ type: 'file', size: d.text.length, mtime: d.mtime, ns: d.ns })
    if (url.startsWith('/api/kb/file')) return json({ path: p, kind: 'text', source: 'raw', content: d.text, size: d.text.length, mtime: d.mtime, truncated: false })
    if (url.startsWith('/api/kb/text') && (init?.method ?? 'GET') === 'GET') return json({ path: p, content: d.text, version: ver(d.text), size: d.text.length })
    return json({})
  }))
  return state
}

const asked = (calls: string[], route: string) => calls.filter(u => u.startsWith(route)).length
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
const md = () => document.querySelector('.md-body')?.textContent ?? ''

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  Element.prototype.scrollIntoView = () => {}
})
afterEach(() => { cleanup(); vi.useRealTimers(); vi.unstubAllGlobals() })

describe('the open file', () => {
  it('is read again by Reload, even rewritten within the same second at the same size', async () => {
    const lib = library({ 'notes/plan.md': { text: 'Ship on Monday', mtime: 10, ns: 10e9 } })
    render(<Viewer path="notes/plan.md" onDeleted={() => {}} />)
    await waitFor(() => expect(md()).toContain('Ship on Monday'))
    lib.files.set('notes/plan.md', { text: 'Ship on Friday', mtime: 10, ns: 10e9 })
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    await waitFor(() => expect(md()).toContain('Ship on Friday'))
  })

  it('follows a change made elsewhere, without a click, and reads nothing more while it stays the same', async () => {
    const lib = library({ 'notes/plan.md': { text: 'Ship on Monday', mtime: 10, ns: 10e9 } })
    render(<Viewer path="notes/plan.md" onDeleted={() => {}} />)
    await waitFor(() => expect(md()).toContain('Ship on Monday'))
    await tick(100)
    const reads = asked(lib.calls, '/api/kb/file')
    await tick(FOLLOW_MS * 3)
    expect(asked(lib.calls, '/api/kb/stat')).toBeGreaterThanOrEqual(3)
    expect(asked(lib.calls, '/api/kb/file')).toBe(reads)
    // Rewritten by the assistant: a new time.
    lib.files.set('notes/plan.md', { text: 'Ship on Tuesday', mtime: 20, ns: 20e9 })
    await tick(FOLLOW_MS)
    await waitFor(() => expect(md()).toContain('Ship on Tuesday'))
    // Rewritten again within that second, the same size: its time to the
    // nanosecond says so.
    lib.files.set('notes/plan.md', { text: 'Ship on Thursday', mtime: 20, ns: 20.5e9 })
    await tick(FOLLOW_MS)
    await waitFor(() => expect(md()).toContain('Ship on Thursday'))
    // Taken out.
    lib.files.delete('notes/plan.md')
    await tick(FOLLOW_MS)
    expect(await screen.findByText('This file was moved or deleted')).toBeTruthy()
  })

  it('changed under an edit, says so in a line and keeps the text typed', async () => {
    const lib = library({ 'notes/plan.md': { text: 'Ship on Monday', mtime: 10, ns: 10e9 } })
    render(<Viewer path="notes/plan.md" onDeleted={() => {}} onOpen={() => {}} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
    const area = await screen.findByRole('textbox', { name: /^Text of / })
    expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull()
    const view = EditorView.findFromDOM(area)!
    act(() => { view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: 'Mine' }, userEvent: 'input.type' }) })
    lib.files.set('notes/plan.md', { text: 'Theirs', mtime: 20, ns: 20e9 })
    await tick(FOLLOW_MS)
    expect(await screen.findByText(/This file was changed elsewhere after you opened it\. Your changes are kept; Save asks which to keep\./)).toBeTruthy()
    expect(view.state.doc.toString()).toBe('Mine')
    // Taken out as well.
    lib.files.delete('notes/plan.md')
    await tick(FOLLOW_MS)
    expect(await screen.findByText(/This file was moved or deleted after you opened it\./)).toBeTruthy()
    expect(view.state.doc.toString()).toBe('Mine')
  })
})

describe('the folder that holds the open file', () => {
  it('follows its listing: a file added there shows without a click', async () => {
    const lib = library({ 'notes/plan.md': { text: 'a', mtime: 10, ns: 10e9 } })
    const props = {
      onOpen() {}, onDirFocus() {}, rootLabel: 'Projects', emptyHint: '', multiSelected: new Set<string>(), onToggleMulti() {},
      onDropInto() {}, onSelectRange() {}, onMoveInto() {}, onCopyInto() {}, onLabel() {}, onContext() {},
      selectMode: false, showLabels: false, showHidden: false, tagsTick: 0, refreshTick: 0, reveal: null,
      dragKind: () => 'move' as const, dropKind: () => 'move' as const,
    }
    render(<Explorer {...props} selected="notes/plan.md" />)
    await waitFor(() => expect(document.querySelector('.tree-row[data-path="notes/plan.md"]')).not.toBeNull())
    lib.files.set('notes/issues.md', { text: 'b', mtime: 30, ns: 30e9 })
    await tick(FOLLOW_MS)
    await waitFor(() => expect(document.querySelector('.tree-row[data-path="notes/issues.md"]')).not.toBeNull())
    expect(lib.calls.filter(u => u.startsWith('/api/kb/tree?path=notes')).length).toBeGreaterThanOrEqual(2)
  })
})
