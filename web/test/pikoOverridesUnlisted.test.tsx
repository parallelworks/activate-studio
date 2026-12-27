import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoEndpoints } from '../src/components/PikoEndpoints'
import { forgetEndpointModels } from '../src/pwcode/endpoints'
import type { PikoOffer } from '../src/pwcode/pikoOffer'

const OFFER = { state: 'ready', installed: { path: '/home/ada/.local/bin/pw', kind: 'pw', version: 'v8.6.0' } } as unknown as PikoOffer

/** piko's list and the models its endpoints gave; read: the entry's models were read from its endpoint just now. */
function serve(entry: Record<string, unknown>, models: string[], read: boolean) {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    let body: unknown = {}
    if (url === '/api/piko/endpoints') body = { endpoints: [entry] }
    else if (url === '/api/piko/models') body = {
      models: models.map(m => ({ id: `inference-server/lab/${m}`, model: m, endpoint: 'lab', host: '127.0.0.1' })),
      failed: [], entries: [{ endpoint: 'lab', read }],
    }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
}

afterEach(() => { vi.unstubAllGlobals(); forgetEndpointModels() })

describe("Settings, piko: settings in piko's file for a model the endpoint does not list", () => {
  it('says each one, by its exact name', async () => {
    serve({ name: 'lab', host: '127.0.0.1', overrides: ['Granite-3B', 'granite-3b', 'qwen'] }, ['granite-3b'], true)
    render(<PikoEndpoints offer={OFFER} />)
    await waitFor(() => expect(screen.getAllByTestId('piko-override-unlisted')).toHaveLength(2))
    expect(screen.getAllByTestId('piko-override-unlisted').map(p => p.textContent)).toEqual([
      "piko's file has settings for Granite-3B, which this endpoint does not list.",
      "piko's file has settings for qwen, which this endpoint does not list.",
    ])
  })

  it('says nothing while the endpoint has not given its list', async () => {
    serve({ name: 'lab', host: '127.0.0.1', overrides: ['qwen'] }, [], false)
    render(<PikoEndpoints offer={OFFER} />)
    await screen.findByTestId('piko-entry')
    await new Promise(r => setTimeout(r, 50))
    expect(screen.queryByTestId('piko-override-unlisted')).toBeNull()
  })

  it('counts an entry with fixed models as listed', async () => {
    serve({ name: 'lab', host: '127.0.0.1', models: ['coder'], overrides: ['coder', 'writer'] }, [], false)
    render(<PikoEndpoints offer={OFFER} />)
    expect(await screen.findByTestId('piko-override-unlisted')).toHaveTextContent("piko's file has settings for writer, which this endpoint does not list.")
  })
})
