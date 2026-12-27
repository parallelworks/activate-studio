import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoSection } from '../src/components/PikoSection'
import { GIVEN } from '../src/components/PikoGiveEndpoint'
import { endpointModelsRead, forgetEndpointModels, useEndpointModels } from '../src/pwcode/endpoints'

// piko installed and signed in to ACTIVATE: the offer says ready with no
// endpoint, as it does once an endpoint is added in Settings afterwards.
const READY = {
  state: 'ready',
  signIn: 'pw',
  installed: { path: '/home/ada/.local/bin/pw', kind: 'pw', version: 'v8.6.0' },
  ours: true,
}
const MINE = { name: 'mine', host: 'lab.example.org', ours: true, models: ['coder'] }
const CODER = { id: 'inference-server/mine/coder', model: 'coder', endpoint: 'mine', host: 'lab.example.org', ours: true }

interface Served {
  calls: string[]
  studio: Record<string, unknown> | null
  entries: unknown[]
  models: unknown[]
  progress: unknown[]
  post?: { status: number; body: unknown }
}

/** The Studio as the section reads it; every request is recorded. */
function serve(s: Served) {
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    s.calls.push(`${method} ${url}${typeof init?.body === 'string' ? ' ' + init.body : ''}`)
    let body: unknown = {}
    let status = 200
    if (method === 'POST' && url === '/api/piko/install') {
      ({ status, body } = s.post ?? { status: 202, body: { phase: 'endpoint' } })
    } else if (method !== 'GET') {
      status = 500
    } else if (url.startsWith('/api/piko/offer')) body = READY
    else if (url === '/api/piko/endpoints') body = { endpoints: s.entries, ...(s.studio ? { studio: s.studio } : {}) }
    else if (url === '/api/piko/models') body = { models: s.models, failed: [] }
    else if (url === '/api/piko/install') body = (s.progress.length > 1 ? s.progress.shift() : s.progress[0]) ?? { phase: 'idle' }
    else if (url === '/api/piko/update') body = { phase: 'idle' }
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  }))
}

/** What a new piko chat's model picker reads. */
function PickerModels() {
  const list = useEndpointModels()
  return <p data-testid="picker">{endpointModelsRead(list) ? list.models.map(m => m.id).join(',') || 'none' : 'not read'}</p>
}

afterEach(() => { vi.unstubAllGlobals(); forgetEndpointModels(); localStorage.clear() })

describe('Settings, piko: the Studio endpoint added after piko', () => {
  it('Give it to piko makes the dialog\'s request alone, and the picker has its models at once', async () => {
    localStorage.setItem('ade-chat-engine', 'studio')
    const s: Served = {
      calls: [], studio: { host: 'lab.example.org', carries: true, keeps: 'file', kept: true }, entries: [], models: [],
      progress: [{ phase: 'endpoint' }, { phase: 'start' }, { phase: 'done', model: CODER.id }],
    }
    serve(s)
    render(<><PikoSection /><PickerModels /></>)
    const give = await screen.findByRole('button', { name: 'Give it to piko' })
    expect(screen.getByTestId('piko-give-endpoint')).toHaveTextContent('Your endpoint at lab.example.org')
    expect(screen.getByTestId('piko-key-kept')).toHaveTextContent('piko keeps the key on this computer, in a file only you can read.')
    await waitFor(() => expect(screen.getByTestId('picker')).toHaveTextContent('none'))

    // The hand-over is done: the entry is piko's, and its model is listed.
    s.entries = [MINE]
    s.models = [CODER]
    s.studio = { ...s.studio, handed: 'mine' }
    fireEvent.click(give)
    expect(await screen.findByTestId('piko-given', {}, { timeout: 4000 })).toHaveTextContent(GIVEN)
    expect(screen.getByTestId('picker')).toHaveTextContent(CODER.id)
    await waitFor(() => expect(screen.getByTestId('piko-entry')).toHaveTextContent('given to piko by the Studio'))

    // The one change asked of the Studio: what answers new chats, and the
    // model of any chat, are left alone (no switch, no model sent).
    expect(s.calls.filter(c => !c.startsWith('GET '))).toEqual(['POST /api/piko/install {"useEndpoint":true}'])
    expect(localStorage.getItem('ade-chat-engine')).toBe('studio')
  })

  it('says the server\'s reason where piko cannot take it, with no button', async () => {
    serve({ calls: [], studio: { host: 'activate.example.org', carries: false, why: 'it is ACTIVATE itself: sign piko in to ACTIVATE instead' }, entries: [], models: [], progress: [] })
    render(<PikoSection />)
    const why = await screen.findByTestId('piko-give-why')
    expect(why).toHaveTextContent('piko cannot take it: it is ACTIVATE itself: sign piko in to ACTIVATE instead. Change it under Settings, Accounts.')
    expect(screen.queryByRole('button', { name: 'Give it to piko' })).toBeNull()
  })

  it('is not offered once piko has it, nor where the Studio has no endpoint', async () => {
    const s: Served = { calls: [], studio: { host: 'lab.example.org', carries: true, handed: 'mine' }, entries: [MINE], models: [CODER], progress: [] }
    serve(s)
    const { unmount } = render(<PikoSection />)
    await screen.findByTestId('piko-entry')
    expect(screen.queryByTestId('piko-give-endpoint')).toBeNull()
    unmount()
    serve({ calls: [], studio: null, entries: [], models: [], progress: [] })
    render(<PikoSection />)
    await screen.findByTestId('piko-models-say')
    await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([u]) => u === '/api/piko/endpoints')).toBe(true))
    expect(screen.queryByTestId('piko-give-endpoint')).toBeNull()
  })

  it('says what failed, and offers the press again', async () => {
    const s: Served = {
      calls: [], studio: { host: 'lab.example.org', carries: true }, entries: [], models: [],
      progress: [{ phase: 'failed', step: 'start', error: 'piko has your endpoint, and did not start: no room for its socket' }],
    }
    serve(s)
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Give it to piko' }))
    expect(await screen.findByText(/did not start/)).toHaveTextContent('piko has your endpoint, and did not start: no room for its socket.')
    expect(screen.getByRole('button', { name: 'Give it to piko' })).toBeEnabled()
  })
})
