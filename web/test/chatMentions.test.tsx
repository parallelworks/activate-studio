import { render } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { mentionQuery, mentionToken, typedFirst } from '../src/components/MentionPalette'
import { parseMention } from '../src/components/MentionLinks'
import { breakable } from '../src/components/breakable'
import { copyWithTextarea, installClipboardFallback } from '../src/clipboard'
import { EFFORT_LEVELS } from '@parallelworks/ui/ai'
import { EFFORT_WORDS, EFFORTS, getEffort, hasEffort, setEffort } from '../src/labelScope'

describe('@ file picker', () => {
  it('reads the query the caret is in', () => {
    expect(mentionQuery('Summarize @', 11)).toEqual({ start: 10, query: '' })
    expect(mentionQuery('Summarize @rep', 14)).toEqual({ start: 10, query: 'rep' })
    expect(mentionQuery('@reports/', 9)).toEqual({ start: 0, query: 'reports/' })
    // Not mid word (an email), not past a space, not inside a written token.
    expect(mentionQuery('mail me@example.org', 19)).toBeNull()
    expect(mentionQuery('@rep and', 8)).toBeNull()
    expect(mentionQuery('@[reports/a.md]', 15)).toBeNull()
    // A bracket in a name is part of the query.
    expect(mentionQuery('read @a]b', 9)).toEqual({ start: 5, query: 'a]b' })
    expect(mentionQuery('@zqat/x[1', 9)).toEqual({ start: 0, query: 'zqat/x[1' })
  })
  it('lists a name that begins with what was typed first, for Enter', () => {
    const items = [{ name: 'a]b.txt' }, { name: "o'neil's [draft] (v2).txt" }, { name: 'x[1.txt' }, { name: 'box.txt' }, { name: 'X2.md' }]
    expect(typedFirst(items, 'x').map(i => i.name)).toEqual(['x[1.txt', 'X2.md', 'a]b.txt', "o'neil's [draft] (v2).txt", 'box.txt'])
    expect(typedFirst(items, '').map(i => i.name)).toEqual(items.map(i => i.name))
  })
  const libs = [
    { id: 'kb', label: 'Shared library', primary: true }, { id: 'archive', label: 'Archive' },
    { id: 'u-space-studio', label: 'My library' }, { id: 'u-space-studio-2', label: 'My library 2' },
    { id: 'a1', label: 'Twin' }, { id: 'a2', label: 'twin' }, { id: 'odd', label: 'Notes: 2024' },
  ]
  // The id of a library, u-space-studio, showed in the box and the message.
  it('writes the token, with the library by its name when it is not the main one', () => {
    expect(mentionToken('reports/a b.md', 'kb', libs)).toBe('@[reports/a b.md]')
    expect(mentionToken('specs/pump.pdf', 'archive', libs)).toBe('@[Archive:specs/pump.pdf]')
    expect(mentionToken('notes/a.md', 'u-space-studio', libs)).toBe('@[My library:notes/a.md]')
    // By id where the name would not read back as this library alone.
    expect(mentionToken('x.md', 'a1', libs)).toBe('@[a1:x.md]')
    expect(mentionToken('x.md', 'odd', libs)).toBe('@[odd:x.md]')
  })
  it('reads a token back to its file, by the name or the id', () => {
    expect(parseMention('Archive:specs/pump.pdf', libs)).toEqual({ path: 'specs/pump.pdf', lib: 'archive' })
    expect(parseMention('my library:notes/a.md', libs)).toEqual({ path: 'notes/a.md', lib: 'u-space-studio' })
    expect(parseMention('My library 2:notes/a.md', libs)).toEqual({ path: 'notes/a.md', lib: 'u-space-studio-2' })
    expect(parseMention('archive:specs/pump.pdf', libs)).toEqual({ path: 'specs/pump.pdf', lib: 'archive' })
    expect(parseMention('u-space-studio:notes/a.md', libs)).toEqual({ path: 'notes/a.md', lib: 'u-space-studio' })
    expect(parseMention('Twin:x.md', libs)).toEqual({ path: 'Twin:x.md' })
    // A colon that names no library is part of the path.
    expect(parseMention('notes:plan.md', libs)).toEqual({ path: 'notes:plan.md' })
    expect(parseMention(' reports/a.md ', libs)).toEqual({ path: 'reports/a.md' })
    for (const l of libs) for (const path of ['a/b.md', 'c d.md']) {
      expect(parseMention(mentionToken(path, l.id, libs).slice(2, -1), libs)).toEqual(l.primary ? { path } : { path, lib: l.id })
    }
  })
})

describe('paths in table cells', () => {
  it('may break after separators and nowhere else, with the text unchanged', () => {
    const { container } = render(<code>{breakable('structures/aft_section_fem_v3.inp')}</code>)
    expect(container.textContent).toBe('structures/aft_section_fem_v3.inp')
    expect(container.querySelectorAll('wbr').length).toBe(5)
    expect(container.innerHTML).toContain('structures/<wbr>aft_<wbr>section_<wbr>fem_<wbr>v3.<wbr>inp')
  })
  it('leaves short words and nested elements whole', () => {
    const { container } = render(<a>{breakable(['Under review', <span key="s">reports/site-survey-notes.md</span>])}</a>)
    expect(container.textContent).toBe('Under reviewreports/site-survey-notes.md')
    expect(container.querySelector('span')?.querySelectorAll('wbr').length).toBe(4)
  })
})

describe('reasoning effort', () => {
  afterEach(() => localStorage.clear())
  it('offers the model default and piko\'s levels', () => {
    expect(EFFORTS.map(e => e.value)).toEqual(['', ...EFFORT_LEVELS])
    expect(EFFORTS.find(e => e.value === 'xhigh')?.label).toBe('Extra high')
    // pw code's slider has the same names.
    expect(EFFORT_WORDS).toEqual(Object.fromEntries(EFFORTS.slice(1).map(e => [e.value, e.label])))
    setEffort('xhigh', 'c1')
    expect(getEffort('c1')).toBe('xhigh')
    localStorage.clear()
  })
  it('keeps one per conversation, and a new chat starts from the last chosen', () => {
    expect(getEffort('c1')).toBe('')
    setEffort('high', 'c1')
    expect(getEffort('c1')).toBe('high')
    expect(hasEffort('c1')).toBe(true)
    setEffort('low', 'c2')
    expect(getEffort('c1')).toBe('high')
    expect(getEffort('c3')).toBe('low')
    expect(hasEffort('c3')).toBe(false)
    setEffort('bogus', 'c1')
    expect(getEffort('c1')).toBe('')
  })
})

describe('copy where the clipboard is refused', () => {
  afterEach(() => vi.restoreAllMocks())
  it('falls back to a textarea copy', async () => {
    const refused = vi.fn().mockRejectedValue(new DOMException('no', 'NotAllowedError'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: refused }, configurable: true })
    const exec = vi.fn().mockReturnValue(true)
    Object.defineProperty(document, 'execCommand', { value: exec, configurable: true })
    installClipboardFallback()
    await expect(navigator.clipboard.writeText('pw code mcp add')).resolves.toBeUndefined()
    expect(refused).toHaveBeenCalledWith('pw code mcp add')
    expect(exec).toHaveBeenCalledWith('copy')
    expect(document.querySelector('textarea')).toBeNull()
  })
  it('still reports a copy that fails both ways', async () => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: vi.fn().mockRejectedValue(new Error('no')) }, configurable: true })
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(false), configurable: true })
    installClipboardFallback()
    await expect(navigator.clipboard.writeText('x')).rejects.toThrow()
    expect(copyWithTextarea('x')).toBe(false)
  })
})
