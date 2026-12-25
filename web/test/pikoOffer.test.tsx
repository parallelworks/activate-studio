import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const loadConversation = vi.hoisted(() => vi.fn(async (_id: string) => {}))
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c1', messages: [] }, isStreaming: false, loadConversation }),
}))
vi.mock('../src/code/AgentModelControls', () => ({ AgentModelControls: () => null }))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { PikoSetupDialog } from '../src/components/PikoSetup'
import { openInstallPW, PikoWindowsDialog } from '../src/components/PikoWindows'
import { forgetEngines } from '../src/chatEngine'
import { PIKO_SETUP_EVENT, PIKO_WHAT, WINDOWS, WINDOWS_NO_PW, windowsNotUsed } from '../src/pwcode/pikoOffer'
import { pickedModel } from '../src/pwcode/newChatPick'
import { PIKO_GONE } from '../src/pwcode/pikoGone'

// A checkbox forwards its press to its hidden input as a PointerEvent, which
// jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const engine = { setting: 'auto', default: 'studio', pwcode: false, reason: 'piko is not here', harnesses: [], harnessAgent: '' }
const MISSING = {
  state: 'missing',
  path: { line: 'export PATH="$HOME/.local/bin:$PATH"  # added by ACTIVATE Studio for piko', file: '~/.zshrc', onPath: false },
  byHand: { command: 'curl -fsSL https://activate.parallel.works/cli/install.sh | bash' },
}
/** Text as toHaveTextContent reads it: runs of spaces as one. */
const flat = (s: string) => s.replace(/\s+/g, ' ')
const INSTALL = { version: 'v8.3.0', size: 34532534, from: 'activate.parallel.works', to: '~/.local/bin', kind: 'pw', sha256: '717f80' }

function serve(offer: Record<string, unknown>, more: Partial<typeof engine> = {}, progress: Record<string, unknown>[] = [], chat: Record<string, unknown> = {}) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    const body = url.startsWith('/api/chat/engine') ? { ...engine, ...more }
      : url.endsWith('/engine') && init?.method === 'PUT' ? { engine: 'pwcode', noted: true }
      : url === '/api/piko/offer' ? offer
      : url === '/api/piko/offer?install=1' ? { ...offer, install: INSTALL }
      : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'download', total: INSTALL.size }
      : url === '/api/piko/install' ? (progress.shift() ?? { phase: 'done' })
      : url === '/api/config' ? { platform: false }
      : url === '/api/chat/conversations/c1' ? chat : {}
    return new Response(JSON.stringify(body), { status: init?.method === 'POST' && url === '/api/piko/install' ? 202 : 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

beforeEach(() => { localStorage.clear(); forgetEngines() })
afterEach(() => { vi.unstubAllGlobals() })

describe('piko where it is missing', () => {
  it('is a greyed row in the menu, with a real button for its next step', async () => {
    serve(MISSING)
    const opened = vi.fn()
    window.addEventListener(PIKO_SETUP_EVENT, opened)
    render(<PWCodeEngine conversationId="c1" />)
    const menu = await screen.findByTitle('What answers this conversation: piko or the Studio')
    fireEvent.click(menu)
    const row = await screen.findByTestId('piko-offer-row')
    expect(row).toHaveAttribute('data-state', 'missing')
    const name = row.querySelector('.piko-offer-name') as HTMLElement
    expect(name).toHaveAttribute('aria-disabled', 'true')
    expect(name).toHaveAccessibleDescription(PIKO_WHAT)
    expect(screen.getByRole('link', { name: 'What is piko? (opens in a new tab)' })).toHaveAttribute('href', 'https://github.com/parallelworks/piko')
    // The rows that answer come first; piko's greyed row is last.
    expect(row.previousElementSibling?.textContent).toMatch(/^Studio/)
    fireEvent.click(screen.getByRole('button', { name: 'Install piko' }))
    expect(opened).toHaveBeenCalledTimes(1)
    window.removeEventListener(PIKO_SETUP_EVENT, opened)
  })

  it('is not there where piko is not offered, and the menu is as today', async () => {
    serve({ state: 'hidden' })
    const { container } = render(<PWCodeEngine conversationId="c1" />)
    await waitFor(() => expect(globalThis.fetch).toHaveBeenCalledWith('/api/piko/offer'))
    expect(container.querySelector('.engine-btn')).toBeNull()
  })

  it('keeps the menu on a piko chat where piko cannot answer and is not offered, so the Studio can take it on', async () => {
    const calls = serve({ state: 'hidden' }, { current: 'pwcode' as never, answered: true as never, reason: PIKO_GONE }, [],
      { id: 'c1', messages: [], pwcode: { session: 's1', endpoint: 'llm' } })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    const piko = (await screen.findAllByRole('button', { name: /^piko/ })).find(b => b.classList.contains('persona-row'))!
    expect(piko).toBeDisabled()
    expect(piko).toHaveTextContent(PIKO_GONE)
    const studio = (await screen.findAllByRole('button', { name: /^Studio/ })).find(b => b.classList.contains('persona-row'))!
    expect(studio).toBeEnabled()
    fireEvent.click(studio)
    await waitFor(() => expect(calls).toContain('PUT /api/chat/conversations/c1/engine {"engine":"studio"}'))
  })

  it('changes nothing where piko answers already under a sign-in', async () => {
    serve({ state: 'ready' }, { pwcode: true, reason: null as unknown as string })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    expect((await screen.findAllByRole('button', { name: /^Studio/ })).length).toBeGreaterThan(0)
    expect(screen.queryByTestId('piko-offer-row')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Install piko' })).toBeNull()
  })
})

describe('piko on Windows, where only an ACTIVATE sign-in lets it answer', () => {
  it('says so where pw is missing, and offers no install by the Studio', async () => {
    serve({ state: 'missing', activateOnly: true })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    const row = await screen.findByTestId('piko-offer-row')
    expect(row.querySelector('.piko-offer-name')).toHaveAccessibleDescription(WINDOWS_NO_PW)
    expect(screen.queryByRole('button', { name: 'Install piko' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Add an endpoint' })).toBeNull()
  })

  it('opens the command to install pw yourself, asking the platform for it only then', async () => {
    const COMMAND = "# pw v8.5.0 from activate.parallel.works\n$sum = @{ amd64 = 'ab'; arm64 = 'cd' }[$arch]"
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      calls.push(url)
      const body = url.startsWith('/api/chat/engine') ? engine
        : url === '/api/piko/offer' ? { state: 'missing', activateOnly: true }
        : url === '/api/piko/offer?install=1' ? { state: 'missing', activateOnly: true, byHand: { command: COMMAND } } : {}
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
    render(<><PWCodeEngine conversationId="c1" /><PikoWindowsDialog /></>)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    await screen.findByTestId('piko-offer-row')
    expect(calls).not.toContain('/api/piko/offer?install=1')
    fireEvent.click(screen.getByRole('button', { name: 'Install pw yourself' }))
    const dialog = await screen.findByRole('dialog', { name: 'Install pw yourself' })
    await waitFor(() => expect(dialog.querySelector('pre')?.textContent).toBe(COMMAND))
    expect(calls).toContain('/api/piko/offer?install=1')
    expect(dialog).toHaveTextContent('open PowerShell, paste this and press Enter')
    expect(dialog).toHaveTextContent('%LOCALAPPDATA%\\Programs\\pw')
    expect(screen.getByTestId('piko-windows-how')).toHaveTextContent('It keeps the file only if its SHA-256 is the one the platform signed.')
    expect(screen.getByTestId('piko-windows-bash')).toHaveTextContent('piko on Windows needs bash, which comes with Git for Windows.')
    expect(dialog).toHaveTextContent('Then sign in with ACTIVATE')
  })

  it("gives the platform's own installer where the platform has it, without the signed check's words", async () => {
    const COMMAND = 'irm https://activate.parallel.works/cli/install.ps1 | iex'
    vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(
      url === '/api/piko/offer?install=1' ? { state: 'missing', activateOnly: true, byHand: { command: COMMAND, official: true } } : {}),
    { status: 200, headers: { 'Content-Type': 'application/json' } })))
    render(<PikoWindowsDialog />)
    act(() => openInstallPW())
    const dialog = await screen.findByRole('dialog', { name: 'Install pw yourself' })
    await waitFor(() => expect(dialog.querySelector('pre')?.textContent).toBe(COMMAND))
    expect(screen.getByTestId('piko-windows-how')).toHaveTextContent("It runs your ACTIVATE platform's own installer for Windows (install.ps1), from the platform's address.")
    expect(dialog).not.toHaveTextContent('signed')
    expect(screen.getByTestId('piko-windows-bash')).toHaveTextContent('piko on Windows needs bash, which comes with Git for Windows.')
  })

  it("says why where the platform's list could not be read", async () => {
    serve({ state: 'missing', activateOnly: true })
    vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(
      url === '/api/piko/offer?install=1' ? { state: 'missing', activateOnly: true, reason: 'pw could not be read from activate.parallel.works: no route.' } : {}),
    { status: 200, headers: { 'Content-Type': 'application/json' } })))
    render(<PikoWindowsDialog />)
    act(() => openInstallPW())
    const dialog = await screen.findByRole('dialog', { name: 'Install pw yourself' })
    await waitFor(() => expect(dialog).toHaveTextContent('pw could not be read from activate.parallel.works: no route.'))
    expect(dialog.querySelector('pre')).toBeNull()
  })

  it('offers the ACTIVATE sign-in alone where the Studio runs pw', async () => {
    serve({ state: 'no-model', activateOnly: true, installed: { version: 'v8.3.0', path: 'C:\\tools\\pw.exe', kind: 'pw' } })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    const row = await screen.findByTestId('piko-offer-row')
    expect(row.querySelector('.piko-offer-name')).toHaveAccessibleDescription(WINDOWS)
    fireEvent.click(screen.getByRole('button', { name: 'Sign in with ACTIVATE' }))
    expect(location.hash).toBe('#view=settings:accounts?open=activate')
    expect(screen.queryByRole('button', { name: 'Add an endpoint' })).toBeNull()
  })

  it('names a pw.exe the Studio does not run, to choose in Settings', async () => {
    const path = 'C:\\Users\\ada\\AppData\\Local\\Programs\\pw\\pw.exe'
    serve({ state: 'no-model', activateOnly: true, notUsed: true, installed: { version: '', path, kind: 'pw' } })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    const row = await screen.findByTestId('piko-offer-row')
    expect(row.querySelector('.piko-offer-name')).toHaveAccessibleDescription(windowsNotUsed(path))
    expect(screen.queryByRole('button', { name: 'Sign in with ACTIVATE' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Choose it in Settings' }))
    expect(location.hash).toBe('#view=settings:accounts?open=activate')
  })
})

describe('The install dialog', () => {
  it('asks the platform only once it is opened, installs, and says when it is done', async () => {
    const calls = serve(MISSING, {}, [{ phase: 'download', done: 1000, total: INSTALL.size }, { phase: 'verify' }, { phase: 'done' }])
    render(<PikoSetupDialog />)
    expect(calls.filter(c => c.includes('install=1'))).toHaveLength(0)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    const dialog = await screen.findByTestId('piko-setup-dialog')
    expect(calls).toContain('GET /api/piko/offer?install=1')
    await waitFor(() => expect(dialog).toHaveTextContent('From activate.parallel.works: pw v8.3.0, which carries piko, 32.93 MB.'))
    expect(dialog).toHaveTextContent(PIKO_WHAT)
    // The PATH line itself waits in Details; its tick is on.
    expect(screen.getByRole('checkbox', { name: 'Also use piko in a terminal' })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install {"install":true,"useEndpoint":false,"addPath":true}'))
    expect(await screen.findByTestId('piko-install-steps')).toHaveAttribute('aria-label', 'Installing piko')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument(), { timeout: 4000 })
    expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('piko is on this computer. It needs a model next: an endpoint of yours, or an ACTIVATE sign-in.')
    expect(screen.getByRole('button', { name: 'Sign in with ACTIVATE' })).toBeInTheDocument()
    for (const li of screen.getByTestId('piko-install-steps').querySelectorAll('li')) expect(li).toHaveAttribute('data-step-state', 'done')
    expect([...screen.getByTestId('piko-install-steps').querySelectorAll('li')].map(li => li.getAttribute('data-phase'))).toEqual(['download', 'verify', 'install', 'path'])
  })

  it('installs without the PATH line when its tick is taken off', async () => {
    const calls = serve(MISSING)
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Also use piko in a terminal' }))
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install {"install":true,"useEndpoint":false,"addPath":false}'))
  })

  it('marks the step it failed in, and says nothing was left only where the server says so', async () => {
    serve(MISSING, {}, [{ phase: 'failed', step: 'verify', clean: true, error: 'pw-darwin-arm64 does not match the digest in the signed manifest: it was not kept' }])
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    expect(await screen.findByText(/does not match the digest in the signed manifest: it was not kept\. Nothing was left half installed\. Press Install again: it starts over\./, {}, { timeout: 4000 })).toBeInTheDocument()
    const state = (phase: string) => screen.getByTestId('piko-install-steps').querySelector(`[data-phase=${phase}]`)?.getAttribute('data-step-state')
    expect([state('download'), state('verify'), state('install')]).toEqual(['done', 'failed', 'later'])
  })

  it('does not say nothing was left when the Studio stopped answering', async () => {
    serve(MISSING)
    vi.mocked(globalThis.fetch).mockImplementation(async (url: string | URL | Request, init?: RequestInit) => {
      const u = String(url)
      if (u === '/api/piko/install' && !init?.method) throw new TypeError('Failed to fetch')
      const body = u === '/api/piko/offer?install=1' ? { ...MISSING, install: INSTALL } : u === '/api/piko/install' ? { phase: 'download' } : MISSING
      return new Response(JSON.stringify(body), { status: u === '/api/piko/install' ? 202 : 200 })
    })
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    const said = await screen.findByText(/stopped answering/, {}, { timeout: 4000 })
    expect(said.textContent).not.toMatch(/Nothing was left/)
  })

  it('says on the done page what did not happen, and names the release installed', async () => {
    serve(MISSING, {}, [
      { phase: 'download', done: 10, total: INSTALL.size, version: 'v8.5.0' },
      { phase: 'done', version: 'v8.5.0', notes: [{ phase: 'path', text: 'The line was not added to ~/.zshrc: ~/.zshrc is not a plain file, so it was left as it is.' }] },
    ])
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await screen.findByRole('button', { name: 'Done' }, { timeout: 4000 })
    const steps = screen.getByTestId('piko-install-steps')
    expect(steps.querySelector('[data-phase=path]')).toHaveAttribute('data-step-state', 'noted')
    expect(steps).toHaveTextContent('Download pw v8.5.0')
    expect(steps).toHaveTextContent('The line was not added to ~/.zshrc')
    // The line itself, with Copy, under the steps.
    const said = screen.getByTestId('piko-path-said')
    expect(said).toHaveTextContent('To use piko in a new terminal, add this line to ~/.zshrc.')
    expect(said).toHaveTextContent(flat(MISSING.path.line))
    expect(screen.getByRole('button', { name: /copy/i })).toBeInTheDocument()
  })

  it('stops the download with Cancel', async () => {
    const calls = serve(MISSING, {}, Array(50).fill({ phase: 'download', done: 10, total: INSTALL.size }))
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await screen.findByText('Downloaded', { exact: false }).catch(() => null)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install/stop'))
  })

  it('gives the line to copy for a shell whose file the Studio does not write', async () => {
    serve({ ...MISSING, path: { line: "set path = ( ~/'.local/bin' $path )  # added by ACTIVATE Studio for piko", file: '', shell: 'tcsh', onPath: false, copy: true } })
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    expect(screen.queryByRole('checkbox', { name: 'Also use piko in a terminal' })).toBeNull()
    fireEvent.click(screen.getByText('Details', { exact: true }))
    expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent("add this line to your shell's start file (tcsh) yourself, so it finds ~/.local/bin")
  })
})

describe('The offer', () => {
  it('is read again when the window comes back to the front', async () => {
    const calls = serve(MISSING)
    render(<PWCodeEngine conversationId="c1" />)
    await waitFor(() => expect(calls.filter(c => c === 'GET /api/piko/offer')).toHaveLength(1))
    act(() => { window.dispatchEvent(new Event('focus')) })
    await waitFor(() => expect(calls.filter(c => c === 'GET /api/piko/offer')).toHaveLength(2))
  })

})

describe('The done page, where the Studio did not put piko on the PATH', () => {
  async function installTo(offer: Record<string, unknown>, done: Record<string, unknown> = { phase: 'done' }, untick = false) {
    serve(offer, {}, [done])
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    if (untick) fireEvent.click(screen.getByRole('checkbox', { name: 'Also use piko in a terminal' }))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await screen.findByRole('button', { name: 'Done' }, { timeout: 4000 })
    return screen.getByTestId('piko-install-steps')
  }
  const TCSH = { line: "set path = ( ~/'.local/bin' $path )  # added by ACTIVATE Studio for piko", file: '~/.tcshrc', shell: 'tcsh', onPath: false, copy: true }

  it('gives the line and its file for tcsh, with no step for it', async () => {
    const steps = await installTo({ ...MISSING, path: TCSH })
    expect(steps.querySelector('[data-phase=path]')).toBeNull()
    const said = screen.getByTestId('piko-path-said')
    expect(said).toHaveTextContent('To use piko in a new terminal, add this line to ~/.tcshrc.')
    expect(said).toHaveTextContent(flat(TCSH.line))
  })

  it('names no file where which one the shell reads is not certain (ksh)', async () => {
    await installTo({ ...MISSING, path: { line: MISSING.path.line, file: '', shell: 'ksh', onPath: false, copy: true } })
    expect(screen.getByTestId('piko-path-said')).toHaveTextContent("To use piko in a new terminal, add this line to your shell's start file (ksh).")
  })

  it("gives fish's line where conf.d cannot be written, for config.fish", async () => {
    const line = 'fish_add_path -g "$HOME/.local/bin"  # added by ACTIVATE Studio for piko'
    await installTo({ ...MISSING, path: { line, file: '~/.config/fish/config.fish', shell: 'fish', onPath: false, copy: true } })
    const said = screen.getByTestId('piko-path-said')
    expect(said).toHaveTextContent('add this line to ~/.config/fish/config.fish.')
    expect(said).toHaveTextContent(flat(line))
  })

  it('says a login shell reads another file, where it does not find piko', async () => {
    const bash = { ...MISSING.path, file: '~/.bashrc', shell: 'bash' }
    const steps = await installTo({ ...MISSING, path: bash }, { phase: 'done', loginFile: '~/.profile' })
    expect(steps.querySelector('[data-phase=path]')).toHaveAttribute('data-step-state', 'done')
    const said = screen.getByTestId('piko-path-said')
    expect(said).toHaveTextContent('A login shell, such as over ssh, reads ~/.profile and not ~/.bashrc. Add the line there too.')
    expect(said).toHaveTextContent(flat(bash.line))
  })

  it('says nothing of a login shell that finds it', async () => {
    await installTo({ ...MISSING, path: { ...MISSING.path, file: '~/.bashrc', shell: 'bash' } })
    expect(screen.queryByTestId('piko-path-said')).toBeNull()
  })

  it('keeps the line under Details only, where the tick was taken off', async () => {
    const steps = await installTo(MISSING, { phase: 'done' }, true)
    expect(steps.querySelector('[data-phase=path]')).toBeNull()
    expect(screen.queryByTestId('piko-path-said')).toBeNull()
    const dialog = screen.getByTestId('piko-setup-dialog')
    fireEvent.click(screen.getByText('Details', { exact: true }))
    expect(dialog).toHaveTextContent('To use piko in a new terminal, add this line to ~/.zshrc.')
    expect(dialog).toHaveTextContent(flat(MISSING.path.line))
  })
})

describe("Install and use's Done", () => {
  const WITH_ENDPOINT = { ...MISSING, endpoint: { host: 'lab.example.org', carries: true, keeps: 'file', kept: true } }

  it('moves the open chat to piko on the model handed, once, reads the chat again for its line, and counts as choosing piko', async () => {
    loadConversation.mockClear()
    // The Studio's assistant answers on coder: Install and use says so.
    localStorage.setItem('aiChat.model', JSON.stringify('coder'))
    const calls = serve(WITH_ENDPOINT, {}, [{ phase: 'endpoint' }, { phase: 'start' }, { phase: 'done', model: 'inference-server/lab/coder' }])
    // Two engine buttons listening: the chat moves once.
    render(<><PWCodeEngine conversationId="c1" /><PWCodeEngine conversationId="c1" /><PikoSetupDialog /></>)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
    await waitFor(() => expect(calls.some(c => c.startsWith('POST /api/piko/install ') && JSON.parse(c.slice('POST /api/piko/install '.length)).chatModel === 'coder')).toBe(true))
    // The line names the model, so a wrong pick is seen.
    await waitFor(() => expect(calls).toContain('PUT /api/chat/conversations/c1/engine {"engine":"pwcode","say":true,"model":"inference-server/lab/coder"}'), { timeout: 4000 })
    expect(calls.filter(c => c.startsWith('PUT /api/chat/conversations/c1/engine'))).toHaveLength(1)
    expect(pickedModel('c1')?.model).toBe('inference-server/lab/coder')
    await waitFor(() => expect(loadConversation).toHaveBeenCalledWith('c1'))
    expect(localStorage.getItem('ade-chat-engine')).toBe('pwcode')
  })

  it('with no model to start on moves the chat still, and picks none for it', async () => {
    const calls = serve(WITH_ENDPOINT, {}, [{ phase: 'endpoint' }, { phase: 'start' }, { phase: 'done' }])
    render(<><PWCodeEngine conversationId="c3" /><PikoSetupDialog /></>)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
    await waitFor(() => expect(calls).toContain('PUT /api/chat/conversations/c3/engine {"engine":"pwcode","say":true}'), { timeout: 4000 })
    expect(pickedModel('c3')).toBeUndefined()
    expect(localStorage.getItem('ade-chat-engine')).toBe('pwcode')
  })

  it('with Sign in to ACTIVATE moves nothing', async () => {
    const calls = serve(WITH_ENDPOINT, {}, [{ phase: 'done' }])
    render(<><PWCodeEngine conversationId="c2" /><PikoSetupDialog /></>)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    fireEvent.click(await screen.findByRole('radio', { name: 'Sign in to ACTIVATE' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Install' }))
    await screen.findByRole('button', { name: 'Done' }, { timeout: 4000 })
    expect(calls.filter(c => c.includes('/engine') && c.startsWith('PUT'))).toHaveLength(0)
    expect(pickedModel('c2')).toBeUndefined()
    expect(localStorage.getItem('ade-chat-engine')).toBeNull()
  })
})
