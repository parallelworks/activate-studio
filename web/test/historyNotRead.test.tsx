import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HistoryView, notReadNote } from '../src/views/HistoryView'

const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const may3 = new Date(new Date().getFullYear(), 4, 3, 12).getTime() / 1000
const day = new Date(may3 * 1000).toLocaleDateString(undefined, { month: 'short', day: 'numeric' })

/** History of two snapshots, each part as given. */
function stub(parts: { snaps?: object[]; waits?: string; level?: (dir: string) => object; diff?: object; capture?: () => Response }) {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = new URL(String(input), 'http://x')
    if (url.pathname.endsWith('/capture')) return parts.capture!()
    if (url.pathname.endsWith('/level')) return json({ available: true, dirs: [], files: [], ...parts.level?.(url.searchParams.get('dir') ?? '') })
    if (url.pathname.endsWith('/diff')) return json({ available: true, counts: { added: 0, removed: 0, modified: 0, renamed: 0 }, ...parts.diff })
    const snap = (id: string) => ({ id, takenAt: Number(id), files: 1300, bytes: 10, disk: 5, earlier: 1204 })
    return json({ snapshots: parts.snaps ?? [snap('1000'), snap('2000')], waits: parts.waits })
  }))
}

beforeEach(() => { vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }) })
afterEach(() => { vi.unstubAllGlobals() })

describe('History names a folder that could not be read', () => {
  it('beside the total, in its row and in the folder itself', async () => {
    stub({ level: dir => dir === ''
      ? { dirs: [{ name: 'field', path: 'field', files: 1204, bytes: 9, notRead: true, asOf: may3 }, { name: 'shut', path: 'shut', files: 0, bytes: 0, notRead: true }] }
      : { files: [{ name: 'a.md', path: 'field/a.md', size: 1, mtime: 5 }], notRead: { path: 'field', files: 1204, asOf: may3 } } })
    render(<HistoryView onOpen={() => {}} />)
    expect(await screen.findByText('files at this point, 1,204 of them last read earlier')).toBeInTheDocument()
    const row = (await screen.findByText('field/')).closest('.ov-row')!
    expect(row).toHaveTextContent(`could not be read · 1,204 files as of ${day} · 9 B`)
    expect(screen.getByText('shut/').closest('.ov-row')!.querySelector('.ov-row-meta')!.textContent).toBe('could not be read')
    fireEvent.click(row)
    expect(await screen.findByText(`This folder could not be read when the snapshot was taken. Its files are shown as of ${day}.`)).toBeInTheDocument()
    expect(screen.getByText('a.md')).toBeInTheDocument()
  })

  it('and says what is known of its files', () => {
    expect(notReadNote({ path: 'a', files: 0 }, 'a')).toBe('This folder could not be read when the snapshot was taken. None of its files are known from before.')
    expect(notReadNote({ path: 'a', files: 2 }, 'a/b')).toBe('This folder is in a, which could not be read when the snapshot was taken. Its files are shown as last known.')
  })

  it('apart from the changes, with the number of the rest', async () => {
    stub({ diff: { notReadMore: 2, unsure: 1, notRead: [{ path: 'field', files: 1204, asOf: may3 },
      { path: 'lab', files: 9, asOf: may3, then: true }, { path: 'old', files: 3, asOf: may3, then: true, gone: true }, { path: 'new', files: 1, then: true, new: true }] } })
    render(<HistoryView onOpen={() => {}} />)
    const label = await screen.findByText('Could not be read')
    expect(label.parentElement).toHaveTextContent(`field/1,204 files as of ${day}`)
    const again = screen.getByText('Could not be read before').parentElement!
    expect(again).toHaveTextContent(`lab/9 files as of ${day}old/3 files as of ${day}, none there now`)
    expect(again).toHaveTextContent('new/1 file, not counted as added')
    expect(screen.getByText('and 2 more folders that could not be read')).toBeInTheDocument()
    expect(screen.getByText(/^1 file is not counted as added or removed/)).toBeInTheDocument()
    expect(screen.getByText('No other change was found in this pass.')).toBeInTheDocument()
    expect(screen.queryByText('Nothing changed in this pass.')).toBeNull()
  })

  it('says why no snapshot is taken, asked for or not', async () => {
    const why = "The library's folder could not be read, so no snapshot is taken until it can be."
    stub({ snaps: [], waits: why })
    const { unmount } = render(<HistoryView onOpen={() => {}} />)
    expect(await screen.findByText(why)).toBeInTheDocument()
    unmount()
    stub({ capture: () => json({ error: why }, 409) })
    render(<HistoryView onOpen={() => {}} />)
    fireEvent.click(await screen.findByText('Capture now'))
    expect(await screen.findByText(why)).toBeInTheDocument()
  })
})
