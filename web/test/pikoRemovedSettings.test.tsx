import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoSection } from '../src/components/PikoSection'
import { forgetEndpointModels } from '../src/pwcode/endpoints'
import { PIKO_OFFER_EVENT } from '../src/pwcode/pikoOffer'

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

// The Studio here has no ACTIVATE sign-in: /api/config says no platform.
describe('Settings, piko, with no ACTIVATE sign-in', () => {
  it('after Remove piko, says what piko will answer with once installed, and names no sign-in it does not have', async () => {
    serve({ state: 'missing' })
    render(<PikoSection />)
    const say = await screen.findByTestId('piko-models-say')
    expect(say).toHaveTextContent("Once piko is installed, it answers with an endpoint you give it, or with ACTIVATE's models after an ACTIVATE sign-in under Settings, Accounts.")
    expect(say).not.toHaveTextContent('through your ACTIVATE sign-in')
  })

  it('installed with no model, says it has none yet and how to give it one', async () => {
    serve({ ...OURS, state: 'no-model' })
    render(<PikoSection />)
    const say = await screen.findByTestId('piko-models-say')
    expect(say).toHaveTextContent('piko has no model to answer with yet: give it an endpoint, or sign in with ACTIVATE under Settings, Accounts.')
    expect(say).not.toHaveTextContent('through your ACTIVATE sign-in')
  })

  it("Remove piko's question names clusters and the sign-in only where something goes through that pw", async () => {
    serve({ ...OURS, removal: {} })
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Remove piko' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('piko stops first; your sessions stay saved, and Install puts it back.')
    expect(dialog).not.toHaveTextContent('reaches clusters')
  })

  it('says what Remove piko takes away with an "and" where there is no PATH line', async () => {
    serve({ ...OURS, path: { line: LINE, file: '~/.zshrc', onPath: true, added: false } })
    render(<PikoSection />)
    await screen.findByRole('button', { name: 'Remove piko' })
    expect(screen.getByText(/^Takes away the pw/)).toHaveTextContent('Takes away the pw the Studio installed at /home/ada/.local/bin/pw and the piko beside it. Your sessions stay saved.')
  })

  it('says what Remove took until piko is installed again on the same page', async () => {
    const offer: Record<string, unknown> = { ...OURS }
    serve(offer, { '/api/piko/remove': [{ body: { removed: ['/home/ada/.local/bin/pw'] } }] })
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Remove piko' }))
    for (const k of Object.keys(offer)) delete offer[k]
    offer.state = 'missing'
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove piko' }))
    expect(await screen.findByText(/^Removed \/home\/ada\/\.local\/bin\/pw\./)).toBeInTheDocument()
    await screen.findByText(/^piko is not on this computer\./)
    // Installed again (the setup dialog tells the page as it ends).
    Object.assign(offer, OURS)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_OFFER_EVENT)) })
    await screen.findByTestId('piko-installed')
    await waitFor(() => expect(screen.queryByText(/^Removed /)).toBeNull())
  })

  it('and lists the three where there is one', async () => {
    serve(OURS)
    render(<PikoSection />)
    await screen.findByRole('button', { name: 'Remove piko' })
    expect(screen.getByText(/^Takes away the pw/)).toHaveTextContent("Takes away the pw the Studio installed at /home/ada/.local/bin/pw, the piko beside it and the Studio's line in ~/.zshrc. Your sessions stay saved.")
  })
})
