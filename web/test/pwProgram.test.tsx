import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PwProgram, type PwProgramState } from '../src/components/PwProgram'
import { PikoUpdateLine } from '../src/components/PikoUpdate'
import type { PikoOffer } from '../src/pwcode/pikoOffer'
import { AccountsSection } from '../src/components/AccountsSection'
import { srv, stub } from './accessFixtures'

// Two pw programs of different versions, as GET /api/piko/program gives
// them: a release on the PATH and a development build chosen here.
const RELEASE = { path: '/usr/local/bin/pw', version: 'v8.6.0', pikoVersion: 'v0.17.0', where: ['path'] }
const DEV = { path: '/home/ada/src/core/bin/pw-dev', version: 'v8.7.0-dev.3', dev: true, where: ['chosen'] }
const OLD = { path: '/home/ada/.local/bin/pw', version: 'v8.1.0', pikoVersion: 'v0.7.0', where: ['common'],
  why: '/home/ada/.local/bin/pw carries piko 0.7.0; this Studio works with piko 0.9.0 or newer (pw v8.3.0).' }

type Answer = { status?: number; body: unknown }

/** Serves the program state; PUT and POST answers are given in turn. */
function serve(state: PwProgramState, answers: Record<string, Answer[]> = {}) {
  const calls: { method: string; url: string; body?: unknown }[] = []
  let now = state
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ method, url, body })
    let a: Answer = { body: now }
    if (method !== 'GET') {
      a = answers[`${method} ${url}`]?.shift() ?? { status: 500, body: { error: 'unexpected' } }
      if ((a.status ?? 200) === 200) now = a.body as PwProgramState
    } else if (url === '/api/piko/program?all=1') {
      a = { body: { ...now, found: [{ ...RELEASE, inUse: now.inUse?.path === RELEASE.path }, { ...DEV, inUse: now.inUse?.path === DEV.path }, OLD] } }
    }
    return new Response(JSON.stringify(a.body), { status: a.status ?? 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

const ON_PATH: PwProgramState = { canChange: true, canRestart: true, source: 'path', inUse: { ...RELEASE, inUse: true }, usual: RELEASE }
const CHOSEN: PwProgramState = { canChange: true, canRestart: true, source: 'chosen', inUse: { ...DEV, inUse: true }, usual: RELEASE }

afterEach(() => {
  vi.unstubAllGlobals()
  delete (window as unknown as { webkit?: unknown }).webkit
})

describe('Which pw the Studio runs', () => {
  it('says the program in use, its versions and how it was found', async () => {
    serve({ ...ON_PATH, inUse: { ...RELEASE, linksTo: '/opt/pw/8.6.0/pw', inUse: true } })
    render(<PwProgram ours />)
    const row = await screen.findByTestId('pw-program')
    expect(screen.getByTestId('pw-program-path')).toHaveTextContent('/usr/local/bin/pw')
    expect(row).toHaveTextContent('links to /opt/pw/8.6.0/pw')
    expect(row).toHaveTextContent('pw 8.6.0, with piko 0.17.0, found on your PATH, installed by the Studio.')
    expect(screen.getByRole('button', { name: 'Change…' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Use the usual one' })).toBeNull()
  })

  it('lists every pw found, marks the one in use, and keeps another once it is checked', async () => {
    const calls = serve(ON_PATH, { 'PUT /api/piko/program': [
      { status: 422, body: { error: '/home/ada/notes.txt does not answer --version as pw does.' } },
      { body: CHOSEN },
    ] })
    const changed = vi.fn()
    render(<PwProgram onChanged={changed} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Change…' }))
    const list = await screen.findByRole('radiogroup', { name: 'pw programs on this computer' })
    const items = within(list).getAllByRole('listitem')
    expect(items[0]).toHaveTextContent('/usr/local/bin/pw in use')
    expect(items[0]).toHaveTextContent('pw 8.6.0, with piko 0.17.0 · found on your PATH')
    expect(items[1]).toHaveTextContent('pw 8.7.0-dev.3, a development build · chosen here')
    // One the Studio cannot run piko from says why, and cannot be picked.
    expect(items[2]).toHaveTextContent('carries piko 0.7.0; this Studio works with piko 0.9.0 or newer')
    expect(within(items[2]).getByRole('radio')).toBeDisabled()
    // A file that is not pw is refused, in one sentence, and nothing changes.
    fireEvent.change(screen.getByLabelText('Another program, by its full path'), { target: { value: '/home/ada/notes.txt' } })
    fireEvent.click(screen.getByRole('button', { name: 'Use this program' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('/home/ada/notes.txt does not answer --version as pw does.')
    expect(changed).not.toHaveBeenCalled()
    // A development build of any name is kept.
    fireEvent.change(screen.getByLabelText('Another program, by its full path'), { target: { value: DEV.path } })
    fireEvent.click(screen.getByRole('button', { name: 'Use this program' }))
    expect(await screen.findByText(`The Studio now runs ${DEV.path}.`)).toBeInTheDocument()
    expect(calls.filter(c => c.method === 'PUT').map(c => c.body)).toEqual([{ path: '/home/ada/notes.txt' }, { path: DEV.path }])
    expect(changed).toHaveBeenCalledTimes(1)
    expect(screen.getByTestId('pw-program')).toHaveTextContent('pw 8.7.0-dev.3, a development build, chosen here.')
  })

  it('goes back to the usual one, and says which', async () => {
    const calls = serve(CHOSEN, { 'PUT /api/piko/program': [{ body: ON_PATH }] })
    render(<PwProgram />)
    const back = await screen.findByRole('button', { name: 'Use the usual one' })
    // Beside Change…, with the usual one said in a sentence below.
    expect(back.parentElement).toBe(screen.getByRole('button', { name: 'Change…' }).parentElement)
    expect(screen.getByTestId('pw-program-usual')).toHaveTextContent('The usual one is /usr/local/bin/pw: pw 8.6.0, with piko 0.17.0, found on your PATH.')
    fireEvent.click(back)
    expect(await screen.findByText('The Studio runs the usual pw again: /usr/local/bin/pw.')).toBeInTheDocument()
    expect(calls.find(c => c.method === 'PUT')!.body).toEqual({ path: null })
  })

  it('says PW_CLI names the program, and offers no change', async () => {
    serve({ ...ON_PATH, canChange: false, source: 'env', env: '/opt/pw/bin/pw', inUse: { ...RELEASE, path: '/opt/pw/bin/pw', inUse: true } })
    render(<PwProgram />)
    expect(await screen.findByTestId('pw-program-env')).toHaveTextContent('PW_CLI names this program (/opt/pw/bin/pw). It is changed where the Studio is started, not here.')
    expect(screen.getByTestId('pw-program')).toHaveTextContent('set by PW_CLI')
    expect(screen.queryByRole('button', { name: 'Change…' })).toBeNull()
  })

  it('says a chosen pw is gone, and which one runs until another is chosen', async () => {
    serve({ ...ON_PATH, chosenGone: DEV.path })
    render(<PwProgram />)
    expect(await screen.findByText(/is not there now/)).toHaveTextContent(`The pw chosen here, ${DEV.path}, is not there now. The Studio runs /usr/local/bin/pw until you choose again.`)
    expect(screen.getByRole('button', { name: 'Use the usual one' })).toBeInTheDocument()
  })

  it('says what each running piko runs where it differs, and starts the shared one again when asked', async () => {
    const running = [
      { name: 'piko', shared: true, path: RELEASE.path, version: 'v8.6.0', differs: true },
      { name: "the Studio's own piko", path: RELEASE.path, version: 'v8.6.0', differs: true, moving: true, turns: 1 },
      { name: "the endpoints' piko", path: DEV.path, version: DEV.version },
    ]
    const calls = serve({ ...CHOSEN, running }, { 'POST /api/piko/program/restart': [{ body: { ...CHOSEN, running: [{ ...running[0], moving: true }, running[1], running[2]] } }] })
    render(<PwProgram />)
    const lines = await screen.findAllByTestId('pw-program-running')
    expect(lines).toHaveLength(2)
    expect(lines[0]).toHaveTextContent('piko for your sign-in still runs /usr/local/bin/pw. Your terminal shares it; it moves when it starts again.')
    expect(lines[1]).toHaveTextContent("The Studio's own piko still runs /usr/local/bin/pw. It starts again on this program once nothing runs in it (1 running now).")
    expect(within(lines[1]).queryByRole('button')).toBeNull()
    fireEvent.click(within(lines[0]).getByRole('button', { name: 'Start it again' }))
    await waitFor(() => expect(calls.find(c => c.method === 'POST')?.body).toEqual({ name: 'piko' }))
  })

  it('offers the system file chooser where the window has one', async () => {
    const postMessage = vi.fn(async () => '/home/ada/src/core/bin/pw-dev')
    ;(window as unknown as { webkit: unknown }).webkit = { messageHandlers: { studioShell: { postMessage } } }
    serve(ON_PATH)
    render(<PwProgram />)
    fireEvent.click(await screen.findByRole('button', { name: 'Change…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Choose a file…' }))
    await waitFor(() => expect(screen.getByLabelText('Another program, by its full path')).toHaveValue(DEV.path))
    expect(postMessage).toHaveBeenCalledWith({ action: 'chooseFile', message: 'Choose the pw program' })
  })

  it('has no file chooser in a browser', async () => {
    serve(ON_PATH)
    render(<PwProgram />)
    fireEvent.click(await screen.findByRole('button', { name: 'Change…' }))
    await screen.findByRole('radiogroup')
    expect(screen.queryByRole('button', { name: 'Choose a file…' })).toBeNull()
  })

  it('shows what was there before where the server has no answer', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{"error":"not found"}', { status: 404 })))
    render(<PwProgram fallback={<p>the earlier line</p>} />)
    expect(await screen.findByText('the earlier line')).toBeInTheDocument()
  })
})

describe('Update over a pw chosen here', () => {
  it('names the file it replaces before it does', async () => {
    const offer = { state: 'ready', installed: { path: DEV.path, kind: 'pw', version: 'v8.5.0' }, update: { version: 'v8.6.0', chosen: true } } as unknown as PikoOffer
    const update = vi.fn(async () => ({ ok: true }) as const)
    render(<PikoUpdateLine offer={offer} progress={null} update={update} stop={async () => {}} />)
    fireEvent.click(screen.getByRole('button', { name: 'Update' }))
    expect(update).not.toHaveBeenCalled()
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(`The update writes pw v8.6.0 over ${DEV.path}, the pw chosen in Program.`)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(update).toHaveBeenCalledWith(false))
  })
})

describe('Settings, Accounts, pw CLI', () => {
  it('has the same row and dialog as Settings, piko', async () => {
    stub(srv())
    const access = globalThis.fetch as unknown as (url: string, init?: RequestInit) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => url.startsWith('/api/piko/program')
      ? new Response(JSON.stringify(url.endsWith('all=1') ? { ...ON_PATH, found: [RELEASE, OLD] } : ON_PATH), { status: 200, headers: { 'Content-Type': 'application/json' } })
      : access(url, init)))
    render(<AccountsSection />)
    expect(await screen.findByTestId('pw-program-path')).toHaveTextContent('/usr/local/bin/pw')
    expect(screen.getByTestId('pw-program')).toHaveTextContent('pw 8.6.0, with piko 0.17.0, found on your PATH.')
    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    expect(await screen.findByRole('radiogroup', { name: 'pw programs on this computer' })).toHaveTextContent(OLD.why)
  })
})
