import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { keyKeptLine, PikoSetupDialog } from '../src/components/PikoSetup'
import { PIKO_SETUP_EVENT } from '../src/pwcode/pikoOffer'

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const INSTALL = { version: 'v8.3.0', size: 34532534, from: 'activate.parallel.works', to: '~/.local/bin', kind: 'pw', sha256: '717f80' }
const ENDPOINT = { host: 'lab.example.org', carries: true, keeps: 'file', kept: true }
const offerWith = (endpoint: Record<string, unknown>, state = 'missing') => ({ state, endpoint, path: { line: 'x', file: '~/.zshrc', onPath: true } })

function serve(offer: Record<string, unknown>, progress: Record<string, unknown>[]) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    const body = url === '/api/piko/offer' ? offer
      : url === '/api/piko/offer?install=1' ? { ...offer, install: INSTALL }
      : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'download' }
      : url === '/api/piko/install' ? (progress.shift() ?? { phase: 'done' }) : {}
    return new Response(JSON.stringify(body), { status: init?.method === 'POST' ? 202 : 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { vi.unstubAllGlobals(); location.hash = '' })

const opened = async () => {
  render(<PikoSetupDialog />)
  act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
  return screen.findByTestId('piko-setup-dialog')
}

describe('Install and use', () => {
  it('installs and gives piko the endpoint in one press, the steps one list, and says first where piko keeps the key', async () => {
    const calls = serve(offerWith(ENDPOINT), [{ phase: 'endpoint' }, { phase: 'start' }, { phase: 'done' }])
    const dialog = await opened()
    expect(await screen.findByRole('radio', { name: 'Use my endpoint' })).toBeChecked()
    expect(screen.getByTestId('piko-key-kept')).toHaveTextContent('piko keeps the key on this computer, in a file only you can read.')
    fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install {"install":true,"useEndpoint":true,"addPath":false}'))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument(), { timeout: 4000 })
    expect([...screen.getByTestId('piko-install-steps').querySelectorAll('li')].map(li => li.getAttribute('data-phase'))).toEqual(['download', 'verify', 'install', 'endpoint', 'start'])
    expect(dialog).toHaveTextContent('piko answers this chat next, with lab.example.org.')
  })

  it('with Sign in to ACTIVATE installs alone, and the done page opens the sign-in', async () => {
    const calls = serve(offerWith(ENDPOINT), [{ phase: 'done' }])
    await opened()
    fireEvent.click(await screen.findByRole('radio', { name: 'Sign in to ACTIVATE' }))
    // Each choice says its own line, under it.
    expect(screen.getByRole('radio', { name: 'Use my endpoint' }).closest('label')).toHaveTextContent('piko keeps the key on this computer')
    expect(screen.getByRole('radio', { name: 'Sign in to ACTIVATE' }).closest('label')).toHaveTextContent('Opens Settings, Accounts after the install.')
    expect(screen.getByRole('radiogroup', { name: 'Model' })).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: 'Install' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install {"install":true,"useEndpoint":false,"addPath":false}'))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign in to ACTIVATE' }, { timeout: 4000 }))
    expect(location.hash).toContain('activate')
  })

  it('with piko here gives the endpoint alone, and a start that failed says its step', async () => {
    const calls = serve(offerWith({ ...ENDPOINT, keeps: 'keychain' }, 'endpoint'), [{ phase: 'failed', step: 'start', error: 'piko has your endpoint, and did not start: no socket' }])
    const dialog = await opened()
    expect(await screen.findByTestId('piko-key-kept')).toHaveTextContent('piko keeps the key on this computer, in the Keychain.')
    fireEvent.click(screen.getByRole('button', { name: 'Use this endpoint' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/install {"install":false,"useEndpoint":true,"addPath":false}'))
    await waitFor(() => expect(dialog).toHaveTextContent('piko has your endpoint, and did not start: no socket'))
    expect(screen.getByTestId('piko-install-steps').querySelector('[data-phase="start"]')).toHaveAttribute('data-step-state', 'failed')
  })
})

describe('a step after the install that failed', () => {
  for (const step of ['endpoint', 'start'] as const) {
    it(`(${step}) is tried again alone, with the steps done still ticked`, async () => {
      const progress = [{ phase: 'failed', step, error: `${step} failed` }, { phase: 'done' }]
      let offer: Record<string, unknown> = offerWith(ENDPOINT)
      const calls: string[] = []
      vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
        calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
        const body = url.startsWith('/api/piko/offer') ? { ...offer, ...(offer.state === 'missing' && url.includes('install=1') ? { install: INSTALL } : {}) }
          : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'endpoint' }
          : url === '/api/piko/install' ? (progress.shift() ?? { phase: 'done' }) : {}
        return new Response(JSON.stringify(body), { status: init?.method === 'POST' ? 202 : 200, headers: { 'Content-Type': 'application/json' } })
      }))
      const dialog = await opened()
      fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
      // piko is here now, and its list has the entry: the offer read again
      // says ready, with no endpoint to give.
      offer = { state: 'ready', signIn: 'endpoint' }
      await waitFor(() => expect(dialog).toHaveTextContent(`${step} failed`))
      const tryAgain = await screen.findByRole('button', { name: 'Try again' })
      const state = (id: string) => screen.getByTestId('piko-install-steps').querySelector(`[data-phase="${id}"]`)?.getAttribute('data-step-state')
      expect(state('install')).toBe('done')
      expect(state(step)).toBe('failed')
      fireEvent.click(tryAgain)
      await waitFor(() => expect(calls.filter(c => c.startsWith('POST /api/piko/install'))).toEqual([
        'POST /api/piko/install {"install":true,"useEndpoint":true,"addPath":false}',
        'POST /api/piko/install {"install":false,"useEndpoint":true,"addPath":false}',
      ]))
      await waitFor(() => expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument(), { timeout: 4000 })
      expect(state('download')).toBe('done')
      expect(state('start')).toBe('done')
      expect(screen.getByTestId('piko-install-steps')).toHaveAttribute('aria-label', 'Installing piko')
      expect(screen.getByRole('heading', { name: 'Install piko' })).toBeInTheDocument()
      expect(dialog).toHaveTextContent('piko answers this chat next, with lab.example.org.')
    })
  }

  // The endpoint refused the key the install gave piko: piko's list gives
  // none of its models, so the dialog ends there, in one sentence, with
  // Settings, Accounts as the way out, and does not tick its last steps or
  // offer Try again, which would change nothing.
  it('where the endpoint refused the key, ends there with the way to Settings, Accounts', async () => {
    const REFUSED = 'lab.example.org refused the key. Put the right key in Settings, Accounts: piko is given it as you save it.'
    let offer: Record<string, unknown> = offerWith(ENDPOINT)
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      const body = url.startsWith('/api/piko/offer') ? { ...offer, ...(offer.state === 'missing' && url.includes('install=1') ? { install: INSTALL } : {}) }
        : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'endpoint' }
        : url === '/api/piko/install' ? { phase: 'failed', step: 'endpoint', accounts: true, error: REFUSED } : {}
      return new Response(JSON.stringify(body), { status: init?.method === 'POST' ? 202 : 200, headers: { 'Content-Type': 'application/json' } })
    }))
    const dialog = await opened()
    fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
    offer = { state: 'ready', signIn: 'endpoint' }
    await waitFor(() => expect(dialog).toHaveTextContent(REFUSED))
    const state = (id: string) => screen.getByTestId('piko-install-steps').querySelector(`[data-phase="${id}"]`)?.getAttribute('data-step-state')
    expect(state('install')).toBe('done')
    expect(state('endpoint')).toBe('failed')
    expect(state('start')).toBe('later')
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    expect(dialog).not.toHaveTextContent('piko answers this chat next')
    // Once the key is right the offer is ready: nothing is left to press,
    // and the dialog asks for no press.
    expect(dialog).not.toHaveTextContent(/press Install|Install again/)
    fireEvent.click(screen.getByRole('button', { name: 'Open Settings, Accounts' }))
    expect(location.hash).toBe('#view=settings:accounts?open=endpoint')
  })

  // No folder has room for piko's socket, even the short link, because the
  // computer's name takes it: trying again meets the same, so only Close.
  it('where piko cannot start for a path that has no room, says why and offers only Close', async () => {
    const NO_ROOM = "piko could not start: this computer's name (a-build-node-with-a-very-long-name.cluster.example.org, 54 characters) is part of the path of piko's socket, and leaves no room for it even in /run/user/1000/e1a2b3c4d (105 characters, 103 at most)."
    let offer: Record<string, unknown> = offerWith(ENDPOINT)
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      const body = url.startsWith('/api/piko/offer') ? { ...offer, ...(offer.state === 'missing' && url.includes('install=1') ? { install: INSTALL } : {}) }
        : url === '/api/piko/install' && init?.method === 'POST' ? { phase: 'endpoint' }
        : url === '/api/piko/install' ? { phase: 'failed', step: 'start', same: true, error: NO_ROOM } : {}
      return new Response(JSON.stringify(body), { status: init?.method === 'POST' ? 202 : 200, headers: { 'Content-Type': 'application/json' } })
    }))
    const dialog = await opened()
    fireEvent.click(await screen.findByRole('button', { name: 'Install and use my endpoint' }))
    offer = { state: 'ready', signIn: 'endpoint', endpoint: ENDPOINT, notStarted: NO_ROOM }
    await waitFor(() => expect(dialog).toHaveTextContent(NO_ROOM))
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Use this endpoint' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByTestId('piko-setup-dialog')).toBeNull())
  })

  it('where only the endpoint is given, says it sets piko up', async () => {
    serve(offerWith(ENDPOINT, 'endpoint'), [{ phase: 'start' }, { phase: 'start' }, { phase: 'done' }])
    await opened()
    fireEvent.click(await screen.findByRole('button', { name: 'Use this endpoint' }))
    expect(await screen.findByRole('button', { name: 'Working…' })).toBeDisabled()
    expect(screen.getByTestId('piko-install-steps')).toHaveAttribute('aria-label', 'Setting up piko')
  })
})

describe('Details', () => {
  it('says where chats go with the endpoint, names the person\'s own MCP servers, and that commands there are not signed in', async () => {
    serve(offerWith({ ...ENDPOINT, mcp: ['docs', 'tracker'] }), [])
    await opened()
    fireEvent.click(await screen.findByText('Details'))
    const d = await screen.findByTestId('piko-endpoint-details')
    expect(d).toHaveTextContent('piko sends chats on this endpoint to lab.example.org and nowhere else, with an ACTIVATE sign-in or without.')
    expect(d).toHaveTextContent('In a terminal, piko can also read web pages, without asking.')
    // Details is in parts, each with its heading.
    expect(d).toHaveTextContent(/^Where your chats go/)
    expect(screen.getByText('What it installs')).toBeInTheDocument()
    expect(d).toHaveTextContent('Your own MCP servers connect too, when a session starts: docs, tracker.')
    expect(d).toHaveTextContent('pw clusters ls there says you are not signed in, even where you are.')
    fireEvent.click(screen.getByRole('radio', { name: 'Sign in to ACTIVATE' }))
    expect(screen.queryByTestId('piko-endpoint-details')).toBeNull()
  })

  it('names no MCP servers where the person has none', async () => {
    serve(offerWith(ENDPOINT), [])
    await opened()
    fireEvent.click(await screen.findByText('Details'))
    expect(await screen.findByTestId('piko-endpoint-details')).not.toHaveTextContent('MCP')
  })
})

describe('another piko first', () => {
  it('says the program the server found first on the PATH, as install.sh does', async () => {
    serve({ ...offerWith(ENDPOINT), otherPiko: '/opt/tools/bin/piko' }, [])
    await opened()
    expect(await screen.findByText('/opt/tools/bin/piko')).toBeInTheDocument()
    expect(screen.getByText(/Another program called piko comes first in a terminal here/)).toBeInTheDocument()
  })
})

describe('the key sentence', () => {
  it('says piko keeps a key the Studio holds only while it runs', () => {
    expect(keyKeptLine({ host: 'lab', carries: true, keeps: 'keychain', kept: false }))
      .toBe('This Studio holds the key for lab only while it runs. piko keeps it on this computer, in the Keychain, until you remove the endpoint.')
  })
})
