import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { UpdatesStatus } from '../src/api'
import { UpdatesSection } from '../src/components/UpdatesSection'
import { NEW_SHELL_LINE, openTerminal, STUDIO_RESTARTED, takeRestarted } from '../src/terminal/socket'
import { resetTerminalsEnd, TerminalsEndAsk, terminalsEndText } from '../src/terminalsEnd'

// A restart ends every open terminal on the Studio. Update now, Roll back
// and the other buttons that restart it say so where one is open, and ask
// first where one is in use, naming how many; with none open, or for
// someone who may not update (the count is refused), nothing changes. An
// automatic install that waits says what for. A pane whose shell the
// Studio's stop ended says so, and the next shell says it is a new one.

function status(over: Partial<UpdatesStatus> = {}): UpdatesStatus {
  return {
    mode: 'app',
    current: { version: 'v1.140', builtAt: '2026-10-01T12:00:00Z' },
    policy: { check: true, install: 'manual', channel: 'stable' },
    latest: { version: 'v1.141', publishedAt: '2026-10-20T12:00:00Z', notes: '- Faster search.', url: 'https://example.org/releases/v1.141' },
    available: true,
    canInstall: true,
    reason: null,
    state: 'idle',
    progress: null,
    error: null,
    checkedAt: '2026-10-21T08:00:00Z',
    previous: { version: 'v1.139' },
    ...over,
  } as UpdatesStatus
}

const reply = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code, headers: { 'Content-Type': 'application/json' } })

/** The server: the update status, and the open terminals, or the refusal
 *  someone who may not update gets (null). */
function stub(terminals: { open: number; inUse: number; unseen: number } | null, updates = status()) {
  const calls: { method: string; url: string }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    calls.push({ method, url })
    if (url === '/api/updates') return reply(updates)
    if (url === '/api/updates/terminals') return terminals ? reply(terminals) : reply({ error: "Only this Studio's administrators install updates." }, 403)
    if (url.startsWith('/api/updates/') && method === 'POST') return reply(updates)
    if (url === '/api/version') return reply({ version: 'v1.140', startedAt: '2026-10-21T08:00:00Z' })
    return reply({ error: 'not found' }, 404)
  }))
  return calls
}

const posted = (calls: { method: string; url: string }[], url: string) => calls.some(c => c.method === 'POST' && c.url === url)

function renderUpdates() {
  return render(<><UpdatesSection /><TerminalsEndAsk /></>)
}

afterEach(() => {
  vi.unstubAllGlobals()
  resetTerminalsEnd()
  localStorage.clear()
  sessionStorage.clear()
})

describe('a restart and the open terminals', () => {
  it('with none open, Update now installs as before and says nothing of terminals', async () => {
    const calls = stub({ open: 0, inUse: 0, unseen: 0 })
    renderUpdates()
    fireEvent.click(await screen.findByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(calls, '/api/updates/install')).toBe(true))
    expect(screen.queryByTestId('terminals-end')).toBeNull()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('with terminals open and none in use, says they end, and Update now asks nothing', async () => {
    const calls = stub({ open: 2, inUse: 0, unseen: 0 })
    renderUpdates()
    expect(await screen.findByTestId('terminals-end')).toHaveTextContent('2 open terminals on this Studio end when it restarts.')
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(calls, '/api/updates/install')).toBe(true))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('with a program running in one, asks first, naming how many, and Not now installs nothing', async () => {
    const calls = stub({ open: 3, inUse: 2, unseen: 0 })
    renderUpdates()
    expect(await screen.findByTestId('terminals-end')).toHaveTextContent('3 open terminals on this Studio end when it restarts. A program is running in 2 of them.')
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }))
    const ask = await screen.findByRole('dialog', { name: 'End 2 terminals in use?' })
    expect(ask).toHaveTextContent('Updating restarts the Studio, which ends every open terminal on it. A program is running in 2 of them')
    // A number only: nothing of whose, which folder or which program.
    expect(ask.textContent).not.toMatch(/alice|home|sleep|\//i)
    fireEvent.click(within(ask).getByRole('button', { name: 'Not now' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(posted(calls, '/api/updates/install')).toBe(false)

    fireEvent.click(screen.getByRole('button', { name: 'Update now' }))
    fireEvent.click(within(await screen.findByRole('dialog', { name: 'End 2 terminals in use?' })).getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(calls, '/api/updates/install')).toBe(true))
  })

  it('says a program may be running where the Studio cannot see into a terminal', () => {
    expect(terminalsEndText({ open: 2, inUse: 2, unseen: 2 })).toBe('2 open terminals on this Studio end when it restarts. A program may be running in both.')
    expect(terminalsEndText({ open: 1, inUse: 1, unseen: 1 })).toBe('An open terminal on this Studio ends when it restarts. A program may be running in it.')
    expect(terminalsEndText({ open: 4, inUse: 2, unseen: 1 })).toBe('4 open terminals on this Studio end when it restarts. A program is running in 1 of them, and may be in 1 more.')
    expect(terminalsEndText({ open: 3, inUse: 1, unseen: 0 })).toBe('3 open terminals on this Studio end when it restarts. A program is running in 1 of them.')
    expect(terminalsEndText({ open: 0, inUse: 0, unseen: 0 })).toBe('')
  })

  it('Roll back says in its own question what happens to the terminals, and asks no second one', async () => {
    const calls = stub({ open: 1, inUse: 1, unseen: 0 })
    renderUpdates()
    fireEvent.click(await screen.findByRole('button', { name: 'Roll back to v1.139' }))
    const ask = await screen.findByRole('dialog', { name: 'Roll back to v1.139?' })
    await waitFor(() => expect(ask).toHaveTextContent('An open terminal on this Studio ends when it restarts. A program is running in it.'))
    fireEvent.click(within(ask).getByRole('button', { name: 'Roll back' }))
    await waitFor(() => expect(posted(calls, '/api/updates/rollback')).toBe(true))
    expect(screen.queryByRole('dialog', { name: /terminal/ })).toBeNull()
  })

  it('someone who may not update the Studio sees nothing new: the count is refused', async () => {
    const calls = stub(null)
    renderUpdates()
    await screen.findByRole('button', { name: 'Update now' })
    await waitFor(() => expect(calls.some(c => c.url === '/api/updates/terminals')).toBe(true))
    expect(screen.queryByTestId('terminals-end')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Update now' }))
    await waitFor(() => expect(posted(calls, '/api/updates/install')).toBe(true))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('an automatic install that waits says what for, and that Update now installs at once', async () => {
    stub({ open: 1, inUse: 1 }, status({ policy: { check: true, install: 'auto', channel: 'stable' }, waitingFor: ['a program running in an open terminal', 'a transfer'] }))
    renderUpdates()
    expect(await screen.findByTestId('update-waits')).toHaveTextContent(
      'It installs by itself once the Studio has been idle for ten minutes, and now waits for a program running in an open terminal and a transfer. Update now installs it at once.')
  })

  it('what an automatic install waits for comes and goes while the page is open, with the terminals line', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const auto = { policy: { check: true, install: 'auto' as const, channel: 'stable' as const } }
      let updates = status(auto)
      let terminals = { open: 1, inUse: 0, unseen: 0 }
      vi.stubGlobal('fetch', vi.fn(async (input: string) => {
        const url = String(input)
        if (url === '/api/updates') return reply(updates)
        if (url === '/api/updates/terminals') return reply(terminals)
        return reply({ error: 'not found' }, 404)
      }))
      renderUpdates()
      expect(await screen.findByTestId('terminals-end')).toHaveTextContent(/^An open terminal on this Studio ends when it restarts\.$/)
      expect(screen.queryByTestId('update-waits')).toBeNull()

      // A program starts in the terminal; the server's next look sees it.
      updates = status({ ...auto, waitingFor: ['a program running in an open terminal'] })
      terminals = { open: 1, inUse: 1, unseen: 0 }
      await act(async () => { await vi.advanceTimersByTimeAsync(31_000) })
      await waitFor(() => expect(screen.getByTestId('update-waits')).toHaveTextContent('now waits for a program running in an open terminal'))
      await waitFor(() => expect(screen.getByTestId('terminals-end')).toHaveTextContent('A program is running in it.'))

      // It ends.
      updates = status(auto)
      terminals = { open: 1, inUse: 0, unseen: 0 }
      await act(async () => { await vi.advanceTimersByTimeAsync(31_000) })
      await waitFor(() => expect(screen.queryByTestId('update-waits')).toBeNull())
      await waitFor(() => expect(screen.getByTestId('terminals-end')).toHaveTextContent(/^An open terminal on this Studio ends when it restarts\.$/))
    } finally { vi.useRealTimers() }
  })
})

/** A WebSocket the test plays the server's side of. */
class FakeWS {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 3
  static last: FakeWS
  readyState = FakeWS.CONNECTING
  binaryType = ''
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  constructor(public url: string) { FakeWS.last = this }
  send() {}
  close() { this.readyState = FakeWS.CLOSED; this.onclose?.() }
  open() { this.readyState = FakeWS.OPEN; this.onopen?.() }
  message(bytes: Uint8Array) { this.onmessage?.({ data: new Uint8Array(bytes).buffer as ArrayBuffer }) }
}

const read = (link: ReturnType<typeof openTerminal>) => {
  const seen: string[] = []
  link.onData(d => seen.push(typeof d === 'string' ? d : new TextDecoder().decode(d)))
  return seen
}
/** A tab's own session storage; local storage is the browser's, one for
 *  every tab. */
class TabStorage {
  private m = new Map<string, string>()
  get length() { return this.m.size }
  key(i: number) { return [...this.m.keys()][i] ?? null }
  getItem(k: string) { return this.m.get(k) ?? null }
  setItem(k: string, v: string) { this.m.set(k, String(v)) }
  removeItem(k: string) { this.m.delete(k) }
  clear() { this.m.clear() }
}

/** The terminal code of a page loaded in a tab with that session storage. */
async function inTab(tab: TabStorage) {
  vi.stubGlobal('sessionStorage', tab)
  vi.resetModules()
  return import('../src/terminal/socket')
}

const stop = () => FakeWS.last.message(Uint8Array.from([0x04, ...new TextEncoder().encode('{"code":null,"studio":"restart"}')]))
const prompt = () => { FakeWS.last.open(); FakeWS.last.message(Uint8Array.from([0x03, ...new TextEncoder().encode('alex@studio:~$ ')])) }

describe('a shell the Studio\'s restart ended', () => {
  it('says the Studio restarted; Reconnect in its place says the new shell is new, and + says nothing', () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const link = openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    let code: number | null | undefined
    link.onExit(c => { code = c })
    FakeWS.last.message(Uint8Array.from([0x04, ...new TextEncoder().encode('{"code":null,"studio":"restart"}')]))
    expect(code).toBeNull()
    expect(link.state).toBe('closed')
    expect(link.reason).toBe(STUDIO_RESTARTED)

    // A shell opened with + on the same page had none before it.
    const plus = openTerminal({ kind: 'local' }, 80, 24)
    const plusSeen = read(plus)
    prompt()
    expect(plusSeen.join('')).toBe('alex@studio:~$ ')

    // Reconnect: the panel's own watcher reads first, then the view; both
    // get the line, before the shell's prompt.
    const again = openTerminal({ kind: 'local' }, 80, 24, { afterStop: true })
    const watcher = read(again), view = read(again)
    prompt()
    expect(view.join('')).toBe(`\x1b[2m${NEW_SHELL_LINE}\x1b[0m\r\nalex@studio:~$ `)
    expect(watcher.join('')).toContain(NEW_SHELL_LINE)
  })

  it('two tabs with a shell each, both reloaded after the restart: the first shell in each says it is new, once', async () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const a = new TabStorage(), b = new TabStorage()
    const first = await inTab(a)
    first.openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    stop()
    const second = await inTab(b)
    second.openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    stop()
    // Both tabs reload onto the new version.
    window.dispatchEvent(new Event('pagehide'))
    for (const tab of [a, b]) {
      const next = await inTab(tab)
      const one = read(next.openTerminal({ kind: 'local' }, 80, 24))
      prompt()
      expect(one.join('')).toContain(NEW_SHELL_LINE)
      const two = read(next.openTerminal({ kind: 'local' }, 80, 24))
      prompt()
      expect(two.join('')).not.toContain(NEW_SHELL_LINE)
    }
    // Long after the stop, nothing is said.
    const later = new TabStorage()
    later.setItem('ade:terminal-restarted', String(Date.now() - 11 * 60_000))
    expect((await inTab(later)).takeRestarted()).toBe(false)
  })

  it('a fresh tab beside one whose shell the restart ended says nothing', async () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const stayed = await inTab(new TabStorage())
    stayed.openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    stop()
    const fresh = await inTab(new TabStorage())
    const seen = read(fresh.openTerminal({ kind: 'local' }, 80, 24))
    prompt()
    expect(seen.join('')).toBe('alex@studio:~$ ')
  })

  it('a shell that exited by itself says nothing of a restart', () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const link = openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    FakeWS.last.message(Uint8Array.from([0x04, ...new TextEncoder().encode('{"code":0}')]))
    expect(link.reason).toBeNull()
    expect(takeRestarted()).toBe(false)
  })
})
