import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { InlineLibraryName, RenameLibraryDialog, baseName, nameSeenNote } from '../src/components/RenameLibrary'
import { parseMention } from '../src/components/MentionLinks'
import { libraryNamesOf, mentionToken } from '../src/components/MentionPalette'

/** fetch that answers a rename with the library renamed, and anything else
 *  (the config reloaded after it) with nothing much; the calls are kept. */
function stubFetch() {
  const calls: { url: string; method: string; body: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ url: String(url), method: init?.method ?? 'GET', body })
    const m = /\/api\/libraries\/([^/]+)\/name$/.exec(String(url))
    if (m) {
      const name = (body as { name: string | null }).name
      return new Response(JSON.stringify({ library: { id: decodeURIComponent(m[1]), label: name ?? 'Team docs' } }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const team = { id: 'team', label: 'Handbooks', defaultLabel: 'Team docs', nameBase: 'Team docs', nameSeenBy: 'everyone' as const }
const theirs = { id: 'u-shared-bob', label: 'Reading', defaultLabel: 'My library (bob)', ownerLabel: "Bob's papers (bob)", nameBase: "Bob's papers (bob)", nameSeenBy: 'you' as const }

describe('library names', () => {
  it('says who sees a name, only where people sign in', () => {
    expect(nameSeenNote(team, true)).toBe('Everyone who uses this Studio sees this name.')
    expect(nameSeenNote({ ...team, nameSeenBy: 'shared' }, true)).toBe('The people you shared it with see this name too.')
    expect(nameSeenNote(theirs, true)).toBe("Only you see this name. Others see it as Bob's papers (bob).")
    expect(nameSeenNote({ id: 'u-a', label: 'Notes', nameSeenBy: 'you' }, true)).toBe('Only you see this name.')
    expect(nameSeenNote(team, false)).toBeNull()
  })

  it('goes back to the library\'s own name, or to the one others see', () => {
    expect(baseName(team)).toBe('Team docs')
    expect(baseName(theirs)).toBe("Bob's papers (bob)")
    expect(baseName({ id: 'kb', label: 'My library' })).toBe('My library')
  })

  it('renames from the dialog, and keeps the id', async () => {
    const calls = stubFetch()
    const onClose = vi.fn(), onRenamed = vi.fn()
    render(<RenameLibraryDialog library={team} signIn onClose={onClose} onRenamed={onRenamed} />)
    expect(screen.getByText('Everyone who uses this Studio sees this name.')).toBeTruthy()
    const field = screen.getByLabelText('Library name') as HTMLInputElement
    expect(field.value).toBe('Handbooks')
    expect(field.maxLength).toBe(60)
    fireEvent.change(field, { target: { value: '  Manuals  ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Rename' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    const put = calls.find(c => c.method === 'PUT')!
    expect(put.url).toBe('/api/libraries/team/name')
    expect(put.body).toEqual({ name: 'Manuals' })
    expect(onRenamed).toHaveBeenCalledWith(expect.objectContaining({ id: 'team', label: 'Manuals' }))
  })

  it('clears a name with its own, or with the button that names it', async () => {
    const calls = stubFetch()
    const onClose = vi.fn()
    render(<RenameLibraryDialog library={team} signIn={false} onClose={onClose} />)
    expect(screen.queryByText(/sees this name/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Use Team docs' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ name: null })
    cleanup()
    // Typing the name it would go back to is the same as clearing it.
    const again = stubFetch()
    render(<RenameLibraryDialog library={team} signIn onClose={vi.fn()} />)
    fireEvent.change(screen.getByLabelText('Library name'), { target: { value: 'Team docs' } })
    fireEvent.keyDown(screen.getByLabelText('Library name'), { key: 'Enter' })
    await waitFor(() => expect(again.some(c => c.method === 'PUT')).toBe(true))
    expect(again.find(c => c.method === 'PUT')!.body).toEqual({ name: null })
  })

  it('offers no reset where the name is the library\'s own', () => {
    stubFetch()
    render(<RenameLibraryDialog library={{ id: 'kb', label: 'My library', defaultLabel: 'My library' }} signIn={false} onClose={vi.fn()} />)
    expect(screen.queryByRole('button', { name: /^Use / })).toBeNull()
  })

  it('renames in place in Settings, and Escape puts the name back', async () => {
    const calls = stubFetch()
    render(<InlineLibraryName library={theirs} signIn />)
    fireEvent.click(screen.getByRole('button', { name: 'Rename Reading' }))
    const field = screen.getByLabelText('New name for Reading') as HTMLInputElement
    expect(screen.getByText("Only you see this name. Others see it as Bob's papers (bob).")).toBeTruthy()
    fireEvent.change(field, { target: { value: 'Something else' } })
    fireEvent.keyDown(field, { key: 'Escape' })
    expect(screen.getByText('Reading')).toBeTruthy()
    expect(calls.some(c => c.method === 'PUT')).toBe(false)

    fireEvent.click(screen.getByRole('button', { name: 'Rename Reading' }))
    const again = screen.getByLabelText('New name for Reading')
    fireEvent.change(again, { target: { value: 'Papers' } })
    fireEvent.keyDown(again, { key: 'Enter' })
    await waitFor(() => expect(calls.some(c => c.method === 'PUT')).toBe(true))
    expect(calls.find(c => c.method === 'PUT')).toEqual({ url: '/api/libraries/u-shared-bob/name', method: 'PUT', body: { name: 'Papers' } })
  })

  it('reads a link by the name a library has now or the one it had', () => {
    const libs = [
      { id: 'kb', label: 'Program library', defaultLabel: 'Shared library', primary: true },
      { id: 'papers', label: 'Reading list', defaultLabel: 'papers' },
      { id: 'u-shared-bob', label: 'Reading', ownerLabel: "Bob's papers (bob)", defaultLabel: 'My library (bob)' },
    ]
    expect(libraryNamesOf(libs[2])).toEqual(['Reading', "Bob's papers (bob)", 'My library (bob)'])
    expect(parseMention('Reading list:a.md', libs)).toEqual({ path: 'a.md', lib: 'papers' })
    expect(parseMention('papers:a.md', libs)).toEqual({ path: 'a.md', lib: 'papers' })
    expect(parseMention("Bob's papers (bob):x/y.md", libs)).toEqual({ path: 'x/y.md', lib: 'u-shared-bob' })
    expect(parseMention('My library (bob):x/y.md', libs)).toEqual({ path: 'x/y.md', lib: 'u-shared-bob' })
    // A new link uses the name shown now.
    expect(mentionToken('a.md', 'papers', libs)).toBe('@[Reading list:a.md]')
  })
})
