import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@parallelworks/ui'
import { AddLibrary, type AddOptions } from '../src/components/AddLibrary'
import { LibraryWriteChoice } from '../src/components/LibraryWrite'
import { LocalLibraryForm } from '../src/components/LocalLibraryForm'
import { readOnlyHint } from '../src/components/LibraryScope'
import { reloadAppConfig } from '../src/config'
import { REVEAL_FOLDER } from '../src/nav'
import type { SettingsLibrary } from '../src/api'
import { checked, chooseFolder, folderRoute } from './addLibraryHelpers'

// A folder on this computer, added as a library on a Studio nobody signs in
// to, can be Read and write: Add offers it where the check says so, the card
// changes it, and a folder already in another library says so with a way
// to open it there.

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
type Call = { method: string; url: string; body?: Record<string, unknown> }
const OK_STEPS = [{ name: 'source', ok: true, detail: 'It can be read.' }]
const MAIN_STEPS = [{ name: 'source', ok: false, detail: '/home/ada/kb is the main folder, which is indexed already.' }]
const APP_DATA = 'This is in ~/Library, where Mail, Messages, Outlook and other apps keep their own data, so Studio does not change it.'
const IN_MAIN = { library: 'kb', label: 'My files', path: 'projects', in: true, text: 'This folder is in My files already, where you can change its files.' }

let check: Record<string, unknown> = { ok: true, steps: OK_STEPS, create: [] }
function stub(more: (c: Call) => Response | undefined = () => undefined) {
  const calls: Call[] = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input), method = init?.method ?? 'GET'
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    const c = { method, url, body }
    calls.push(c)
    const own = more(c)
    if (own) return own
    const folder = folderRoute(url)
    if (folder) return folder
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'My files', signIn: false, libraries: [] })
    if (url.endsWith('/count')) return json({ count: null })
    if (url === '/api/libraries/build/check') return json(check)
    if (url === '/api/libraries/build') return json({ library: { id: 'papers', label: 'papers' } })
    return json({ error: `no route for ${method} ${url}` }, 404)
  }))
  return calls
}
const HERE: AddOptions = { buildHere: true, ssh: false, pw: false, workflow: false }
const show = async () => {
  const onAdded = vi.fn()
  render(<AddLibrary options={HERE} onAdded={onAdded} />)
  await act(async () => { reloadAppConfig(); await new Promise(f => setTimeout(f, 20)) })
  await chooseFolder('/home/ada/papers')
  await checked()
  return onAdded
}
const built = (calls: Call[]) => calls.find(c => c.url === '/api/libraries/build' && c.method === 'POST')
const option = (name: string) => screen.getByRole('button', { name })
const pressed = (name: string) => expect(option(name)).toHaveAttribute('aria-pressed', 'true')

beforeEach(() => { check = { ok: true, steps: OK_STEPS, create: [] } })
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('Add a library, a folder on this computer', () => {
  it('chooses Read and write to begin with where it is offered, and sends it', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: true }, overlap: [] }
    const calls = stub()
    await show()
    pressed('Read and write')
    expect(screen.getByText(/can be added, changed and deleted here/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).toMatchObject({ sourceRoot: '/home/ada/papers', write: true })
  })

  it('sends Read only when the person chooses it', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: true }, overlap: [] }
    const calls = stub()
    await show()
    fireEvent.click(option('Read only'))
    expect(screen.getByText(/The Studio and its assistant do not change them\. piko works with your own account's rights, in any folder, as its permission mode allows\./)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).toMatchObject({ write: false })
  })

  it('where it cannot be written, says why with no choice, and sends no write', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: false, why: APP_DATA }, overlap: [] }
    const calls = stub()
    await show()
    expect(screen.queryByRole('button', { name: 'Read and write' })).toBeNull()
    expect(screen.getByText('Read only')).toBeInTheDocument()
    expect(screen.getByTestId('add-library-write-why')).toHaveTextContent(APP_DATA)
    fireEvent.click(screen.getByRole('button', { name: 'Index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).not.toHaveProperty('write')
  })

  it('says nothing about writing where the check gives no choice', async () => {
    const calls = stub()
    await show()
    expect(screen.queryByText('Access')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).not.toHaveProperty('write')
  })

  it('says a folder is in another library already, before Index, with a way to open it there', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: true }, overlap: [IN_MAIN] }
    stub()
    const opened = vi.fn()
    window.addEventListener(REVEAL_FOLDER, opened)
    try {
      await show()
      const line = screen.getByTestId('add-library-overlap')
      expect(line).toHaveTextContent(IN_MAIN.text)
      expect(screen.getByRole('button', { name: 'Index' })).toBeEnabled()
      fireEvent.click(within(line).getByRole('button', { name: 'Open in My files' }))
      expect(opened).toHaveBeenCalledTimes(1)
      expect((opened.mock.calls[0][0] as CustomEvent).detail).toEqual({ library: 'kb', path: 'projects' })
    } finally { window.removeEventListener(REVEAL_FOLDER, opened) }
  })

  it('gives the main folder itself the same button under its red line', async () => {
    check = { ok: false, steps: MAIN_STEPS, create: [], write: { offered: true }, overlap: [{ ...IN_MAIN, path: '', text: 'This folder is in My files already, where you can change its files.' }] }
    stub()
    const opened = vi.fn()
    window.addEventListener(REVEAL_FOLDER, opened)
    try {
      await show()
      expect(screen.getAllByText(/is the main folder, which is indexed already/).length).toBeGreaterThan(0)
      expect(screen.getByRole('button', { name: 'Index' })).toBeDisabled()
      fireEvent.click(within(screen.getByTestId('add-library-overlap')).getByRole('button', { name: 'Open in My files' }))
      expect((opened.mock.calls[0][0] as CustomEvent).detail).toEqual({ library: 'kb', path: '' })
    } finally { window.removeEventListener(REVEAL_FOLDER, opened) }
  })

  it('says a folder holds a library, as the check words it', async () => {
    const text = 'This folder holds Notes, which is indexed already.'
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: true }, overlap: [{ library: 'notes', label: 'Notes', path: '', in: false, text }] }
    stub()
    await show()
    expect(screen.getByTestId('add-library-overlap')).toHaveTextContent(text)
    expect(screen.getByRole('button', { name: 'Open in Notes' })).toBeInTheDocument()
  })
})

describe('setup\'s folder form', () => {
  it('adds a folder Read and write where it is offered, and says so', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: true }, overlap: [] }
    const calls = stub()
    render(<LocalLibraryForm mode="build" compact />)
    fireEvent.change(screen.getByLabelText(/Folder to index/), { target: { value: '/home/ada/papers' } })
    fireEvent.click(screen.getByRole('button', { name: 'Check' }))
    expect(await screen.findByTestId('local-library-write')).toHaveTextContent(/added Read and write/)
    fireEvent.click(screen.getByRole('button', { name: 'Build the index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).toMatchObject({ write: true })
  })

  it('adds it Read only, with why, where it is not', async () => {
    check = { ok: true, steps: OK_STEPS, create: [], write: { offered: false, why: APP_DATA }, overlap: [] }
    const calls = stub()
    render(<LocalLibraryForm mode="build" compact />)
    fireEvent.change(screen.getByLabelText(/Folder to index/), { target: { value: '/home/ada/Library/Mail' } })
    fireEvent.click(screen.getByRole('button', { name: 'Check' }))
    expect(await screen.findByTestId('local-library-write')).toHaveTextContent(`It is added Read only. ${APP_DATA}`)
    fireEvent.click(screen.getByRole('button', { name: 'Build the index' }))
    await waitFor(() => expect(built(calls)).toBeTruthy())
    expect(built(calls)!.body).not.toHaveProperty('write')
  })
})

const LIB = { id: 'papers', label: 'Papers', primary: false, writable: false, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, indexRoot: '/x', sourceRoot: '/home/ada/papers', writeChoice: { on: false } } as SettingsLibrary

describe('the card\'s Access', () => {
  it('saves Read and write at once, and takes the library the server answers', async () => {
    const ok = vi.spyOn(toast, 'success').mockImplementation(() => '')
    const answered = { ...LIB, writable: true, writeChoice: { on: true } }
    const calls = stub(c => (c.url === '/api/libraries/papers/write' ? json({ library: answered }) : undefined))
    const onSaved = vi.fn()
    render(<LibraryWriteChoice library={LIB} onSaved={onSaved} />)
    fireEvent.click(option('Read and write'))
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(answered))
    expect(calls.find(c => c.url === '/api/libraries/papers/write')).toMatchObject({ method: 'PUT', body: { write: true } })
    expect(ok).toHaveBeenCalledWith('Papers: Read and write.')
  })

  it('goes back to Read only with no question', async () => {
    const calls = stub(c => (c.url === '/api/libraries/papers/write' ? json({ library: LIB }) : undefined))
    const onSaved = vi.fn()
    render(<LibraryWriteChoice library={{ ...LIB, writable: true, writeChoice: { on: true } }} onSaved={onSaved} />)
    fireEvent.click(option('Read only'))
    await waitFor(() => expect(onSaved).toHaveBeenCalled())
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(calls.find(c => c.url === '/api/libraries/papers/write')!.body).toEqual({ write: false })
  })

  it('shows a refusal and keeps what was there', async () => {
    const bad = vi.spyOn(toast, 'error').mockImplementation(() => '')
    stub(c => (c.url === '/api/libraries/papers/write' ? json({ error: 'The account Studio runs as cannot change files in this folder.' }, 409) : undefined))
    const onSaved = vi.fn()
    render(<LibraryWriteChoice library={LIB} onSaved={onSaved} />)
    fireEvent.click(option('Read and write'))
    await waitFor(() => expect(bad).toHaveBeenCalledWith('The account Studio runs as cannot change files in this folder.'))
    expect(onSaved).not.toHaveBeenCalled()
    pressed('Read only')
  })

  it('where the folder cannot be written, says why and offers nothing', () => {
    stub()
    render(<LibraryWriteChoice library={{ ...LIB, writeChoice: { on: true, why: APP_DATA } }} onSaved={vi.fn()} />)
    expect(screen.queryByRole('button', { name: 'Read and write' })).toBeNull()
    expect(screen.getByTestId('library-write-why')).toHaveTextContent(`Read only${APP_DATA}`)
  })

  it('is not there for any other library', () => {
    stub()
    const { container } = render(<LibraryWriteChoice library={{ ...LIB, writeChoice: undefined }} onSaved={vi.fn()} />)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('the words for a read-only folder on this computer', () => {
  it('say why, or where it can be changed, and nothing for other libraries', () => {
    expect(readOnlyHint({ writable: false, writeChoice: { on: false } })).toBe('Its card in Settings, Libraries can make it Read and write.')
    expect(readOnlyHint({ writable: false, writeChoice: { on: true, why: APP_DATA } })).toBe(APP_DATA)
    expect(readOnlyHint({ writable: true, writeChoice: { on: true } })).toBe('')
    expect(readOnlyHint({ writable: false })).toBe('')
  })
})
