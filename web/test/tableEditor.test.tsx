import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useCallback, useState } from 'react'
import type { Display } from '../src/App'
import { LibraryView } from '../src/views/LibraryView'
import { FOLLOW_MS, setLibrary } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { resetTransfersProbe } from '../src/transferApi'
import { textIndexingForTests } from '../src/transfers'
import { leaveUnsaved } from '../src/unsaved'

// A CSV or TSV file edited as a table, a new table, and a Markdown file's
// task list boxes ticked: each saved over the version shown, as the text
// editor saves.

const lib = (id: string, label: string, extra: Record<string, unknown> = {}) => ({
  id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, ...extra,
})
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const WHY = 'On a Studio with sign-in, the main library is read only.'

const ISSUES = 'Date,Issue,Status\r\n2026-12-01,"Login fails, sometimes",Open\r\n2026-12-02,Slow search,Fixed\r\n'

function studio(o: { files?: Record<string, string>; libs?: ReturnType<typeof lib>[] } = {}) {
  const files = new Map(Object.entries(o.files ?? { 'kb/issues.csv': ISSUES, 'kb/notes.md': '# Notes\n' }))
  const ver = (s: string) => [...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7).toString(16).padStart(64, '0')
  const state = { files, ver, puts: [] as { path: string; base: string; body: string; library: string }[] }
  let tick = 1
  const libs = o.libs ?? [lib('kb', 'Projects')]
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const u = new URL(url, 'http://x')
    const p = u.searchParams.get('path') ?? ''
    const l = u.searchParams.get('library') ?? 'kb'
    const key = `${l}/${p}`
    const method = init?.method ?? 'GET'
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: libs, sections: ['chat', 'library', 'search', 'settings'], aiEnabled: true })
    if (url.startsWith('/api/setup')) return json({ firstRun: false })
    if (url.startsWith('/api/kb/tree')) {
      const seen = new Map<string, unknown>()
      for (const k of files.keys()) {
        const full = k.startsWith(`${l}/`) ? k.slice(l.length + 1) : null
        if (full === null || (p && !full.startsWith(`${p}/`))) continue
        const rest = p ? full.slice(p.length + 1) : full
        const name = rest.split('/')[0]
        const path = p ? `${p}/${name}` : name
        seen.set(name, rest.includes('/') ? { name, path, type: 'dir', size: 0, mtime: 0 } : { name, path, type: 'file', size: 10, mtime: 0 })
      }
      return json({ path: p, entries: [...seen.values()] })
    }
    if (url.startsWith('/api/kb/text')) {
      if (method === 'GET') {
        const c = files.get(key)
        return c === undefined ? json({ error: 'no such file' }, 404) : json({ path: p, content: c, version: ver(c), size: c.length })
      }
      const base = u.searchParams.get('base') ?? ''
      const body = String(init?.body ?? '')
      state.puts.push({ path: p, base, body, library: l })
      const c = files.get(key)
      if (base === 'none' ? c !== undefined : c === undefined) return json({ error: 'taken', conflict: base === 'none' ? 'exists' : 'missing' }, 409)
      if (base !== 'none' && ver(c!) !== base) return json({ error: 'changed', conflict: 'changed', version: ver(c!) }, 409)
      files.set(key, body)
      tick++
      return json({ path: p, version: ver(body), size: body.length, indexed: false, deferred: true, ...(l.startsWith('u-') ? { reindexing: true } : {}) })
    }
    if (url.startsWith('/api/kb/stat')) {
      const c = files.get(key)
      return c === undefined ? json({ error: 'no such file' }, 404) : json({ type: 'file', size: c.length, mtime: tick })
    }
    if (url.startsWith('/api/kb/file')) {
      const c = files.get(key)
      if (c === undefined) return json({ error: 'no such file' }, 404)
      return json({ path: p, kind: 'text', source: 'raw', content: c, size: c.length, mtime: tick, truncated: false })
    }
    if (url.startsWith('/api/index/job')) {
      if (method === 'POST') return json({ id: 1, state: 'running' })
      return json({ id: 1, state: 'done', ms: 800 })
    }
    if (url.startsWith('/api/kb/tags')) return json({ own: [], inherited: [], stored: 'files' })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/transfers')) return json({ error: 'no' }, 404)
    if (url.startsWith('/api/user-libraries')) return json({ libraries: [], available: false })
    return json({})
  }))
  return state
}

beforeEach(() => {
  resetTransfersProbe()
  localStorage.clear()
  sessionStorage.clear()
  history.replaceState(null, '', '/')
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  Element.prototype.scrollIntoView = () => {}
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, bottom: 0, right: 0, width: 0, height: 0, toJSON() {} }) as DOMRect
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList
  Range.prototype.getBoundingClientRect = none
  setLibrary('kb')
})
afterEach(async () => {
  await waitFor(() => expect(textIndexingForTests()).toBe(false), { timeout: 3000 })
  cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb')
})

const configLoaded = async () => { await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 25)) }) }
function Shown({ first }: { first: Display | null }) {
  const [display, setDisplay] = useState(first)
  const show = useCallback((d: Display | null) => leaveUnsaved(() => setDisplay(d)), [])
  return <LibraryView display={display} onDisplay={show} />
}
async function open(path: string | null = 'issues.csv') {
  render(<Shown first={path ? { kind: 'file', target: path } : null} />)
  await configLoaded()
}
const button = (name: string | RegExp) => screen.getByRole('button', { name })
const grid = () => screen.getByRole('grid', { name: /^Table / })
const at = (r: number, c: number) => grid().querySelector<HTMLElement>(`.sg-cell[data-r="${r}"][data-c="${c}"]`)!
const pick = (r: number, c: number, more: Record<string, unknown> = {}) => fireEvent.mouseDown(at(r, c), { button: 0, ...more })
const field = (ref: string) => screen.getByRole('textbox', { name: `Value of ${ref}` })
/** Into the table editor. */
const editTable = async () => {
  fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
  return await screen.findByRole('grid', { name: /^Table / })
}
/** A value typed over the selected cell, then a key. */
const typeOver = (ref: string, value: string, then = 'Enter', more: Record<string, unknown> = {}) => {
  fireEvent.keyDown(grid(), { key: value[0] })
  fireEvent.change(field(ref), { target: { value } })
  fireEvent.keyDown(field(ref), { key: then, ...more })
}
const asked = () => screen.findByRole('alertdialog')
/** A menu chosen from has gone, before the next opens. */
const menuGone = () => waitFor(() => expect(screen.queryAllByRole('menuitem')).toHaveLength(0))

describe('a CSV file edited as a table', () => {
  it('changes a value in place and saves only its row; the file is otherwise as it was', async () => {
    const s = studio()
    await open()
    expect(await screen.findByRole('tab', { name: 'Table' })).toBeInTheDocument()
    await editTable()
    expect(button('Save')).toBeDisabled()
    pick(2, 2)
    typeOver('C3', 'Open')
    expect(screen.getByText('Not saved')).toBeInTheDocument()
    // Enter kept it; on the last row it stays there.
    expect(screen.getByLabelText('Selected cells').textContent).toBe('C3')
    fireEvent.click(button('Save'))
    await waitFor(() => expect(s.files.get('kb/issues.csv')).toBe('Date,Issue,Status\r\n2026-12-01,"Login fails, sometimes",Open\r\n2026-12-02,Slow search,Open\r\n'))
    expect(s.puts[0].base).toBe(s.ver(ISSUES))
    // Back to the table, as saved.
    expect(await screen.findByRole('tab', { name: 'Table' })).toBeInTheDocument()
    expect(screen.queryByRole('grid', { name: /^Table / })).toBeNull()
  })

  it('edits on double-click, Enter or F2; Escape drops the change, Tab keeps it and moves right', async () => {
    studio()
    await open()
    await editTable()
    fireEvent.doubleClick(at(1, 1))
    expect(field('B2')).toHaveValue('Login fails, sometimes')
    expect(field('B2')).toHaveFocus()
    fireEvent.change(field('B2'), { target: { value: 'gone' } })
    fireEvent.keyDown(field('B2'), { key: 'Escape' })
    expect(screen.queryByRole('textbox', { name: 'Value of B2' })).toBeNull()
    expect(at(1, 1).textContent).toBe('Login fails, sometimes')
    expect(button('Save')).toBeDisabled()
    fireEvent.keyDown(grid(), { key: 'Enter' })
    fireEvent.change(field('B2'), { target: { value: 'Login fails' } })
    fireEvent.keyDown(field('B2'), { key: 'Tab' })
    expect(at(1, 1).textContent).toBe('Login fails')
    expect(screen.getByLabelText('Selected cells').textContent).toBe('C2')
    fireEvent.keyDown(grid(), { key: 'F2' })
    expect(field('C2')).toHaveValue('Open')
    // Shift+Tab moves left.
    fireEvent.keyDown(field('C2'), { key: 'Tab', shiftKey: true })
    expect(screen.getByLabelText('Selected cells').textContent).toBe('B2')
  })

  it('edits the selected cell in the bar above the grid, as on a touch screen', async () => {
    const s = studio()
    await open()
    await editTable()
    pick(0, 2)
    const bar = screen.getByRole('textbox', { name: 'Value of the selected cell' })
    expect(bar).toHaveValue('Status')
    fireEvent.focus(bar)
    fireEvent.change(bar, { target: { value: 'State' } })
    fireEvent.keyDown(bar, { key: 'Enter' })
    expect(at(0, 2).textContent).toBe('State')
    fireEvent.keyDown(grid(), { key: 's', ctrlKey: true })
    await waitFor(() => expect(s.files.get('kb/issues.csv')).toMatch(/^Date,Issue,State\r\n/))
  })

  it('clears the selection with Delete, and undoes and redoes', async () => {
    studio()
    await open()
    await editTable()
    pick(1, 0)
    pick(2, 1, { shiftKey: true })
    fireEvent.keyDown(grid(), { key: 'Delete' })
    expect(at(1, 0).textContent).toBe('')
    expect(at(2, 1).textContent).toBe('')
    expect(at(1, 2).textContent).toBe('Open')
    fireEvent.keyDown(grid(), { key: 'z', ctrlKey: true })
    expect(at(1, 0).textContent).toBe('2026-12-01')
    expect(screen.queryByText('Not saved')).toBeNull()
    fireEvent.keyDown(grid(), { key: 'z', metaKey: true, shiftKey: true })
    expect(at(1, 0).textContent).toBe('')
    fireEvent.click(button(/^Undo/))
    expect(at(2, 1).textContent).toBe('Slow search')
    fireEvent.click(button(/^Redo/))
    expect(at(2, 1).textContent).toBe('')
    fireEvent.keyDown(grid(), { key: 'y', ctrlKey: true })
    expect(button(/^Redo/)).toBeDisabled()
  })

  it('pastes a block copied from a spreadsheet over the selection, adding rows past the last', async () => {
    const s = studio()
    await open()
    await editTable()
    pick(2, 1)
    fireEvent.paste(grid(), { clipboardData: { getData: () => 'Slow search\tOpen\nCrash on save\t"New, untriaged"\n' } })
    expect(at(3, 1).textContent).toBe('Crash on save')
    expect(screen.getByLabelText('Selected cells').textContent).toBe('B3:C4')
    // One value pasted over a range fills it.
    pick(1, 2)
    pick(3, 2, { shiftKey: true })
    fireEvent.paste(grid(), { clipboardData: { getData: () => 'Closed' } })
    fireEvent.click(button('Save'))
    await waitFor(() => expect(s.files.get('kb/issues.csv')).toBe(
      'Date,Issue,Status\r\n2026-12-01,"Login fails, sometimes",Closed\r\n2026-12-02,Slow search,Closed\r\n,Crash on save,Closed\r\n'))
  })

  it('adds and deletes rows and columns, and renames a column, from the menus', async () => {
    const s = studio()
    await open()
    await editTable()
    pick(1, 1)
    fireEvent.click(button(/^Rows/))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Insert row below' }))
    await menuGone()
    expect(screen.getByLabelText('Selected cells').textContent).toBe('B3')
    typeOver('B3', 'Typo in help')
    fireEvent.contextMenu(at(0, 1))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Insert column right' }))
    await menuGone()
    expect(screen.getByLabelText('Selected cells').textContent).toBe('C1')
    fireEvent.contextMenu(at(0, 2))
    fireEvent.click(await screen.findByRole('menuitem', { name: /^Rename column/ }))
    await menuGone()
    fireEvent.change(field('C1'), { target: { value: 'Reported by' } })
    fireEvent.keyDown(field('C1'), { key: 'Enter' })
    // A row taken out, from the right button on its number.
    fireEvent.contextMenu(grid().querySelector('[data-row="3"]')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete row' }))
    fireEvent.click(button('Save'))
    await waitFor(() => expect(s.files.get('kb/issues.csv')).toBe(
      'Date,Issue,Reported by,Status\r\n2026-12-01,"Login fails, sometimes",,Open\r\n,Typo in help,,\r\n'))
    cleanup()
  })

  it('keeps at least one column', async () => {
    studio({ files: { 'kb/one.csv': 'only\nx\n' } })
    await open('one.csv')
    await editTable()
    fireEvent.contextMenu(at(1, 0))
    expect(await screen.findByRole('menuitem', { name: /^Delete column/ })).toHaveAttribute('aria-disabled', 'true')
  })

  it('opens in the text editor from Edit as text, asking about changes first', async () => {
    const s = studio()
    await open()
    await editTable()
    pick(1, 2)
    typeOver('C2', 'Closed')
    fireEvent.click(button('Edit as text'))
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    expect(await screen.findByRole('textbox', { name: 'Text of issues.csv' })).toBeInTheDocument()
    expect(s.files.get('kb/issues.csv')).toMatch(/sometimes",Closed\r\n/)
    // And back.
    fireEvent.click(button('Edit as table'))
    expect(await screen.findByRole('grid', { name: /^Table / })).toBeInTheDocument()
  })

  it('opens the text editor from the Source tab', async () => {
    studio()
    await open()
    fireEvent.mouseDown(await screen.findByRole('tab', { name: 'Source' }))
    fireEvent.click(await screen.findByRole('tab', { name: 'Source' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Edit' }))
    expect(await screen.findByRole('textbox', { name: 'Text of issues.csv' })).toBeInTheDocument()
  })

  it('asks before another file is opened over changes not saved', async () => {
    studio()
    await open()
    await editTable()
    pick(1, 2)
    typeOver('C2', 'Closed')
    fireEvent.click(document.querySelector<HTMLElement>('.tree-row[data-path="notes.md"]')!)
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    expect(at(1, 2).textContent).toBe('Closed')
  })

  it('offers Save mine as a copy when the file changed after it was opened', async () => {
    const s = studio()
    await open()
    await editTable()
    s.files.set('kb/issues.csv', ISSUES + '2026-12-03,Theirs,Open\r\n')
    pick(1, 2)
    typeOver('C2', 'Mine')
    fireEvent.click(button('Save'))
    const dialog = await asked()
    expect(dialog).toHaveTextContent('This file changed after you opened it')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save mine as a copy' }))
    await waitFor(() => expect(s.files.get('kb/issues (copy).csv')).toMatch(/sometimes",Mine\r\n/))
    expect(s.files.get('kb/issues.csv')).toMatch(/Theirs/)
  })

  it('says a change made elsewhere while it is open, and keeps the table', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const s = studio()
      await open()
      await editTable()
      pick(1, 2)
      typeOver('C2', 'Mine')
      s.files.set('kb/issues.csv', ISSUES + '2026-12-03,Theirs,Open\r\n')
      await act(async () => { await vi.advanceTimersByTimeAsync(FOLLOW_MS) })
      expect(await screen.findByText(/This file was changed elsewhere after you opened it\. Your changes are kept; Save asks which to keep\./)).toBeInTheDocument()
      expect(at(1, 2).textContent).toBe('Mine')
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps a TSV file\'s tabs, and edits in My library', async () => {
    const s = studio({ libs: [lib('kb', 'Projects'), lib('u-mine', 'My library', { mine: true })], files: { 'u-mine/plan.tsv': '﻿Task\tOwner\nShip\tAda\n' } })
    setLibrary('u-mine')
    await open('plan.tsv')
    await editTable()
    pick(1, 1)
    typeOver('B2', 'Grace, Ada')
    fireEvent.click(button('Save'))
    await waitFor(() => expect(s.files.get('u-mine/plan.tsv')).toBe('﻿Task\tOwner\nShip\tGrace, Ada\n'))
    expect(s.puts[0].library).toBe('u-mine')
  })

  it('is disabled with the reason in a read only library', async () => {
    studio({ libs: [lib('kb', 'Projects', { writable: false, readOnlyWhy: WHY })] })
    await open()
    expect(await screen.findByRole('button', { name: 'Edit' })).toHaveAttribute('aria-description', WHY)
    fireEvent.click(button('Edit'))
    await act(async () => { await new Promise(r => setTimeout(r, 25)) })
    expect(screen.queryByRole('grid', { name: /^Table / })).toBeNull()
  })

  it('opens a file past the grid\'s limits in the text editor, and the table says so', async () => {
    const big = 'n\n' + Array.from({ length: 10_001 }, (_, i) => String(i)).join('\n') + '\n'
    studio({ files: { 'kb/big.csv': big } })
    await open('big.csv')
    expect(await screen.findByText(/more than 10,000 rows, too many to edit as a table/)).toBeInTheDocument()
    fireEvent.click(button('Edit'))
    expect(await screen.findByRole('textbox', { name: 'Text of big.csv' })).toBeInTheDocument()
  })
})

describe('a new table', () => {
  it('is a CSV file with the header typed, which opens in the table editor', async () => {
    const s = studio()
    await open(null)
    fireEvent.contextMenu(document.querySelector('.explorer')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: /^New file/ }))
    const dialog = await screen.findByRole('dialog', { name: 'New file' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Table (CSV)' }))
    const name = within(dialog).getByRole('textbox', { name: 'File name' })
    expect(name).toHaveValue('Untitled.csv')
    fireEvent.change(name, { target: { value: 'Issues' } })
    fireEvent.change(within(dialog).getByRole('textbox', { name: 'Columns' }), { target: { value: 'Date, Issue, Reported by, Status, Fixed in' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Create' }))
    await screen.findByRole('grid', { name: /^Table / })
    expect(s.puts[0]).toEqual({ path: 'Issues.csv', base: 'none', body: 'Date,Issue,Reported by,Status,Fixed in\n', library: 'kb' })
    // Ready for its first row.
    fireEvent.mouseDown(at(0, 0), { button: 0 })
    fireEvent.click(button(/^Rows/))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Insert row below' }))
    await menuGone()
    typeOver('A2', '2026-12-04', 'Tab')
    typeOver('B2', 'Grid editing')
    fireEvent.click(button('Save'))
    await waitFor(() => expect(s.files.get('kb/Issues.csv')).toBe('Date,Issue,Reported by,Status,Fixed in\n2026-12-04,Grid editing,,,\n'))
  })

  it('goes back to a Markdown name when turned to text', async () => {
    studio()
    await open(null)
    fireEvent.contextMenu(document.querySelector('.explorer')!)
    fireEvent.click(await screen.findByRole('menuitem', { name: /^New file/ }))
    const dialog = await screen.findByRole('dialog', { name: 'New file' })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Table (CSV)' }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Text' }))
    expect(within(dialog).getByRole('textbox', { name: 'File name' })).toHaveValue('Untitled.md')
    expect(within(dialog).queryByRole('textbox', { name: 'Columns' })).toBeNull()
  })
})

describe('a Markdown file\'s task list', () => {
  const TASKS = '# Release\n\n- [ ] Write notes\n- [x] Tag it\n  - [ ] Nested\n\n```\n- [ ] not a task\n```\n\n> - [ ] Quoted\n'
  const box = (label: string) => {
    const li = [...document.querySelectorAll('.md-body li')].find(l => l.firstChild?.nextSibling?.textContent?.trim().startsWith(label) || l.textContent?.trim().startsWith(label))
    return li!.querySelector('input[type=checkbox]') as HTMLInputElement
  }

  it('ticks and unticks a box, changing that one line, over the version shown', async () => {
    const s = studio({ files: { 'kb/release.md': TASKS } })
    await open('release.md')
    await screen.findByRole('heading', { name: 'Release' })
    expect(box('Write notes')).not.toBeDisabled()
    fireEvent.click(box('Write notes'))
    await waitFor(() => expect(s.files.get('kb/release.md')).toBe(TASKS.replace('- [ ] Write', '- [x] Write')))
    expect(s.puts[0].base).toBe(s.ver(TASKS))
    await waitFor(() => expect(box('Write notes')).toBeChecked())
    fireEvent.click(box('Nested'))
    await waitFor(() => expect(s.files.get('kb/release.md')).toContain('  - [x] Nested'))
    fireEvent.click(box('Tag it'))
    await waitFor(() => expect(s.files.get('kb/release.md')).toContain('- [ ] Tag it'))
    fireEvent.click(box('Quoted'))
    await waitFor(() => expect(s.files.get('kb/release.md')).toContain('> - [x] Quoted'))
    expect(s.files.get('kb/release.md')).toContain('- [ ] not a task')
  })

  it('saves nothing over a change made after it was shown, and shows the file as it is', async () => {
    const s = studio({ files: { 'kb/release.md': TASKS } })
    await open('release.md')
    await screen.findByRole('heading', { name: 'Release' })
    s.files.set('kb/release.md', TASKS.replace('# Release', '# Release 2'))
    fireEvent.click(box('Write notes'))
    expect(await screen.findByText(/changed after it was shown, so nothing was saved/)).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Release 2' })).toBeInTheDocument()
    expect(s.puts).toEqual([])
    expect(box('Write notes')).not.toBeChecked()
  })

  it('cannot be ticked where the file may not be edited', async () => {
    studio({ libs: [lib('kb', 'Projects', { writable: false, readOnlyWhy: WHY })], files: { 'kb/release.md': TASKS } })
    await open('release.md')
    await screen.findByRole('heading', { name: 'Release' })
    expect(box('Write notes')).toBeDisabled()
  })
})
