import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const toasts = vi.hoisted(() => ({ error: vi.fn(), warning: vi.fn() }))
vi.mock('@parallelworks/ui', async original => {
  const real = await original<typeof import('@parallelworks/ui')>()
  return { ...real, toast: Object.assign((...a: unknown[]) => (real.toast as unknown as (...b: unknown[]) => unknown)(...a), real.toast, toasts) }
})

// Sync now syncs the main library's index, whatever library the switcher
// shows: its line says when the main library last synced, and the button
// shows where the main library may be changed. So the request names no
// library, and a held or Read only library chosen does not refuse it. A
// sync the Studio refuses says why.
const HELD = '/media/disk is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is.'
const LIBS = [
  { id: 'kb', label: 'My library', primary: true, writable: true },
  { id: 'disk', label: 'Disk', primary: false, writable: false, heldWhy: HELD },
  { id: 'papers', label: 'Papers', primary: false, writable: false },
]

type Sweep = { body: Record<string, unknown> }

/** The Studio as the Go server answers: a request that names a library
 *  is checked against that library (index/routes.go requireAccess). */
function stub(sweeps: Sweep[], refuse?: string) {
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const path = String(input).split('?')[0]
    const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
    if (path === '/api/config') return json({ kbLabel: 'My library', libraries: LIBS })
    if (path === '/api/kb/stats') return json({ available: true, files: 12, dirs: 2, totalBytes: 1e6 })
    if (path === '/api/index/status') return json({ running: false, indexed: true, job: null, queued: [], runs: [], lastChanges: [], lastSweepAt: new Date(Date.now() - 120_000).toISOString() })
    if (path === '/healthz') return json({ ok: true, gufi: true })
    if (path === '/api/whoami') return json({ authEnabled: false, header: 'x', verified: false, user: null, token: null, claims: null })
    if (path === '/api/index/sweep' && init?.method === 'POST') {
      const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
      sweeps.push({ body })
      if (refuse) return json({ error: refuse }, 403)
      const lib = LIBS.find(l => l.id === (body.library ?? 'kb'))
      if (lib?.heldWhy) return json({ error: lib.heldWhy }, 403)
      if (lib && !lib.writable) return json({ error: `${lib.label} is read only` }, 403)
      return json({ changed: [] })
    }
    return new Response('{}', { status: 404 })
  }))
}

async function footer(chosen: string) {
  vi.resetModules()
  const api = await import('../src/api')
  api.setLibrary(chosen)
  const { StatusFooter } = await import('../src/components/StatusFooter')
  render(<StatusFooter />)
  return screen.findByRole('button', { name: 'Sync now' })
}

describe('Sync now with another library chosen', () => {
  beforeAll(() => import('../src/components/StatusFooter'), 60_000)
  beforeEach(() => { toasts.error.mockReset() })
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })

  for (const chosen of ['disk', 'papers']) {
    it(`syncs the main library with ${chosen === 'disk' ? 'a held' : 'a Read only'} library chosen, naming none`, async () => {
      const sweeps: Sweep[] = []
      stub(sweeps)
      fireEvent.click(await footer(chosen))
      await waitFor(() => expect(sweeps).toHaveLength(1))
      expect(sweeps[0].body).not.toHaveProperty('library')
      await waitFor(() => expect(screen.getByRole('button', { name: 'Sync now' })).not.toBeDisabled())
      expect(toasts.error).not.toHaveBeenCalled()
    })
  }

  it('a sync the Studio refuses shows its reason', async () => {
    const sweeps: Sweep[] = []
    stub(sweeps, HELD)
    fireEvent.click(await footer('kb'))
    await waitFor(() => expect(toasts.error).toHaveBeenCalledWith(HELD))
  })
})
