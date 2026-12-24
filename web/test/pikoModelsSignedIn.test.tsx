import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoSection } from '../src/components/PikoSection'
import { forgetEndpointModels } from '../src/pwcode/endpoints'

const LINE = 'export PATH="$HOME/.local/bin:$PATH"  # added by ACTIVATE Studio for piko'
const OURS = {
  state: 'no-model',
  installed: { path: '/home/ada/.local/bin/pw', kind: 'pw', version: 'v8.3.0' },
  ours: true,
  path: { line: LINE, file: '~/.zshrc', onPath: false, added: true },
  update: { version: 'v8.5.0' },
}

type Answer = { status?: number; body: unknown }

/** Serves the offer and answers each POST in turn; records every request. */
function serve(offer: Record<string, unknown>, posts: Record<string, Answer[]> = {}, progress: unknown[] = []) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    calls.push(`${method} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    let a: Answer = { body: {} }
    if (method === 'POST') a = posts[url]?.shift() ?? { status: 500, body: { error: 'unexpected' } }
    else if (url.startsWith('/api/piko/offer')) a = { body: offer }
    else if (url === '/api/config') a = { body: { platform: true } }
    else if (url === '/api/piko/models') a = { body: { models: listed, failed: [] } }
    // The last answer stays, as the server's does.
    else if (url === '/api/piko/update') a = { body: (progress.length > 1 ? progress.shift() : progress[0]) ?? { phase: 'idle' } }
    return new Response(JSON.stringify(a.body), { status: a.status ?? 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

/** The models of piko's list, as GET /api/piko/models gives them. */
let listed: unknown[] = []
afterEach(() => { vi.unstubAllGlobals(); listed = []; forgetEndpointModels() })

describe('Settings, piko, with an ACTIVATE sign-in', () => {
  it('after Remove piko, says piko will answer through that sign-in once installed', async () => {
    serve({ state: 'missing' })
    render(<PikoSection />)
    await waitFor(() => expect(screen.getByTestId('piko-models-say')).toHaveTextContent("Once piko is installed, it answers with ACTIVATE's models through your ACTIVATE sign-in, which is under Settings, Accounts, or with an endpoint you give it."))
  })
})
