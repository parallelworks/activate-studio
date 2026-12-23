import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoSection } from '../src/components/PikoSection'
import { settingsSections } from '../src/views/SettingsView'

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
    // The last answer stays, as the server's does.
    else if (url === '/api/piko/update') a = { body: (progress.length > 1 ? progress.shift() : progress[0]) ?? { phase: 'idle' } }
    return new Response(JSON.stringify(a.body), { status: a.status ?? 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { vi.unstubAllGlobals() })

describe('Settings, piko', () => {
  it('is listed only where piko is offered', () => {
    const ids = (piko: boolean) => settingsSections({ authEnabled: false, aiEnabled: true, piko }).map(s => s.id)
    expect(ids(true)).toContain('piko')
    expect(ids(false)).not.toContain('piko')
    expect(settingsSections({ authEnabled: false, aiEnabled: false, piko: true }).map(s => s.id)).not.toContain('piko')
  })

  it('says which pw piko runs from, and looks for a newer one as the page opens', async () => {
    const calls = serve(OURS)
    render(<PikoSection />)
    expect(await screen.findByTestId('piko-installed')).toHaveTextContent('pw v8.3.0, at /home/ada/.local/bin/pw, installed by the Studio.')
    expect(screen.getByTestId('piko-update')).toHaveTextContent('A newer version is available: pw v8.5.0')
    expect(screen.getByTestId('piko-path')).toHaveTextContent('A new terminal finds piko: the Studio added its line to ~/.zshrc.')
    expect(calls).toContain('GET /api/piko/offer?look=1')
    expect(screen.getByRole('link', { name: 'Settings, Accounts' })).toHaveAttribute('href', '#view=settings:accounts?open=activate')
  })

  it('never cuts a turn short: Update offers to wait for it, which can be called off', async () => {
    const calls = serve(OURS, {
      '/api/piko/update': [
        { status: 409, body: { error: 'piko is running a turn.', running: 1 } },
        { status: 202, body: { phase: 'waiting', running: 1, version: 'v8.5.0' } },
      ],
      '/api/piko/update/stop': [{ status: 202, body: { phase: 'waiting' } }],
    }, [{ phase: 'idle' }, { phase: 'waiting', running: 1, version: 'v8.5.0' }, { phase: 'waiting', running: 1, version: 'v8.5.0' }])
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Update' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Update when it ends' }))
    expect(await screen.findByText('piko is running a turn. pw v8.5.0 goes in when it ends, while the Studio is open.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Call it off' }))
    await waitFor(() => expect(calls).toContain('POST /api/piko/update/stop'))
    expect(calls.filter(c => c.startsWith('POST /api/piko/update '))).toEqual([
      'POST /api/piko/update {"update":true,"whenIdle":false}',
      'POST /api/piko/update {"update":true,"whenIdle":true}',
    ])
  })

  it("shows why a pw is not this account's to update, and the command to run", async () => {
    serve({ ...OURS, ours: false, update: { version: 'v8.5.0', why: 'This account cannot change /usr/local/bin/pw.', command: 'pw upgrade --platform-host activate.parallel.works' } })
    render(<PikoSection />)
    const line = await screen.findByTestId('piko-update')
    expect(line).toHaveTextContent('This account cannot change /usr/local/bin/pw.')
    expect(within(line).queryByRole('button', { name: 'Update' })).toBeNull()
    expect(line).toHaveTextContent('pw upgrade --platform-host activate.parallel.works')
    // Not the Studio's: no Remove.
    expect(screen.queryByRole('button', { name: 'Remove piko' })).toBeNull()
  })

  it('offers no older pw: it says this one is newer, with nothing to press', async () => {
    serve({ ...OURS, update: { version: 'v8.4.0', older: true } })
    render(<PikoSection />)
    const line = await screen.findByTestId('piko-update')
    expect(line).toHaveTextContent('Your pw is newer than the one this platform serves.')
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it("says the piko pw carries, and once updated, the new one's", async () => {
    serve({ ...OURS, installed: { ...OURS.installed, pikoVersion: 'v0.9.0' } }, { '/api/piko/update': [{ status: 202, body: { phase: 'updating', version: 'v8.5.0' } }] },
      [{ phase: 'idle' }, { phase: 'moving', running: 1 }, { phase: 'moving', running: 1 }, { phase: 'done', version: 'v8.5.0', pikoVersion: 'v0.13.0' }])
    render(<PikoSection />)
    expect(await screen.findByTestId('piko-installed')).toHaveTextContent('pw v8.3.0, with piko 0.9.0, at /home/ada/.local/bin/pw')
    fireEvent.click(await screen.findByRole('button', { name: 'Update' }))
    expect(await screen.findByText('pw is updated. piko is running a turn, and moves to the new pw when it ends.')).toBeInTheDocument()
    expect(await screen.findByText('pw is now v8.5.0, with piko 0.13.0.', {}, { timeout: 4000 })).toBeInTheDocument()
  })

  it('goes back to the update line once called off, with no error', async () => {
    serve(OURS, {}, [{ phase: 'idle' }])
    render(<PikoSection />)
    const line = await screen.findByTestId('piko-update')
    expect(line).toHaveTextContent('A newer version is available: pw v8.5.0')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('gives the line where a new terminal does not find piko', async () => {
    serve({ ...OURS, path: { line: LINE, file: '~/.zshrc', onPath: false } })
    render(<PikoSection />)
    expect(await screen.findByTestId('piko-path')).toHaveTextContent('A new terminal does not find piko yet. Add this line to ~/.zshrc:')
  })

  it('removes the pw the Studio installed, once asked, and says what went', async () => {
    const calls = serve(OURS, { '/api/piko/remove': [{ body: { removed: ['~/.local/bin/piko', '~/.local/bin/pw', 'the PATH line in ~/.zshrc'] } }] })
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Remove piko' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('pw v8.3.0 at /home/ada/.local/bin/pw goes, with the piko beside it and the line in ~/.zshrc. piko stops first;')
    expect(calls.some(c => c.startsWith('POST /api/piko/remove'))).toBe(false)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove piko' }))
    expect(await screen.findByText(/Removed ~\/.local\/bin\/piko, ~\/.local\/bin\/pw, the PATH line in ~\/.zshrc\./)).toBeInTheDocument()
    expect(calls.filter(c => c.startsWith('POST /api/piko/remove'))).toEqual(['POST /api/piko/remove {"remove":true,"inUse":false}'])
  })

  it('names what else stops working, and what stays, and waits for a second word while the Studio uses that pw', async () => {
    const removal = { studio: true, kept: 2, inUse: [{ what: "this Studio's connection to a cluster", studio: true }, { what: 'pw buckets ls, in a terminal or another program' }] }
    const calls = serve({ ...OURS, removal }, {
      '/api/piko/remove': [
        { status: 409, body: { error: 'pw is in use.', inUse: [removal.inUse[0]] } },
        { body: { removed: ['~/.local/bin/pw'] } },
      ],
    })
    render(<PikoSection />)
    fireEvent.click(await screen.findByRole('button', { name: 'Remove piko' }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent('This Studio reaches clusters and signs in to ACTIVATE through this pw: both stop working here until piko is installed again.')
    expect(ask).toHaveTextContent('It ends what runs it now: pw buckets ls, in a terminal or another program.')
    expect(ask).toHaveTextContent("Endpoints you added yourself stay in piko's list for the next install.")
    fireEvent.click(within(ask).getByRole('button', { name: 'Remove piko' }))
    const second = await screen.findByRole('alertdialog', { name: 'pw is in use' })
    expect(second).toHaveTextContent("this Studio's connection to a cluster runs through it now. Removing pw ends that.")
    fireEvent.click(within(second).getByRole('button', { name: 'Remove anyway' }))
    expect(await screen.findByText(/Removed ~\/.local\/bin\/pw\./)).toBeInTheDocument()
    expect(calls.filter(c => c.startsWith('POST /api/piko/remove'))).toEqual([
      'POST /api/piko/remove {"remove":true,"inUse":false}',
      'POST /api/piko/remove {"remove":true,"inUse":true}',
    ])
  })

  it('offers Install where piko is not here', async () => {
    serve({ state: 'missing', path: { line: LINE, file: '~/.zshrc', onPath: false } })
    render(<PikoSection />)
    expect(await screen.findByText('piko is not on this computer.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Install piko' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Remove piko' })).toBeNull()
  })
})
