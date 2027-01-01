import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { UpdatesStatus } from '../src/api'
import { StatusFooter } from '../src/components/StatusFooter'
import { CLONE_UPDATE_COMMAND, UpdatesSection } from '../src/components/UpdatesSection'
import { resetLiveForTests, startLive, watch } from '../src/live'
import { CHECK_EVENT } from '../src/updateFlow'
import { holdUnsaved } from '../src/unsaved'

// A switch forwards its press to its hidden input as a PointerEvent, which
// jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const NOTES = '## Changes\n\n- Search is faster on large libraries.\n- Fixed the folder picker.'

function status(over: Partial<UpdatesStatus> = {}): UpdatesStatus {
  return {
    mode: 'app',
    current: { version: 'v1.140', builtAt: '2026-10-01T12:00:00Z' },
    policy: { check: true, install: 'manual', channel: 'stable' },
    latest: { version: 'v1.141', publishedAt: '2026-10-20T12:00:00Z', notes: NOTES, url: 'https://example.org/releases/v1.141' },
    available: true,
    canInstall: true,
    reason: null,
    state: 'idle',
    progress: null,
    error: null,
    checkedAt: '2026-10-21T08:00:00Z',
    previous: null,
    ...over,
  }
}

interface Server {
  updates: UpdatesStatus | null
  /** Status code for GET /api/updates; 0 drops the connection. */
  code: number
  version: string
  calls: { method: string; url: string; body: unknown }[]
  onPost?: (url: string, s: Server) => void
  /** Called before each GET /api/updates is answered. */
  onStatus?: (s: Server) => void
  /** The answer to POST /api/updates/inspect. */
  inspect?: unknown
}

const reply = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code, headers: { 'Content-Type': 'application/json' } })

function stubServer(s: Server) {
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    s.calls.push({ method, url, body })
    if (url === '/api/updates') {
      s.onStatus?.(s)
      if (s.code === 0) throw new TypeError('Failed to fetch')
      return s.code === 200 ? reply(s.updates) : reply({ error: 'not available here' }, s.code)
    }
    if (url === '/api/updates/inspect' && method === 'POST') return reply(s.inspect ?? { error: 'no' }, s.inspect ? 200 : 409)
    if (url.startsWith('/api/updates/') && method === 'POST') {
      s.onPost?.(url, s)
      return reply(s.updates)
    }
    if (url === '/api/settings' && method === 'PUT') {
      // The server saves the whole policy, so the channel is no longer the install's.
      if (s.updates) s.updates = { ...s.updates, policy: (body as { updates: UpdatesStatus['policy'] }).updates, channelFromInstall: false }
      return reply({})
    }
    if (url === '/api/version') return reply({ version: s.version, commit: s.version, builtAt: null, startedAt: '2026-10-21T08:00:00Z', source: 'bundle' })
    if (url.startsWith('/api/kb/stats')) return reply({ available: true, files: 3, dirs: 1, totalBytes: 10 })
    if (url.startsWith('/api/index/status')) return reply({ running: false, lastSweepAt: null, lastSweepMs: null, lastChanges: [], lastError: null, sweepIntervalSec: 60 })
    if (url === '/api/whoami') return reply({ authEnabled: false, header: '', verified: false, user: null, token: null, claims: null })
    if (url.startsWith('/healthz')) return reply({ ok: true, gufi: true })
    return reply({ error: 'not found' }, 404)
  }))
}

const server = (over: Partial<Server> = {}): Server => ({ updates: status(), code: 200, version: 'v1.140', calls: [], ...over })

describe('the Updates section', () => {
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

  it('shows an available update with its notes rendered from markdown, and Update now', async () => {
    stubServer(server())
    render(<UpdatesSection />)
    expect(await screen.findByText('Version v1.141 is available')).toBeInTheDocument()
    expect(screen.getByText(/^Version v1\.140/)).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Changes' })).toBeInTheDocument()
    expect(screen.getByText('Search is faster on large libraries.').closest('li')).not.toBeNull()
    expect(screen.getByRole('link', { name: 'Release page' })).toHaveAttribute('href', 'https://example.org/releases/v1.141')
    expect(screen.getByRole('button', { name: 'Update now' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: /^Roll back/ })).toBeNull()
  })

  it('installs: download progress, then restarting, then reloads once the new version answers', async () => {
    const s = server({
      onPost: (url, srv) => {
        if (url === '/api/updates/install') srv.updates = status({ state: 'downloading', progress: { bytes: 0, total: 2048 } })
      },
    })
    stubServer(s)
    const reload = vi.fn()
    render(<UpdatesSection pollMs={5} reload={reload} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Update now' }))

    expect(await screen.findByRole('progressbar')).toBeInTheDocument()
    expect(screen.getByText('Downloading version v1.141')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
    s.updates = status({ state: 'downloading', progress: { bytes: 1024, total: 2048 } })
    expect(await screen.findByText('1 KB of 2 KB')).toBeInTheDocument()
    // A read that fails during the download is not taken for the restart.
    s.code = 0
    const failedFrom = s.calls.length
    await waitFor(() => expect(s.calls.length).toBeGreaterThan(failedFrom + 2))
    expect(screen.queryByText('Restarting…')).toBeNull()
    s.code = 200
    s.updates = status({ state: 'verifying' })
    expect(await screen.findByText("Checking the download's signature and checksum")).toBeInTheDocument()
    s.updates = status({ state: 'installing' })
    expect(await screen.findByText('Installing version v1.141')).toBeInTheDocument()

    // The server goes away to restart, comes back on the old version for a
    // moment, then on the new one.
    s.code = 0
    expect(await screen.findByText('Restarting…')).toBeInTheDocument()
    expect(screen.getByText('This page reloads when version v1.141 is running.')).toBeInTheDocument()
    await waitFor(() => expect(s.calls.filter(c => c.url === '/api/version').length).toBeGreaterThan(1))
    expect(reload).not.toHaveBeenCalled()
    s.version = 'v1.141'
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
    expect(s.calls.some(c => c.url === '/api/updates/install' && c.method === 'POST')).toBe(true)
  })

  it('with text in the Library not saved: asks before installing, and the reload after waits for it with no question', async () => {
    const s = server({ onPost: (url, srv) => { if (url === '/api/updates/install') srv.updates = status({ state: 'restarting' }) } })
    stubServer(s)
    const reload = vi.fn()
    const asks: { then: () => void; o?: { stay?: () => void } }[] = []
    let drop = holdUnsaved({ path: 'notes/plan.md', ask: (then, o) => asks.push({ then, o }) })
    try {
      render(<UpdatesSection pollMs={5} reload={reload} />)
      // Keep editing: nothing is installed.
      fireEvent.click(await screen.findByRole('button', { name: 'Update now' }))
      await waitFor(() => expect(asks).toHaveLength(1))
      asks[0].o?.stay?.()
      await new Promise(r => setTimeout(r, 20))
      expect(s.calls.filter(c => c.url === '/api/updates/install')).toEqual([])
      // Saved: installed once.
      fireEvent.click(screen.getByRole('button', { name: 'Update now' }))
      await waitFor(() => expect(asks).toHaveLength(2))
      drop()
      asks[1].then()
      await waitFor(() => expect(s.calls.filter(c => c.url === '/api/updates/install')).toHaveLength(1))
      expect(await screen.findByText('Restarting…')).toBeInTheDocument()
      // Typed again while it restarts: the new version running reloads nothing, and asks nothing.
      drop = holdUnsaved({ path: 'notes/plan.md', ask: (then, o) => asks.push({ then, o }) })
      s.version = 'v1.141'
      expect(await screen.findByText(/Version v1\.141 is running\. This page reloads once your changes to plan\.md are saved or discarded\./)).toBeInTheDocument()
      expect(asks).toHaveLength(2)
      expect(reload).not.toHaveBeenCalled()
      drop()
      await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
    } finally { drop() }
  })

  it('waits on a restart it finds under way, and says so when the new version does not come back in time', async () => {
    stubServer(server({ updates: status({ state: 'restarting' }) }))
    const reload = vi.fn()
    // Long enough that a slow runner still sees the wait before it gives up.
    render(<UpdatesSection pollMs={5} giveUpMs={500} reload={reload} />)
    expect(await screen.findByText('Restarting…')).toBeInTheDocument()
    expect(await screen.findByText('Version v1.141 did not start within three minutes', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(reload).not.toHaveBeenCalled()
  })

  it('shows why it cannot install, with no Update now', async () => {
    const reason = 'This copy of the app has no update signing key, so it reports new versions without installing them.'
    stubServer(server({ updates: status({ canInstall: false, reason }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.getByText('Version v1.141 is available')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
  })

  it('says when an update is not installed by itself because the rollback record cannot be read, and Update now', async () => {
    const held = 'Version v1.141 is not installed by itself: updates/rolled-back.json, which says which version was rolled back from, cannot be read (it is empty). Update now installs it and removes that file, and updates install by themselves again after.'
    stubServer(server({ updates: status({ policy: { check: true, install: 'auto', channel: 'stable' }, autoHeld: held }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText(held)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update now' })).toBeEnabled()
  })

  it('says the version rolled back from does not install by itself, where it is the one offered, and Update now', async () => {
    stubServer(server({ updates: status({ policy: { check: true, install: 'auto', channel: 'stable' }, rolledBackFrom: 'v1.141' }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText('You rolled back from v1.141, so it does not install by itself. Update now still does.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update now' })).toBeEnabled()
  })

  it('says nothing of a roll back where the status names none', async () => {
    stubServer(server({ updates: status({ policy: { check: true, install: 'auto', channel: 'stable' } }) }))
    const { container } = render(<UpdatesSection />)
    expect(await screen.findByRole('button', { name: 'Update now' })).toBeInTheDocument()
    expect(container.textContent).not.toContain('You rolled back from')
  })

  it('in a clone, shows the commands that update it and no automatic install', async () => {
    const reason = 'This Studio runs from a clone of the repository.'
    stubServer(server({ updates: status({ mode: 'clone', canInstall: false, reason, command: CLONE_UPDATE_COMMAND }) }))
    const { container } = render(<UpdatesSection />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(container.querySelector('pre, code')).not.toBeNull()
    expect(container.textContent).toContain(CLONE_UPDATE_COMMAND)
    expect(CLONE_UPDATE_COMMAND).toBe('git pull\npnpm install\npnpm build')
    expect(screen.getByText('pnpm start')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
    expect(screen.getByRole('switch', { name: 'Check for updates automatically' })).toBeInTheDocument()
    expect(screen.queryByRole('switch', { name: 'Install updates automatically when idle' })).toBeNull()
  })

  it('for a .deb install, says to update through apt, with the command, and offers no install', async () => {
    const command = 'sudo apt update\nsudo apt install --only-upgrade activate-studio'
    const note = 'This copy was installed from a .deb package, so it does not update itself. To update, run these in a terminal, then quit and reopen ACTIVATE Studio:'
    stubServer(server({ updates: status({
      mode: 'package', canInstall: false, command, commandNote: note,
      package: { kind: 'deb', manager: 'apt', name: 'activate-studio' },
      reason: 'This copy was installed from a .deb package, so it does not update itself. Update it with apt in a terminal, then quit and reopen ACTIVATE Studio.',
    }) }))
    const { container } = render(<UpdatesSection />)
    expect(await screen.findByText(note)).toBeInTheDocument()
    expect(container.textContent).toContain(command)
    expect(container.textContent).not.toContain('pnpm')
    expect(screen.getByText('Version v1.141 is available')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
    expect(screen.queryByRole('switch', { name: 'Install updates automatically when idle' })).toBeNull()
  })

  it('for an .rpm install with nothing newer, says updates come through dnf', async () => {
    const reason = 'This copy was installed from an .rpm package, so it does not update itself; updates come through dnf.'
    stubServer(server({ updates: status({
      mode: 'package', available: false, latest: null, canInstall: false, reason, command: null, commandNote: null,
      package: { kind: 'rpm', manager: 'dnf', name: 'activate-studio' },
    }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
  })

  it('renders nothing where an older server refuses', async () => {
    const refused = server({ code: 403 })
    stubServer(refused)
    const { container } = render(<UpdatesSection />)
    await waitFor(() => expect(refused.calls.length).toBe(1))
    await act(async () => {})
    expect(container).toBeEmptyDOMElement()
  })

  it('a hosted Studio that cannot replace itself: the version, the newest on its channel and why, with nothing to install', async () => {
    const reason = 'This Studio was launched from an older copy of its workflow, which does not install updates from here; launch it again from the current copy.'
    const s = server({ updates: status({ mode: 'hosted', canInstall: false, reason }) })
    stubServer(s)
    render(<UpdatesSection />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.getByText('Version v1.140')).toBeInTheDocument()
    expect(screen.getByText('Version v1.141 is available (Stable)')).toBeInTheDocument()
    expect(screen.getByText('Every 15 minutes while one of its administrators has the Studio open.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
    expect(screen.queryByText('Install updates automatically when idle')).toBeNull()
    expect(screen.queryByText('Install a version')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Check now' }))
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/updates/check' && c.method === 'POST')).toBe(true))
  })

  it('a hosted Studio on its newest version still says why it cannot install', async () => {
    const reason = 'This Studio was started without its run loop, which restarts it on a new version.'
    stubServer(server({ updates: status({ mode: 'hosted', available: false, latest: null, canInstall: false, reason }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.getByText('This is the latest version.')).toBeInTheDocument()
  })

  it('a hosted Studio that replaces itself installs', async () => {
    stubServer(server({ updates: status({ deployment: true }) }))
    render(<UpdatesSection />)
    expect(await screen.findByRole('button', { name: 'Update now' })).toBeEnabled()
    expect(screen.queryByText('Updates cannot be installed from here')).toBeNull()
  })

  it('someone who does not administer the Studio: the version and who does, and no controls', async () => {
    const reason = 'Only dana, who runs this Studio, and its other administrators install updates; you are signed in as bob.'
    const s = server({ updates: status({ mode: 'hosted', adminsOnly: true, available: false, latest: null, canInstall: false, reason, checkedAt: null }) })
    stubServer(s)
    render(<UpdatesSection locked />)
    expect(await screen.findByText(reason)).toBeInTheDocument()
    expect(screen.getByText('Version v1.140')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: "What's new" })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull()
    expect(screen.queryByRole('switch')).toBeNull()
    // The app menu's Check for Updates asks nothing of the server either.
    act(() => { window.dispatchEvent(new Event(CHECK_EVENT)) })
    await act(async () => {})
    expect(s.calls.every(c => c.method === 'GET')).toBe(true)
  })

  it('someone named to install who does not change settings: Update now works, the policy is read only', async () => {
    stubServer(server({ updates: status({ deployment: true }) }))
    render(<UpdatesSection locked />)
    expect(await screen.findByRole('button', { name: 'Update now' })).toBeEnabled()
    for (const sw of screen.getAllByRole('switch')) expect(sw).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('combobox', { name: 'Channel' })).toBeDisabled()
  })

  it('saves the policy through the settings route', async () => {
    const s = server({ onPost: () => {} })
    stubServer(s)
    const saved = vi.fn()
    render(<UpdatesSection onPolicySaved={saved} />)
    const auto = await screen.findByRole('switch', { name: 'Install updates automatically when idle' })
    fireEvent.click(auto)
    await waitFor(() => expect(saved).toHaveBeenLastCalledWith({ check: true, install: 'auto', channel: 'stable' }))
    expect(s.calls.filter(c => c.url === '/api/settings').map(c => [c.method, c.body])).toEqual([
      ['PUT', { updates: { check: true, install: 'auto', channel: 'stable' } }],
    ])

    // Install waits on checking: with checks off it cannot be changed.
    const check = screen.getByRole('switch', { name: 'Check for updates automatically' })
    await waitFor(() => expect(check).not.toHaveAttribute('data-disabled'))
    fireEvent.click(check)
    await waitFor(() => expect(saved).toHaveBeenLastCalledWith({ check: false, install: 'auto', channel: 'stable' }))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Install updates automatically when idle' })).toHaveAttribute('data-disabled'))

    // Another channel saves and checks again.
    fireEvent.click(screen.getByRole('combobox', { name: 'Channel' }))
    const pre = (await screen.findAllByRole('option')).find(o => o.textContent === 'Preview')!
    fireEvent.pointerDown(pre)
    fireEvent.click(pre)
    await waitFor(() => expect(saved).toHaveBeenLastCalledWith({ check: false, install: 'auto', channel: 'preview' }))
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/updates/check' && c.method === 'POST')).toBe(true))
    expect(s.calls.filter(c => c.url === '/api/settings').length).toBe(3)
  })

  it('says the Studio gets Previews because it was first installed from one, until the policy is saved', async () => {
    const line = 'This Studio was first installed from a Preview, so it gets Previews. Change it here.'
    stubServer(server({ updates: status({ policy: { check: true, install: 'manual', channel: 'preview' }, channelFromInstall: true }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText(line)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('switch', { name: 'Check for updates automatically' }))
    await waitFor(() => expect(screen.queryByText(line)).not.toBeInTheDocument())
  })

  it('says nothing of the install where the channel was chosen', async () => {
    stubServer(server({ updates: status({ policy: { check: true, install: 'manual', channel: 'preview' } }) }))
    render(<UpdatesSection />)
    await screen.findByRole('combobox', { name: 'Channel' })
    expect(screen.queryByText(/first installed from a Preview/)).not.toBeInTheDocument()
  })

  it('rolls back to the previous version after asking', async () => {
    const s = server({
      updates: status({ available: false, previous: { version: 'v1.139' } }),
      onPost: (url, srv) => { if (url === '/api/updates/rollback') srv.updates = status({ state: 'restarting', available: false, previous: null }) },
    })
    stubServer(s)
    const reload = vi.fn()
    render(<UpdatesSection pollMs={5} reload={reload} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back to v1.139' }))
    expect(await screen.findByRole('dialog', { name: 'Roll back to v1.139?' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Roll back' }))
    expect(await screen.findByText('This page reloads when version v1.139 is running.')).toBeInTheDocument()
    s.version = 'v1.139'
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
  })

  it('a rollback downloads the earlier version: it says so with the size, shows the download, then waits for the restart', async () => {
    const s = server({
      updates: status({ available: false, previous: { version: 'v1.139', size: 87_000_000 } }),
      onPost: (url, srv) => {
        if (url === '/api/updates/rollback') srv.updates = status({ state: 'downloading', available: false, progress: { bytes: 1_000_000, total: 87_000_000 }, previous: { version: 'v1.139', size: 87_000_000 } })
      },
    })
    stubServer(s)
    const reload = vi.fn()
    render(<UpdatesSection pollMs={5} reload={reload} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back to v1.139' }))
    const dialog = await screen.findByRole('dialog', { name: 'Roll back to v1.139?' })
    expect(dialog.textContent).toContain('downloads version v1.139 (82.97 MB)')
    expect(dialog.textContent).toContain('needs to be online')
    fireEvent.click(screen.getByRole('button', { name: 'Roll back' }))
    expect(await screen.findByText('Downloading version v1.139')).toBeInTheDocument()
    s.updates = status({ state: 'restarting', available: false })
    expect(await screen.findByText('This page reloads when version v1.139 is running.')).toBeInTheDocument()
    s.version = 'v1.139'
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
  })

  it('a rollback that cannot download says why beside Roll back, and can be pressed again', async () => {
    const why = 'Roll back could not download v1.139 (82.97 MB) from the release server: connection refused. Nothing was changed; this version is still installed. Try again once this computer is online.'
    const s = server({
      updates: status({ available: false, previous: { version: 'v1.139', size: 87_000_000 } }),
      onPost: (url, srv) => {
        if (url === '/api/updates/rollback') srv.updates = status({ state: 'error', available: false, error: why, rollbackFailed: true, previous: { version: 'v1.139', size: 87_000_000 } })
      },
    })
    stubServer(s)
    render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back to v1.139' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back' }))
    const said = await screen.findByText(why)
    expect(screen.getAllByText(why)).toHaveLength(1)
    const button = screen.getByRole('button', { name: 'Roll back to v1.139' })
    expect(button.compareDocumentPosition(said) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(button).not.toBeDisabled()
  })

  it('a rollback refused at once (no network, never checked) says so beside Roll back', async () => {
    const why = 'Roll back could not download v1.139: this computer could not reach the release server. Nothing was changed; this version is still installed. Try again once it is online.'
    const s = server({ updates: status({ available: false, previous: { version: 'v1.139', size: null } }) })
    stubServer(s)
    render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back to v1.139' }))
    vi.stubGlobal('fetch', vi.fn(async (input: string) => String(input) === '/api/updates/rollback'
      ? new Response(JSON.stringify({ error: why }), { status: 409, headers: { 'Content-Type': 'application/json' } })
      : new Response(JSON.stringify(s.updates), { status: 200, headers: { 'Content-Type': 'application/json' } })))
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back' }))
    const said = await screen.findByText(why)
    const button = screen.getByRole('button', { name: 'Roll back to v1.139' })
    expect(button.compareDocumentPosition(said) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('a press while another install runs follows that one, with no error: Update now, Install a version and Roll back', async () => {
    const versions = [{ version: 'v1.139', publishedAt: null, url: '', channel: 'stable' as const, current: false, newer: false }]
    for (const press of ['Update now', 'Roll back to v1.139']) {
      const s = server({ updates: status({ previous: { version: 'v1.139', size: null }, versions }) })
      stubServer(s)
      const reload = vi.fn()
      const { unmount } = render(<UpdatesSection pollMs={5} reload={reload} />)
      const button = await screen.findByRole('button', { name: press })
      // Someone else picked v1.138 since this page read the status.
      const theirs = status({ state: 'downloading', canInstall: false, installing: 'v1.138', progress: { bytes: 1, total: 2048 } })
      s.updates = theirs
      const plain = globalThis.fetch
      vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => init?.method === 'POST' && String(input) === '/api/updates/rollback'
        ? reply({ error: 'An update is downloading; wait for it to finish.' }, 409) : plain(input, init)))
      fireEvent.click(button)
      if (press !== 'Update now') fireEvent.click(await screen.findByRole('button', { name: 'Roll back' }))
      expect(await screen.findByText('Downloading version v1.138')).toBeInTheDocument()
      expect(screen.queryByText(/wait for it to finish|An update is already/)).toBeNull()
      expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
      // Its end is this page's too: v1.138, not the version offered here.
      s.updates = { ...theirs, state: 'restarting' }
      expect(await screen.findByText('This page reloads when version v1.138 is running.')).toBeInTheDocument()
      s.version = 'v1.138'
      await waitFor(() => expect(reload).toHaveBeenCalled())
      unmount()
    }
  })

  it('a picked version or a roll back pressed while another update runs: a line there says it did not start, until that one ends', async () => {
    const versions = [{ version: 'v1.139', publishedAt: null, url: '', channel: 'stable' as const, current: false, newer: false }]
    for (const press of ['Install', 'Roll back to v1.139']) {
      const s = server({
        updates: status({ previous: { version: 'v1.139', size: null }, versions }),
        inspect: { version: 'v1.139', older: true, channel: 'stable', stateFormat: 1, currentFormat: 1, readable: true, requiresRelaunch: false },
      })
      stubServer(s)
      const { unmount } = render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
      const roll = await screen.findByRole('button', { name: 'Roll back to v1.139' })
      if (press === 'Install') {
        fireEvent.click(screen.getByRole('combobox', { name: 'Install a version' }))
        const o = await screen.findByRole('option', { name: 'v1.139, older' })
        fireEvent.pointerDown(o)
        fireEvent.click(o)
      }
      const button = screen.getByRole('button', { name: press })
      const plain = globalThis.fetch
      vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => init?.method === 'POST' && /\/(rollback|install)$/.test(String(input))
        ? reply({ error: 'An update is downloading; wait for it to finish.' }, 409) : plain(input, init)))
      fireEvent.click(button)
      const dialog = await screen.findByRole('dialog')
      s.updates = status({ state: 'downloading', canInstall: false, installing: 'v1.141', previous: { version: 'v1.139', size: null }, versions, progress: { bytes: 1, total: 2048 } })
      fireEvent.click(within(dialog).getByRole('button', { name: press === 'Install' ? 'Install' : 'Roll back' }))
      const line = await screen.findByText(press === 'Install'
        ? 'The install of v1.139 did not start, because an update to v1.141 is already under way.'
        : 'Roll back did not start, because an update to v1.141 is already under way.')
      expect(button.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      if (press === 'Install') expect(line.compareDocumentPosition(roll) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
      expect(screen.getByText('Downloading version v1.141')).toBeInTheDocument()
      // That one fails: its error is said, and the line is gone.
      s.updates = status({ state: 'error', error: 'The download stopped.', previous: { version: 'v1.139', size: null }, versions })
      expect(await screen.findByText('The download stopped.')).toBeInTheDocument()
      expect(screen.queryByText(/did not start/)).toBeNull()
      unmount()
    }
  })

  it('an update that came and went elsewhere: the page asks once when the Studio is back, and reloads onto it', async () => {
    const socks: { onopen?: () => void; onclose?: () => void; close: () => void; send: () => void }[] = []
    const s = server()
    stubServer(s)
    const stop = startLive(() => { const ws = { close() {}, send() {} }; socks.push(ws); return ws as unknown as WebSocket })
    const w = watch('/api/notices', 30_000, () => {})
    try {
      const reload = vi.fn()
      render(<UpdatesSection pollMs={5} reload={reload} />)
      await screen.findByText('Version v1.141 is available')
      const reads = () => s.calls.filter(c => c.url === '/api/updates').length
      act(() => socks[0].onopen!())
      expect(reads()).toBe(1)
      act(() => socks[0].onclose!())
      s.updates = status({ current: { version: 'v1.141', builtAt: null }, available: false })
      await waitFor(() => expect(socks).toHaveLength(2), { timeout: 3000 })
      expect(reads()).toBe(1)
      act(() => socks[1].onopen!())
      await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
      expect(reads()).toBe(2)
    } finally { w.stop(); stop(); resetLiveForTests() }
  })

  it('the Studio back on the version the page has: read once, and nothing reloads', async () => {
    const socks: { onopen?: () => void; onclose?: () => void; close: () => void; send: () => void }[] = []
    const s = server()
    stubServer(s)
    const stop = startLive(() => { const ws = { close() {}, send() {} }; socks.push(ws); return ws as unknown as WebSocket })
    const w = watch('/api/notices', 30_000, () => {})
    try {
      const reload = vi.fn()
      render(<UpdatesSection reload={reload} />)
      await screen.findByText('Version v1.141 is available')
      act(() => { socks[0].onopen!(); socks[0].onclose!() })
      await waitFor(() => expect(socks).toHaveLength(2), { timeout: 3000 })
      act(() => socks[1].onopen!())
      await waitFor(() => expect(s.calls.filter(c => c.url === '/api/updates')).toHaveLength(2))
      await act(async () => {})
      expect(reload).not.toHaveBeenCalled()
    } finally { w.stop(); stop(); resetLiveForTests() }
  })

  it('Update now answered that there is nothing newer: the page follows what runs, with no error', async () => {
    for (const ran of ['v1.141', 'v1.140']) {
      const s = server()
      stubServer(s)
      const reload = vi.fn()
      const { unmount } = render(<UpdatesSection reload={reload} />)
      const button = await screen.findByRole('button', { name: 'Update now' })
      s.updates = status({ current: { version: ran, builtAt: null }, available: false })
      const plain = globalThis.fetch
      vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => String(input) === '/api/updates/install'
        ? reply({ error: `There is no version newer than ${ran}.` }, 409) : plain(input, init)))
      fireEvent.click(button)
      // Updated elsewhere: onto it. The release withdrawn: nothing to install.
      if (ran === 'v1.141') await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
      else expect(await screen.findByText('This is the latest version.')).toBeInTheDocument()
      expect(screen.queryByText(/There is no version newer/)).toBeNull()
      expect(reload).toHaveBeenCalledTimes(ran === 'v1.141' ? 1 : 0)
      unmount()
    }
  })

  it('two presses of Update now before the first is answered ask for one install', async () => {
    const s = server({ onPost: (url, srv) => { if (url === '/api/updates/install') srv.updates = status({ state: 'verifying', canInstall: false, installing: 'v1.141' }) } })
    stubServer(s)
    render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
    const button = await screen.findByRole('button', { name: 'Update now' })
    act(() => { button.click(); button.click() })
    expect(await screen.findByText("Checking the download's signature and checksum")).toBeInTheDocument()
    expect(s.calls.filter(c => c.url === '/api/updates/install')).toHaveLength(1)
  })

  it('on Stable while running a Preview: Move to Stable asks, then installs the older Stable by version', async () => {
    const s = server({
      updates: status({ current: { version: 'v1.150', builtAt: null }, latest: { version: 'v1.145', publishedAt: null, notes: '', url: '' }, available: false, canInstall: false, moveToStable: { version: 'v1.145' } }),
      inspect: { version: 'v1.145', older: true, channel: 'stable', stateFormat: 1, currentFormat: 1, readable: true, snapshot: null, requiresRelaunch: false },
      onPost: (url, srv) => { if (url === '/api/updates/install') srv.updates = status({ state: 'restarting', available: false }) },
    })
    stubServer(s)
    render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
    expect(await screen.findByText('This is a Preview version; the newest Stable is v1.145')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Move to Stable' }))
    const dialog = await screen.findByRole('dialog', { name: 'Install v1.145?' })
    expect(dialog.textContent).toContain('v1.145 is older than v1.150')
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    await waitFor(() => expect(s.calls.find(c => c.url === '/api/updates/install')?.body).toEqual({ version: 'v1.145', restoreState: false }))
  })

  it('installing a picked version that cannot read the state says which saved state comes back, and asks for it', async () => {
    const s = server({
      updates: status({ available: false, versions: [
        { version: 'v1.141', publishedAt: null, url: null, channel: 'preview', current: false, newer: true },
        { version: 'v1.140', publishedAt: null, url: null, channel: 'stable', current: true, newer: false },
        { version: 'v1.139', publishedAt: null, url: null, channel: 'stable', current: false, newer: false },
      ] }),
      inspect: { version: 'v1.139', older: true, channel: 'stable', stateFormat: 1, currentFormat: 2, readable: false,
        snapshot: { id: 's1', from: 'v1.139', to: 'v1.140', reason: 'before an update', format: 1, at: '2026-10-21T08:00:00Z' }, requiresRelaunch: false },
    })
    stubServer(s)
    render(<UpdatesSection pollMs={5} reload={vi.fn()} />)
    fireEvent.click(await screen.findByRole('combobox', { name: 'Install a version' }))
    const options = (await screen.findAllByRole('option')).map(o => o.textContent)
    expect(options).toEqual(['v1.141 (Preview)', 'v1.139, older'])
    const older = (await screen.findAllByRole('option')).find(o => o.textContent === 'v1.139, older')!
    fireEvent.pointerDown(older)
    fireEvent.click(older)
    fireEvent.click(screen.getByRole('button', { name: 'Install' }))
    const dialog = await screen.findByRole('dialog', { name: 'Install v1.139?' })
    expect(dialog.textContent).toContain('cannot read this Studio\'s data as it is now')
    fireEvent.click(screen.getAllByRole('button', { name: 'Install' }).at(-1)!)
    await waitFor(() => expect(s.calls.find(c => c.url === '/api/updates/install')?.body).toEqual({ version: 'v1.139', restoreState: true }))
  })

  it('a release that replaces the whole app waits for the app to reopen', async () => {
    stubServer(server({ updates: status({ state: 'relaunch', available: false, reopen: true }) }))
    render(<UpdatesSection />)
    expect(await screen.findByText('The new version is in place and runs once the app reopens.')).toBeInTheDocument()
    // Outside the app's window, the words in place of Reopen now.
    expect(screen.getByText('Quit and reopen ACTIVATE Studio to finish.')).toBeInTheDocument()
  })

  it('an install started here that needs the app to reopen: with text typed since not saved, waits for it with no question', async () => {
    const s = server({ onPost: (url, srv) => { if (url === '/api/updates/install') srv.updates = status({ state: 'downloading' }) } })
    stubServer(s)
    const told: unknown[] = []
    ;(window as unknown as { webkit: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async (m: unknown) => { told.push(m); return true } } } }
    let drop = () => {}
    try {
      render(<UpdatesSection pollMs={5} />)
      fireEvent.click(await screen.findByRole('button', { name: 'Update now' }))
      await waitFor(() => expect(s.calls.filter(c => c.url === '/api/updates/install')).toHaveLength(1))
      const asks: unknown[] = []
      drop = holdUnsaved({ path: 'notes/plan.md', ask: then => asks.push(then) })
      s.updates = status({ state: 'relaunch', available: false, reopen: true })
      expect(await screen.findByText('The new version is in place and runs once the app reopens.')).toBeInTheDocument()
      await new Promise(r => setTimeout(r, 50))
      expect(told.filter(m => (m as { action?: string }).action === 'relaunch')).toEqual([])
      expect(asks).toEqual([])
      drop()
      await waitFor(() => expect(told.filter(m => (m as { action?: string }).action === 'relaunch')).toHaveLength(1))
    } finally { drop(); delete (window as { webkit?: unknown }).webkit }
  })
})

describe('the footer version line', () => {
  afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

  const versionButton = () => screen.getByRole('button', { name: /v1\.140/ })

  it('with an update: "update available" opens the Build panel with the version and Update now', async () => {
    const s = server()
    stubServer(s)
    render(<StatusFooter />)
    fireEvent.click(await screen.findByRole('button', { name: 'Update available' }))
    const panel = await screen.findByTestId('build-updates')
    expect(panel.textContent).toContain('Version v1.141 is available')
    expect(screen.getByRole('button', { name: 'Update now' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Changes' })).toBeInTheDocument()
    // The app's own wording, not a deployment's.
    expect(screen.getByText('stamped when the app was built')).toBeInTheDocument()
    expect(screen.queryByText(/Compare this against the release you deployed/)).toBeNull()
    expect(screen.queryByText('GET /api/version')).toBeNull()
    expect(location.hash).toBe('')
  })

  it('up to date: "check for updates" checks, says "up to date", and turns into "update available" when one is found', async () => {
    const s = server({ updates: status({ available: false, latest: null }) })
    stubServer(s)
    render(<StatusFooter />)
    const check = await screen.findByRole('button', { name: 'Check for updates' })
    fireEvent.click(check)
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/updates/check' && c.method === 'POST')).toBe(true))
    expect(await screen.findByRole('button', { name: 'Up to date' })).toBeInTheDocument()
    // A later check finds one.
    s.onPost = (url, srv) => { if (url === '/api/updates/check') srv.updates = status() }
    fireEvent.click(screen.getByRole('button', { name: 'Up to date' }))
    expect(await screen.findByRole('button', { name: 'Update available' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /check for updates|up to date/i })).toBeNull()
  })

  it('the Build panel when up to date: when it was checked, and Check now', async () => {
    const s = server({ updates: status({ available: false, latest: null, checkedAt: new Date(Date.now() - 5 * 60_000).toISOString() }) })
    stubServer(s)
    render(<StatusFooter />)
    await screen.findByRole('button', { name: 'Check for updates' })
    fireEvent.click(versionButton())
    const panel = await screen.findByTestId('build-updates')
    expect(panel.textContent).toContain('Up to date')
    expect(panel.textContent).toContain('Checked 5m ago')
    fireEvent.click(screen.getByRole('button', { name: 'Check now' }))
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/updates/check')).toBe(true))
  })

  it('the Build panel while a check runs, and after one failed', async () => {
    const s = server({ updates: status({ available: false, latest: null, state: 'checking' }) })
    stubServer(s)
    render(<StatusFooter />)
    await screen.findByText('v1.140')
    await waitFor(() => expect(s.calls.some(c => c.url === '/api/updates')).toBe(true))
    fireEvent.click(versionButton())
    expect((await screen.findByTestId('build-updates')).textContent).toContain('Checking for updates…')
    s.updates = status({ available: false, latest: null, state: 'error', error: 'The check for updates failed: GitHub answered HTTP 500.' })
    // The flow reads again while the server's check runs.
    await waitFor(() => expect(screen.getByTestId('build-updates').textContent).toContain('The last check failed'), { timeout: 4000 })
    expect(screen.getByRole('alert').textContent).toContain('GitHub answered HTTP 500')
  })

  it('a hosted Studio that cannot install, to who administers it: the newer version and why, with the deployment note', async () => {
    const reason = 'This Studio runs from a container image, so it is updated by starting it again with a newer image.'
    stubServer(server({ updates: status({ mode: 'hosted', canInstall: false, reason }) }))
    render(<StatusFooter />)
    fireEvent.click(await screen.findByRole('button', { name: 'Update available' }))
    const panel = await screen.findByTestId('build-updates')
    expect(panel.textContent).toContain('Version v1.141 is available')
    expect(panel.textContent).toContain(reason)
    expect(screen.queryByRole('button', { name: 'Update now' })).toBeNull()
    expect(screen.getByText(/Compare this against the release you deployed/)).toBeInTheDocument()
  })

  it('an older hosted Studio, which refuses: no update controls, and the deployment note stays', async () => {
    const hosted = server({ code: 403 })
    stubServer(hosted)
    render(<StatusFooter />)
    expect(await screen.findByText('v1.140')).toBeInTheDocument()
    await waitFor(() => expect(hosted.calls.some(c => c.url === '/api/updates')).toBe(true))
    await act(async () => {})
    expect(screen.queryByRole('button', { name: /update available|check for updates/i })).toBeNull()
    fireEvent.click(versionButton())
    expect(await screen.findByText(/Compare this against the release you deployed/)).toBeInTheDocument()
    expect(screen.getByText('GET /api/version')).toBeInTheDocument()
    expect(screen.queryByTestId('build-updates')).toBeNull()
  })

  it('on the collapsed rail, a dot says an update is available and opens Settings, Updates', async () => {
    stubServer(server())
    render(<StatusFooter collapsed />)
    fireEvent.click(await screen.findByRole('button', { name: 'Version v1.141 is available' }))
    expect(location.hash).toBe('#view=settings:updates')
  })
})

describe('versions', () => {
  it('compare as releases, ignoring a leading v and a git describe suffix', async () => {
    const { bare } = await import('../src/components/UpdatesSection')
    expect(bare('v1.140-1-gabc1234')).toBe(bare('v1.140'))
    expect(bare(' V1.140 ')).toBe('1.140')
    expect(bare('v1.140')).not.toBe(bare('v1.141'))
  })
})

describe('after an update that changed the window', () => {
  it('says to reopen the app', async () => {
    const { render, screen } = await import('@testing-library/react')
    const { UpdatesSection } = await import('../src/components/UpdatesSection')
    const status = { mode: 'app', current: { version: 'v1.140', builtAt: null }, policy: { check: true, install: 'manual', channel: 'stable' }, latest: null, available: false, canInstall: true, reason: null, state: 'idle', progress: null, error: null, checkedAt: null, previous: { version: 'v1.139' }, reopen: true }
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(status), { headers: { 'Content-Type': 'application/json' } })))
    render(<UpdatesSection />)
    expect(await screen.findByText(/Quit and reopen ACTIVATE Studio to finish/)).toBeInTheDocument()
    vi.unstubAllGlobals()
  })
})
