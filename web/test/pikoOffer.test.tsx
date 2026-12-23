import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c1', messages: [] }, isStreaming: false, loadConversation: vi.fn(async () => {}) }),
}))
vi.mock('../src/code/AgentModelControls', () => ({ AgentModelControls: () => null }))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { PikoSetupDialog } from '../src/components/PikoSetup'
import { forgetEngines } from '../src/chatEngine'
import { PIKO_SETUP_EVENT, PIKO_WHAT } from '../src/pwcode/pikoOffer'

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
const INSTALL = { version: 'v8.3.0', size: 34532534, from: 'activate.parallel.works', to: '~/.local/bin', kind: 'pw', sha256: '717f80' }

function serve(offer: Record<string, unknown>, more: Partial<typeof engine> = {}, progress: Record<string, unknown>[] = []) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    const body = url.startsWith('/api/chat/engine') ? { ...engine, ...more }
      : url === '/api/piko/offer' ? offer
      : url === '/api/piko/offer?install=1' ? { ...offer, install: INSTALL }
      : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'download', total: INSTALL.size }
      : url === '/api/piko/install' ? (progress.shift() ?? { phase: 'done' })
      : url === '/api/config' ? { platform: false } : {}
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

  it('changes nothing where piko answers already under a sign-in', async () => {
    serve({ state: 'ready' }, { pwcode: true, reason: null as unknown as string })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle('What answers this conversation: piko or the Studio'))
    expect((await screen.findAllByRole('button', { name: /^Studio/ })).length).toBeGreaterThan(0)
    expect(screen.queryByTestId('piko-offer-row')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Install piko' })).toBeNull()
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

  it('says why it failed, and that nothing was left half installed', async () => {
    serve(MISSING, {}, [{ phase: 'failed', error: 'pw-darwin-arm64 does not match the digest in the signed manifest: it was not kept' }])
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    await waitFor(() => expect(screen.getByTestId('piko-setup-dialog')).toHaveTextContent('32.93 MB'))
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    expect(await screen.findByText(/does not match the digest in the signed manifest: it was not kept Nothing was left half installed\./, {}, { timeout: 4000 })).toBeInTheDocument()
  })
})
