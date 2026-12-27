import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { currentLibrary, setLibrary } from '../src/api'
import { reloadAppConfig, useAppConfig } from '../src/config'
import { checklistUser, GettingStarted } from '../src/components/GettingStarted'
import { LibraryAddMenu } from '../src/components/UploadMenu'
import { CHAT_HERE_EVENT } from '../src/pwcode/chatHere'
import { WINDOWS } from '../src/pwcode/pikoOffer'
import {
  LIBRARY_ACTION_EVENT, libraryForChat, libraryForFiles, progress, progressText, setShownFor, type Checklist, type ChecklistStep,
} from '../src/gettingStarted'
import type { PublicLibrary } from '../src/api'

// The getting-started checklist shows what the server found for each step
// (server-go/internal/gettingstarted), in order, with one button to where
// each is done; it ticks nothing itself.

const lib = (id: string, label: string, more: Partial<PublicLibrary> = {}): PublicLibrary => ({
  id, label, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, ...more,
})
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const steps = (...s: [ChecklistStep['id'], ChecklistStep['state'], string?][]): ChecklistStep[] => s.map(([id, state, why]) => ({ id, state, ...(why ? { why } : {}) }))

let checklist: Checklist
let config: Record<string, unknown>
let asked: number

beforeEach(() => {
  localStorage.clear()
  location.hash = ''
  asked = 0
  config = {
    appName: 'Studio', kbLabel: 'Shared library', signIn: true, user: { id: 'ada', username: 'ada' },
    libraries: [lib('kb', 'Shared library', { writable: false, addOnly: true }), lib('u-ada-space', 'My library', { space: true, mine: true })],
  }
  checklist = { single: false, finished: false, steps: steps(['signin', 'done'], ['data', 'todo'], ['index', 'todo'], ['pwcode', 'todo']) }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input instanceof Request ? input.url : input)
    if (url.startsWith('/api/config')) return json(config)
    if (url.startsWith('/api/me/getting-started')) { asked++; return json(checklist) }
    if (url.startsWith('/api/chat/pwcode/start/library')) return json({ machine: 'studio', machineName: 'my-cluster', folder: '/home/ada/studio', library: 'u-ada-space', path: '' })
    return json({})
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb'); location.hash = '' })

function Config() { useAppConfig(); return null }
async function draw() {
  render(<Config />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) })
  const out = render(<GettingStarted />)
  await act(async () => { await new Promise(r => setTimeout(r, 20)) })
  return out
}
const step = (id: string) => document.querySelector<HTMLElement>(`[data-step="${id}"]`)!

describe('the getting-started checklist', () => {
  it('shows each step as the server found it, in order, with a button only for what is still to do', async () => {
    checklist.steps = steps(['signin', 'done'], ['data', 'done'], ['index', 'todo'], ['pwcode', 'unavailable', 'piko runs under ACTIVATE, and this Studio is not connected to it.'])
    await draw()
    const card = screen.getByRole('region', { name: 'Getting started' })
    expect([...card.querySelectorAll('li')].map(li => li.dataset.step)).toEqual(['signin', 'data', 'index', 'pwcode'])
    expect(card).toHaveTextContent('2 of 3 done, 1 not available here')
    expect(within(step('signin')).queryByRole('button')).toBeNull()
    expect(within(step('data')).queryByRole('button')).toBeNull()
    expect(within(step('index')).getByRole('button', { name: 'Add a library' })).toBeEnabled()
    expect(step('pwcode')).toHaveTextContent('Not available: piko runs under ACTIVATE, and this Studio is not connected to it.')
    expect(within(step('pwcode')).queryByRole('button')).toBeNull()
  })

  it("says on Windows that piko answers with an ACTIVATE sign-in, with that sign-in as its step", async () => {
    checklist = { single: true, finished: false, steps: [{ id: 'signin', state: 'todo', optional: true }, ...steps(['data', 'done'], ['index', 'done'], ['pwcode', 'todo'])] }
    const served = globalThis.fetch as unknown as (u: RequestInfo | URL) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) =>
      String(input) === '/api/piko/offer' ? json({ state: 'no-model', activateOnly: true, installed: { version: 'v8.3.0', path: 'pw.exe', kind: 'pw' } }) : served(input)))
    await draw()
    expect(step('pwcode')).toHaveTextContent(WINDOWS)
    expect(within(step('pwcode')).getByRole('button', { name: 'Sign in with ACTIVATE' })).toBeEnabled()
    expect(within(step('pwcode')).queryByRole('button', { name: 'Add an endpoint' })).toBeNull()
    expect(within(step('pwcode')).queryByRole('button', { name: 'New piko chat' })).toBeNull()
  })

  it('is gone once every step that counts is done', async () => {
    checklist = { single: false, finished: true, steps: steps(['signin', 'done'], ['data', 'done'], ['index', 'done'], ['pwcode', 'done']) }
    await draw()
    expect(screen.queryByRole('region', { name: 'Getting started' })).toBeNull()
  })

  it('reads the steps again on moving in the page, so a step done elsewhere ticks itself', async () => {
    await draw()
    expect(step('index')).toHaveClass('todo')
    checklist = { ...checklist, steps: steps(['signin', 'done'], ['data', 'todo'], ['index', 'done'], ['pwcode', 'todo']) }
    await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 20)) })
    expect(step('index')).toHaveClass('done')
    expect(screen.getByRole('region', { name: 'Getting started' })).toHaveTextContent('2 of 4 done')
  })

  it('reads the libraries again once a step is done, so a piko chat starts in the My library just made', async () => {
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true })]
    await draw()
    expect(step('pwcode')).toHaveTextContent('Start a chat that piko answers.')
    const configReads = () => vi.mocked(fetch).mock.calls.filter(([u]) => String(u).startsWith('/api/config')).length
    const before = configReads()
    await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 20)) })
    expect(configReads()).toBe(before)
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true }), lib('u-space-studio', 'My library', { space: true })]
    checklist = { ...checklist, steps: steps(['signin', 'done'], ['data', 'todo'], ['index', 'done'], ['pwcode', 'todo']) }
    await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 40)) })
    const after = configReads()
    expect(after).toBeGreaterThan(before)
    expect(step('pwcode')).toHaveTextContent('Start a chat that piko answers, in My library.')
    // Once: nothing changed since, so nothing is read again.
    await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 40)) })
    expect(configReads()).toBe(after)
  })

  it('folds to one line and stays folded for that person', async () => {
    await draw()
    fireEvent.click(screen.getByRole('button', { name: /Getting started/ }))
    expect(document.querySelector('.getting-started-steps')).toBeNull()
    expect(screen.getByRole('region', { name: 'Getting started' })).toHaveTextContent('1 of 4 done')
    cleanup()
    await draw()
    expect(document.querySelector('.getting-started-steps')).toBeNull()
    expect(localStorage.getItem('ade-getting-started:ada')).toBe('folded')
  })

  it('starts as its one line on a phone, and stays open once opened there', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q.includes('max-width: 639.98px'), media: q, addEventListener() {}, removeEventListener() {} }))
    await draw()
    expect(document.querySelector('.getting-started-steps')).toBeNull()
    expect(screen.getByRole('region', { name: 'Getting started' })).toHaveTextContent('1 of 4 done')
    fireEvent.click(screen.getByRole('button', { name: /Getting started/ }))
    expect(document.querySelector('.getting-started-steps')).not.toBeNull()
    cleanup()
    await draw()
    expect(document.querySelector('.getting-started-steps')).not.toBeNull()
  })

  it('closes, asks nothing more of the server, and comes back from Help', async () => {
    await draw()
    fireEvent.click(screen.getByRole('button', { name: 'Close the checklist' }))
    expect(screen.queryByRole('region', { name: 'Getting started' })).toBeNull()
    const before = asked
    await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 20)) })
    expect(asked).toBe(before)
    await act(async () => { setShownFor('ada', 'open'); await new Promise(r => setTimeout(r, 20)) })
    expect(screen.getByRole('region', { name: 'Getting started' })).toBeInTheDocument()
    expect(document.querySelector('.getting-started-steps')).not.toBeNull()
  })

  it('opens the Add files panel in My library', async () => {
    await draw()
    const heard: string[] = []
    window.addEventListener(LIBRARY_ACTION_EVENT, e => heard.push((e as CustomEvent).detail))
    await act(async () => {
      fireEvent.click(within(step('data')).getByRole('button', { name: 'Upload files' }))
      await new Promise(r => setTimeout(r, 150))
    })
    expect(currentLibrary()).toBe('u-ada-space')
    expect(location.hash).toBe('#view=library')
    expect(heard).toEqual(['add-files'])
    expect(step('data')).toHaveTextContent('Add files to My library, or bring them from a cluster with Transfers.')
    expect(within(step('data')).getByRole('link', { name: 'Transfers' })).toHaveAttribute('href', '#view=transfers:new')
  })

  it('opens Add a library', async () => {
    await draw()
    const heard: string[] = []
    window.addEventListener(LIBRARY_ACTION_EVENT, e => heard.push((e as CustomEvent).detail))
    await act(async () => {
      fireEvent.click(within(step('index')).getByRole('button', { name: 'Add a library' }))
      await new Promise(r => setTimeout(r, 150))
    })
    expect(location.hash).toBe('#view=library')
    expect(heard).toEqual(['add-library'])
  })

  it('opens a new piko chat in My library', async () => {
    await draw()
    const started: unknown[] = []
    window.addEventListener(CHAT_HERE_EVENT, e => started.push((e as CustomEvent).detail))
    expect(step('pwcode')).toHaveTextContent('Start a chat that piko answers, in My library.')
    await act(async () => {
      fireEvent.click(within(step('pwcode')).getByRole('button', { name: 'New piko chat' }))
      await new Promise(r => setTimeout(r, 20))
    })
    expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u).startsWith('/api/chat/pwcode/start/library?') && String(u).includes('library=u-ada-space'))).toBe(true)
    expect(started).toEqual([{ text: '' }])
    expect(location.hash).toBe('#view=chat')
  })

  it('reads the library list again, a few times at most, until a library recorded is listed', async () => {
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true })]
    checklist = { ...checklist, steps: steps(['signin', 'done'], ['data', 'todo'], ['index', 'done'], ['pwcode', 'todo']) }
    const configReads = () => vi.mocked(fetch).mock.calls.filter(([u]) => String(u).startsWith('/api/config')).length
    await draw()
    await act(async () => { await new Promise(r => setTimeout(r, 200)) })
    const settled = configReads()
    for (let i = 0; i < 5; i++) {
      await act(async () => { window.dispatchEvent(new HashChangeEvent('hashchange')); await new Promise(r => setTimeout(r, 30)) })
    }
    // No loop of reads: within 15 seconds, nothing more.
    expect(configReads()).toBe(settled)
  })

  it('starts the chat in a My library added since the page read its libraries', async () => {
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true })]
    await draw()
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true }), lib('u-new-space', 'My library', { space: true })]
    await act(async () => {
      fireEvent.click(within(step('pwcode')).getByRole('button', { name: 'New piko chat' }))
      await new Promise(r => setTimeout(r, 40))
    })
    expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u).startsWith('/api/chat/pwcode/start/library?') && String(u).includes('library=u-new-space'))).toBe(true)
  })

  it('opens a plain new piko chat for someone with no library of their own', async () => {
    config.libraries = [lib('kb', 'Shared library', { writable: false, addOnly: true })]
    await draw()
    const started: unknown[] = []
    window.addEventListener(CHAT_HERE_EVENT, e => started.push((e as CustomEvent).detail))
    expect(step('pwcode')).toHaveTextContent('Start a chat that piko answers.')
    await act(async () => {
      fireEvent.click(within(step('pwcode')).getByRole('button', { name: 'New piko chat' }))
      await new Promise(r => setTimeout(r, 20))
    })
    expect(started).toEqual([{ text: '' }])
    expect(location.hash).toBe('#view=chat')
  })

  it('opens Accounts to sign in with ACTIVATE, and says what a later step waits for', async () => {
    const first = 'Sign in with ACTIVATE first (step 1).'
    checklist.steps = steps(['signin', 'todo'], ['data', 'todo'], ['index', 'todo', first], ['pwcode', 'todo', first])
    await draw()
    fireEvent.click(within(step('signin')).getByRole('button', { name: 'Sign in' }))
    expect(location.hash).toBe('#view=settings:accounts?open=activate')
    expect(step('index')).toHaveTextContent(first)
    expect(within(step('index')).getByRole('button', { name: 'Add a library' })).toBeDisabled()
    expect(within(step('pwcode')).getByRole('button', { name: 'New piko chat' })).toBeDisabled()
    expect(within(step('data')).getByRole('button', { name: 'Upload files' })).toBeEnabled()
  })

  it('asks someone not signed in yet to sign in to the Studio', async () => {
    config = { ...config, signedOut: true, signInUrl: '/auth/login', user: { id: 'user', username: 'user' } }
    checklist.steps = steps(['signin', 'todo'], ['data', 'todo', 'Sign in to this Studio first.'], ['index', 'todo', 'Sign in to this Studio first.'], ['pwcode', 'todo', 'Sign in to this Studio first.'])
    await draw()
    expect(within(step('signin')).getByRole('link', { name: 'Sign in' })).toHaveAttribute('href', '/auth/login')
  })

  it('is the short form on a Studio of one, where signing in is optional', async () => {
    config = { appName: 'Studio', kbLabel: 'My library', libraries: [lib('kb', 'My library')] }
    checklist = { single: true, finished: false, steps: [{ id: 'signin', state: 'todo', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'unavailable', 'piko runs under ACTIVATE, and this Studio is not connected to it.'])] }
    await draw()
    expect(step('signin')).toHaveTextContent("Optional here. It adds ACTIVATE's models, clusters and buckets.")
    expect(step('index')).toHaveTextContent('Index another folder, on this computer or a cluster, or an ACTIVATE bucket')
    expect(screen.getByRole('region', { name: 'Getting started' })).toHaveTextContent('1 of 2 done, 1 optional, 1 not available here')
  })

  it('names the optional step its count leaves out, so four rows do not read as three', async () => {
    config = { appName: 'Studio', kbLabel: 'My library', libraries: [lib('kb', 'My library')] }
    checklist = { single: true, finished: false, steps: [{ id: 'signin', state: 'todo', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'todo'])] }
    await draw()
    expect(document.querySelectorAll('.getting-started-step')).toHaveLength(4)
    expect(screen.getByRole('button', { name: /Getting started/ })).toHaveTextContent('Getting started1 of 3 done, 1 optional')
  })

  it('is not drawn inside a frame', async () => {
    vi.spyOn(window, 'parent', 'get').mockReturnValue({} as Window)
    await draw()
    expect(screen.queryByRole('region', { name: 'Getting started' })).toBeNull()
  })
})

describe('whose checklist it is', () => {
  it('is the person signed in, a visitor before that, or the one person of a Studio of one', () => {
    expect(checklistUser({ signIn: true, user: { id: 'ada' } })).toBe('ada')
    expect(checklistUser({ signIn: true, signedOut: true, user: { id: 'user' } })).toBe('visitor')
    expect(checklistUser({ signIn: false, user: { id: 'user' } })).toBe('single')
  })
})

describe('progress', () => {
  it('counts optional steps once done and never one that cannot apply', () => {
    const c = (s: ChecklistStep[]): Checklist => ({ single: true, finished: false, steps: s })
    expect(progress(c([{ id: 'signin', state: 'todo', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'unavailable'])]))).toEqual({ done: 1, of: 2 })
    expect(progress(c([{ id: 'signin', state: 'done', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'todo'])]))).toEqual({ done: 2, of: 4 })
  })

  it('says beside the count the steps it leaves out', () => {
    const c = (s: ChecklistStep[]): Checklist => ({ single: true, finished: false, steps: s })
    expect(progressText(c([{ id: 'signin', state: 'todo', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'todo'])]))).toBe('1 of 3 done, 1 optional')
    expect(progressText(c([{ id: 'signin', state: 'done', optional: true }, ...steps(['data', 'done'], ['index', 'todo'], ['pwcode', 'todo'])]))).toBe('2 of 4 done')
    expect(progressText(c(steps(['signin', 'done'], ['data', 'todo'], ['index', 'unavailable'], ['pwcode', 'unavailable'])))).toBe('1 of 2 done, 2 not available here')
  })
})

describe('where a step goes', () => {
  const main = lib('kb', 'Shared library', { writable: false, addOnly: true })
  const space = lib('u-space', 'My library', { space: true, mine: true })
  const mine = lib('u-scratch', 'scratch', { mine: true })
  const bucket = lib('pwb-1', 'results', { mine: true, fromBucket: true })
  it('adds files to My library, else the main library where the person may add, else another they may write', () => {
    expect(libraryForFiles([main, mine, space])?.id).toBe('u-space')
    expect(libraryForFiles([main, mine])?.id).toBe('kb')
    expect(libraryForFiles([lib('kb', 'Shared library', { writable: false }), mine])?.id).toBe('u-scratch')
    expect(libraryForFiles([lib('kb', 'Shared library', { writable: false })])).toBeNull()
  })
  it('starts piko in My library, else another of the person\'s on a cluster, never a bucket', () => {
    expect(libraryForChat([main, bucket, mine, space], false)?.id).toBe('u-space')
    expect(libraryForChat([main, bucket, mine], false)?.id).toBe('u-scratch')
    expect(libraryForChat([main, bucket], false)).toBeNull()
    expect(libraryForChat([lib('kb', 'My library')], true)?.id).toBe('kb')
  })
})

describe('the Library\'s Add files panel', () => {
  it('opens when the page asks for it, and not where nothing can be added', async () => {
    const props = { targetDir: 'uploads', onTargetDir: () => {}, onDone: () => {} }
    const { rerender } = render(<LibraryAddMenu {...props} openFiles={0} />)
    expect(screen.queryByText(/Drop files or folders here/i)).toBeNull()
    rerender(<LibraryAddMenu {...props} openFiles={1} />)
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    cleanup()
    render(<LibraryAddMenu {...props} readOnly="Read only here." openFiles={1} />)
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
