import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { NEW_CHAT_HAS_IT, PikoEndpoints, SET_IN_FILE } from '../src/components/PikoEndpoints'
import { forgetEndpointModels } from '../src/pwcode/endpoints'
import { parseSize, sizeSaid, suggestedSize } from '../src/pwcode/contextSizes'
import type { PikoOffer } from '../src/pwcode/pikoOffer'

const OFFER = { state: 'ready', installed: { path: '/home/ada/.local/bin/pw', kind: 'pw', version: 'v8.6.0' } } as unknown as PikoOffer

type Entry = Record<string, unknown>

/** piko's list as GET /api/piko/endpoints and /api/piko/models give it;
 *  a PUT of a size answers with the list it leaves (put). */
function serve(entries: Entry[], models: { endpoint: string; model: string }[], put?: (body: { model: string; tokens: number }) => { status?: number; body: unknown }) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    calls.push(`${method} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    let a: { status?: number; body: unknown } = { body: {} }
    if (method === 'PUT' && put) a = put(JSON.parse(String(init?.body)))
    else if (url === '/api/piko/endpoints') a = { body: { endpoints: entries } }
    else if (url === '/api/piko/models') a = { body: { models: models.map(m => ({ id: `inference-server/${m.endpoint}/${m.model}`, host: 'gw.example.org', ...m })), failed: [] } }
    return new Response(JSON.stringify(a.body), { status: a.status ?? 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { vi.unstubAllGlobals(); forgetEndpointModels() })

const row = (model: string) => screen.getAllByTestId('piko-size').find(li => li.getAttribute('data-model') === model)!

describe("Settings, piko: each model's context size", () => {
  it('says the size the endpoint reports, and where it reports none, what piko uses', async () => {
    serve([{ name: 'gw', host: 'gw.example.org', ours: true, sizes: { 'big-1m': { tokens: 1_000_000, by: 'endpoint' } } }],
      [{ endpoint: 'gw', model: 'big-1m' }, { endpoint: 'gw', model: 'quiet' }])
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-size')).toHaveLength(2))
    expect(within(row('big-1m')).getByTestId('piko-size-said')).toHaveTextContent('1,000,000 tokens, as its endpoint reports.')
    expect(within(row('quiet')).getByTestId('piko-size-said')).toHaveTextContent('Not reported, piko uses 128k.')
    // Nothing guessed is shown as a fact: no suggestion for a family with
    // no published size.
    expect(within(row('quiet')).queryByTestId('piko-size-suggested')).toBeNull()
  })

  it('sets a size where the endpoint reports none, and says a new chat has it', async () => {
    const entry = { name: 'gw', host: 'gw.example.org', ours: true, sizes: {} as Record<string, unknown> }
    const calls = serve([entry], [{ endpoint: 'gw', model: 'quiet' }], b => {
      entry.sizes = { [b.model]: { tokens: b.tokens, by: 'you' } }
      return { body: { endpoints: [entry] } }
    })
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-size')).toHaveLength(1))
    fireEvent.click(within(row('quiet')).getByRole('button', { name: 'Set size' }))
    const field = screen.getByLabelText('Context size of quiet, in tokens')
    fireEvent.change(field, { target: { value: '1M' } })
    expect(screen.getByText('1,000,000 tokens')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(within(row('quiet')).getByTestId('piko-size-said')).toHaveTextContent('1,000,000 tokens, set by you.'))
    expect(calls).toContain('PUT /api/piko/endpoints/gw/sizes {"model":"quiet","tokens":1000000}')
    expect(screen.getByTestId('piko-size-saved')).toHaveTextContent(NEW_CHAT_HAS_IT)
    // Clear takes it away.
    fireEvent.click(within(row('quiet')).getByRole('button', { name: 'Clear' }))
    await waitFor(() => expect(calls).toContain('PUT /api/piko/endpoints/gw/sizes {"model":"quiet","tokens":0}'))
  })

  it("offers a family's published size as a press, never as the model's own", async () => {
    const entry = { name: 'gw', host: 'gw.example.org', ours: true, sizes: {} as Record<string, unknown> }
    const calls = serve([entry], [{ endpoint: 'gw', model: 'openai/gpt-4.1-mini' }], b => {
      entry.sizes = { [b.model]: { tokens: b.tokens, by: 'you' } }
      return { body: { endpoints: [entry] } }
    })
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-size')).toHaveLength(1))
    expect(within(row('openai/gpt-4.1-mini')).getByTestId('piko-size-said')).toHaveTextContent('Not reported, piko uses 128k.')
    fireEvent.click(within(row('openai/gpt-4.1-mini')).getByTestId('piko-size-suggested'))
    await waitFor(() => expect(calls).toContain('PUT /api/piko/endpoints/gw/sizes {"model":"openai/gpt-4.1-mini","tokens":1047576}'))
    await waitFor(() => expect(within(row('openai/gpt-4.1-mini')).getByTestId('piko-size-said')).toHaveTextContent('1,047,576 tokens, set by you.'))
  })

  it('shows what the person set in the file, and says where an entry made in a terminal is set, with no field', async () => {
    serve([
      { name: 'gw', host: 'gw.example.org', ours: true, sizes: { big: { tokens: 1_000_000, by: 'file' } } },
      { name: 'mine', host: 'lab.example.org', sizes: { set: { tokens: 200_000, by: 'file' } } },
    ], [{ endpoint: 'gw', model: 'big' }, { endpoint: 'mine', model: 'set' }, { endpoint: 'mine', model: 'unset' }])
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-size')).toHaveLength(3))
    expect(within(row('big')).getByTestId('piko-size-said')).toHaveTextContent("1,000,000 tokens, set by you in piko's file.")
    const mine = screen.getAllByTestId('piko-entry').find(s => s.getAttribute('data-entry') === 'mine')!
    expect(mine).toHaveTextContent('made in a terminal')
    expect(within(row('set')).getByTestId('piko-size-said')).toHaveTextContent("200,000 tokens, set by you in piko's file.")
    expect(within(mine).queryByRole('button')).toBeNull()
    expect(mine).toHaveTextContent(SET_IN_FILE)
  })

  it("says the Studio's answer where a size is not saved", async () => {
    serve([{ name: 'gw', host: 'gw.example.org', ours: true, sizes: {} }], [{ endpoint: 'gw', model: 'quiet' }],
      () => ({ status: 422, body: { error: "piko's list is being changed by piko: its lock was held for longer than 10s" } }))
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-size')).toHaveLength(1))
    fireEvent.click(screen.getByRole('button', { name: 'Set size' }))
    fireEvent.change(screen.getByLabelText('Context size of quiet, in tokens'), { target: { value: '256000' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText(/being changed by piko/)).toBeInTheDocument()
  })
})

describe('context sizes', () => {
  it('reads a size typed in any of the usual ways, and nothing else', () => {
    expect(parseSize('1000000')).toBe(1_000_000)
    expect(parseSize('1,000,000')).toBe(1_000_000)
    expect(parseSize('1M')).toBe(1_000_000)
    expect(parseSize('128k')).toBe(128_000)
    expect(parseSize('1.5m')).toBe(1_500_000)
    for (const bad of ['', '0', '-5', 'lots', '1e6', '200000000']) expect(parseSize(bad)).toBeNull()
  })

  it('suggests only for a family plainly named', () => {
    expect(suggestedSize('gpt-4.1')).toEqual({ tokens: 1_047_576, family: 'GPT-4.1' })
    expect(suggestedSize('gemini-2.5-pro-preview')).toEqual({ tokens: 1_048_576, family: 'Gemini 2.5 Pro' })
    expect(suggestedSize('my-gpt-4.1-finetune')).toBeNull()
    expect(suggestedSize('qwen3-coder')).toBeNull()
    expect(sizeSaid(undefined)).toBe('Not reported, piko uses 128k.')
  })
})
