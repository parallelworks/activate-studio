import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@parallelworks/ui'
import { AllLeaveOut, LibraryLeaveOut, leaveOutBody, listOf } from '../src/components/LeaveOut'
import { LibraryLogDialog } from '../src/components/IndexActivity'
import { LocalLibraryForm } from '../src/components/LocalLibraryForm'

const DEFAULT = ['.git', 'node_modules', '.snapshot', '~snapshot', '.zfs']
type Call = { method: string; url: string; body?: Record<string, unknown> }

function serve(answer: (c: Call) => unknown) {
  const calls: Call[] = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const c: Call = { method: init?.method ?? 'GET', url: String(input), body: init?.body ? JSON.parse(String(init.body)) : undefined }
    calls.push(c)
    const a = answer(c)
    if (typeof a === 'string') return new Response(a, { status: 200, headers: { 'Content-Type': 'text/plain' } })
    return new Response(JSON.stringify(a ?? {}), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('names typed for a list', () => {
  it('are one a line or with commas, blanks left out', () => {
    expect(listOf(' .iso, .vmdk\n\n.tmp ,')).toEqual(['.iso', '.vmdk', '.tmp'])
    expect(leaveOutBody({ dirs: '', types: ' ' })).toEqual({})
    expect(leaveOutBody({ dirs: 'Archive', types: '.iso, .tmp' })).toEqual({ leaveOut: { dirs: ['Archive'], types: ['.iso', '.tmp'] } })
  })
})

describe('the lists for all libraries, in Settings', () => {
  it('shows them, says where they apply and when, and saves a change one name a line', async () => {
    const ok = vi.spyOn(toast, 'success').mockImplementation(() => '')
    let lists = { dirs: DEFAULT, types: [] as string[], default: DEFAULT }
    const calls = serve(c => {
      if (c.url === '/api/index/skip' && c.method === 'PUT') lists = { ...lists, ...(c.body as object), types: ['.iso', '.vmdk'] }
      if (c.url === '/api/index/skip') return lists
    })
    render(<AllLeaveOut main="My library" />)
    expect(await screen.findByText('.snapshot')).toBeTruthy()
    expect(screen.getByText(/Folders and file types left out of My library and of each library the Studio builds here/)).toBeTruthy()
    expect(screen.getByText(/do not apply to an index connected as it is, or to one built on another system/)).toBeTruthy()
    expect(screen.getByText(/A change applies at the next sync/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    const dialog = await screen.findByRole('dialog')
    expect((within(dialog).getByLabelText(/Folders left out/) as HTMLTextAreaElement).value).toBe(DEFAULT.join('\n'))
    fireEvent.change(within(dialog).getByLabelText(/File types left out/), { target: { value: '.iso\n.vmdk\n' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls.some(c => c.method === 'PUT')).toBe(true))
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ dirs: DEFAULT, types: ['.iso', '.vmdk'] })
    await waitFor(() => expect(ok).toHaveBeenCalledWith(expect.stringMatching(/applies at the next sync/)))
    expect(await screen.findByText('.vmdk')).toBeTruthy()
  })
})

describe('a list that cannot be read', () => {
  const why = '/data/ix/skip-dirs.txt cannot be read (permission denied), so nothing is indexed until it can be read, and the Studio does not write over it. Make it readable by the Studio\'s account.'

  it('says so in Settings, and Change is not offered', async () => {
    serve(c => (c.url === '/api/index/skip' ? { dirs: DEFAULT, types: [], default: DEFAULT, unread: why } : undefined))
    render(<AllLeaveOut main="My library" />)
    expect(await screen.findByText(why)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Change…' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('says so on a library\'s card, and Change is not offered', async () => {
    serve(c => (c.url === '/api/libraries/share/skip' ? { dirs: DEFAULT, types: [], ownDirs: false, ownTypes: false, all: { dirs: DEFAULT, types: [] }, unread: why } : undefined))
    render(<LibraryLeaveOut id="share" label="Share" />)
    expect(await screen.findByText(why)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Change what Share leaves out' }) as HTMLButtonElement).disabled).toBe(true)
  })
})

describe('what one library leaves out, on its card', () => {
  const own = { dirs: [...DEFAULT, 'Archive'], types: ['.iso'], ownDirs: true, ownTypes: true, all: { dirs: DEFAULT, types: [] } }
  const follows = { dirs: DEFAULT, types: [], ownDirs: false, ownTypes: false, all: { dirs: DEFAULT, types: [] } }

  it('says how many and whose lists, and goes back to the lists for all', async () => {
    vi.spyOn(toast, 'success').mockImplementation(() => '')
    const calls = serve(c => (c.url === '/api/libraries/hpc/skip' ? (c.method === 'PUT' ? follows : own) : undefined))
    render(<LibraryLeaveOut id="hpc" label="HPC" />)
    expect(await screen.findByText(/6 folder names, 1 file type/)).toBeTruthy()
    expect(screen.getByText(/its own lists/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Change what HPC leaves out' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/a change to the lists for all libraries does not reach them/)).toBeTruthy()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Use the lists for all libraries' }))
    await waitFor(() => expect(calls.find(c => c.method === 'PUT')?.body).toEqual({ follow: true }))
    expect(await screen.findByText(/the lists for all libraries/)).toBeTruthy()
    expect(screen.getByText(/5 folder names, no file types/)).toBeTruthy()
  })

  it('says which list is its own when the other follows', async () => {
    serve(c => (c.url === '/api/libraries/hpc/skip' ? { ...follows, types: ['.iso'], ownTypes: true } : undefined))
    render(<LibraryLeaveOut id="hpc" label="HPC" />)
    expect(await screen.findByText(/its own file types/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Change what HPC leaves out' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/Its folder names follow them/)).toBeTruthy()
    expect(within(dialog).getByRole('button', { name: 'Use the lists for all libraries' })).toBeTruthy()
  })

  it('a change gives it lists of its own, from its next sync', async () => {
    const ok = vi.spyOn(toast, 'success').mockImplementation(() => '')
    const calls = serve(c => (c.url === '/api/libraries/hpc/skip' ? (c.method === 'PUT' ? { ...follows, types: ['.tmp'], ownTypes: true } : follows) : undefined))
    render(<LibraryLeaveOut id="hpc" label="HPC" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Change what HPC leaves out' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/A change here gives it lists of its own/)).toBeTruthy()
    expect(within(dialog).queryByRole('button', { name: 'Use the lists for all libraries' })).toBeNull()
    fireEvent.change(within(dialog).getByLabelText(/File types left out/), { target: { value: '.tmp' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls.find(c => c.method === 'PUT')?.body).toEqual({ dirs: DEFAULT, types: ['.tmp'] }))
    await waitFor(() => expect(ok).toHaveBeenCalledWith('Saved. It applies at the next sync of HPC.'))
  })
})

describe('the form that builds a library here', () => {
  it('sends what to leave out besides the lists for all', async () => {
    const calls = serve(c => (c.url.startsWith('/api/libraries/build/check')
      ? { ok: true, steps: [{ name: 'source', ok: true, detail: 'found' }], create: [] }
      : c.url === '/api/libraries/build' ? { library: { id: 'share', label: 'Share' } } : undefined))
    render(<LocalLibraryForm mode="build" compact />)
    fireEvent.change(screen.getByLabelText(/Folder to index/), { target: { value: '/Volumes/share' } })
    fireEvent.click(screen.getByRole('button', { name: 'More options' }))
    fireEvent.change(screen.getByLabelText(/Also leave out folders named/), { target: { value: 'Archive, scratch' } })
    fireEvent.change(screen.getByLabelText(/Leave out files of these types/), { target: { value: '.iso' } })
    fireEvent.click(screen.getByRole('button', { name: 'Check' }))
    await waitFor(() => expect((screen.getByRole('button', { name: 'Build the index' }) as HTMLButtonElement).disabled).toBe(false))
    fireEvent.click(screen.getByRole('button', { name: 'Build the index' }))
    await waitFor(() => expect(calls.some(c => c.url === '/api/libraries/build')).toBe(true))
    expect(calls.find(c => c.url === '/api/libraries/build')!.body).toMatchObject({ sourceRoot: '/Volumes/share', leaveOut: { dirs: ['Archive', 'scratch'], types: ['.iso'] } })
  })
})

describe('a library\'s log', () => {
  const LINES = '2026-12-04 22:17:38 [1 folder library=hpc] documents: 6 converted, 1 could not be read\n2026-12-04 22:17:38 [1 folder library=hpc] text: 5 files with text\n'
  const SUPPORT = 'Studio: v1.227\nSystem: macOS 15.3, arm64\n\nLibrary: HPC (hpc)\nFolder: /Volumes/share/HPC\n'

  it('shows its own lines, and its text for support to read before it is copied', async () => {
    const calls = serve(c => (c.url === '/api/libraries/hpc/log' ? LINES : c.url === '/api/libraries/hpc/support' ? SUPPORT : undefined))
    render(<LibraryLogDialog id="hpc" label="HPC" open onClose={() => {}} />)
    expect(await screen.findByText(/text: 5 files with text/)).toBeTruthy()
    expect(screen.getByRole('dialog', { name: 'Index log of HPC' })).toBeTruthy()
    expect(screen.getByRole('button', { name: /Copy the log/ })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Copy for support…' }))
    const text = await screen.findByLabelText('The text for support')
    expect(text.textContent).toBe(SUPPORT)
    expect(screen.getByText(/Read it before you copy it/)).toBeTruthy()
    expect(screen.getByText(/no keys, tokens or passwords/)).toBeTruthy()
    expect(screen.getByRole('button', { name: /Copy the text for support/ })).toBeTruthy()
    expect(calls.some(c => c.url === '/api/libraries/hpc/support')).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: 'Back to the log' }))
    expect(await screen.findByText(/documents: 6 converted/)).toBeTruthy()
  })

  it('says when it has no lines yet', async () => {
    serve(c => (c.url === '/api/libraries/hpc/log' ? '' : undefined))
    render(<LibraryLogDialog id="hpc" label="HPC" open onClose={() => {}} />)
    expect(await screen.findByText(/Nothing about HPC is in the log yet/)).toBeTruthy()
  })
})
