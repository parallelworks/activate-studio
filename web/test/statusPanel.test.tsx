import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AppConfig } from '../src/config'
import { reloadPanelState, setPanelView, setSideShown } from '../src/panelState'
import { share, type AiHealth } from '../src/statusShare'
import { PageSideViewHost } from '../src/components/RunPane'
import type { UserLibrary } from '../src/api'
import { tellLastSearch } from '../src/lastSearch'
import { tellLibrariesLooked } from '../src/libraryState'
import {
  PanelToggle, StatusPanel, activitySummary, delegatedState, connectionsSummary, connectionLines, freshLibraries, librariesSummary, libraryLines, modelSummary, resetStatusPanelForTests,
} from '../src/components/StatusPanel'

const lib = { id: 'kb', label: 'Knowledge base', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: false } }
const cfg = (over: Partial<AppConfig> = {}): AppConfig => ({
  appName: 'Studio', iconUrl: null, iconUrlDark: null, faviconUrl: null, faviconUrlDark: null, theme: 'light', accent: 'navy', surface: 'neutral',
  kbLabel: 'Knowledge base', suggestedPrompts: [], bannerText: '', bannerColor: '#000', bannerWhenEmbedded: false,
  user: { id: 'u1', username: 'me' }, loaded: true, platform: true, libraries: [lib], ...over,
})

const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString()
const DATA: Record<string, unknown> = {
  '/api/delegated': { sessions: [
    { session: '20261021-120000-ab12cd34', objective: 'Review the results', state: 'waiting' },
    { session: '20261020-120000-cd34ef56', objective: 'Finished long ago', state: 'finished' },
  ] },
  '/api/fleet': { agents: [{ id: 'watcher-1', name: 'Queue watcher', state: 'working' }, { id: 'gone-1', name: 'Retired one', state: 'retired' }] },
  '/api/runs': { runs: [
    { slug: 'bench-00041', workflow: 'bench', owner: null, launchedAt: ago(300), state: 'running', endedAt: null },
    { slug: 'hello-00007', workflow: 'hello', owner: 'me', launchedAt: ago(4000), state: 'completed', endedAt: ago(3900) },
    { slug: 'theirs-00001', workflow: 'theirs', owner: 'someone-else', launchedAt: ago(100), state: 'running', endedAt: null },
  ] },
  '/api/sessions': { sessions: [
    { name: 'explorer', user: 'me', type: 'endpoint', status: 'running', healthy: true, url: 'https://explorer.sessions.test/', ownHost: true, run: null, resource: null, createdAt: null },
    { name: 'stopped', user: 'me', type: 'endpoint', status: 'off', healthy: null, url: null, ownHost: false, run: null, resource: null, createdAt: null },
  ] },
  '/api/index/status': { running: false, lastSweepAt: ago(120), lastSweepMs: 10, lastChanges: [], lastError: null, sweepIntervalSec: 300 },
  '/api/user-libraries': { libraries: [], available: false },
  '/api/settings/mcp-servers': { servers: [{ name: 'crm', url: 'http://crm.test', tools: 0, error: '401 unauthorized', checkedAt: ago(5) }] },
}
let asked: string[] = []

beforeEach(() => {
  asked = []
  localStorage.clear()
  resetStatusPanelForTests()
  reloadPanelState()
  setPanelView('search')
  setSideShown('chat', false); setSideShown('page', false)
  share({ ai: { ok: true, status: 'ok', models: 3, gatewayHost: 'gw.test', message: null, lastCallFailure: null, checkedAt: ago(1) }, stats: null, authEnabled: false, model: 'model-a', modelProvider: 'Provider A' })
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url)
    const body = DATA[url.split('?')[0]]
    return body ? new Response(JSON.stringify(body), { status: 200 }) : new Response('{}', { status: 404 })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); location.hash = '' })

const openPanel = () => { localStorage.setItem('ade-status-panel', '1'); reloadPanelState() }
const head = (title: string) => screen.getByRole('button', { name: new RegExp(`^${title}`) })

describe('the status panel toggle', () => {
  it('opens and closes the panel and remembers the choice', () => {
    render(<><PanelToggle /><StatusPanel view="search" cfg={cfg()} /></>)
    // jsdom is 1024 wide: narrow, so closed until asked for.
    expect(screen.queryByRole('complementary', { name: 'Status' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show the status panel' }))
    expect(screen.getByRole('complementary', { name: 'Status' })).toBeInTheDocument()
    expect(localStorage.getItem('ade-status-panel')).toBe('1')
    // While it shows, the page's toggle gives way to the panel's own.
    expect(screen.queryByRole('button', { name: 'Show the status panel' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Hide the status panel' }))
    expect(screen.queryByRole('complementary', { name: 'Status' })).toBeNull()
    expect(localStorage.getItem('ade-status-panel')).toBe('0')
  })

  it('starts open when it was left open, and keeps each card as it was left', async () => {
    openPanel()
    const { unmount } = render(<StatusPanel view="search" cfg={cfg()} />)
    expect(screen.getByRole('complementary', { name: 'Status' })).toBeInTheDocument()
    await waitFor(() => expect(head('Libraries')).toHaveAttribute('aria-expanded', 'false'))
    fireEvent.click(head('Libraries'))
    expect(head('Libraries')).toHaveAttribute('aria-expanded', 'true')
    expect(JSON.parse(localStorage.getItem('ade-status-cards')!)).toEqual({ libraries: true })
    unmount()
    render(<StatusPanel view="search" cfg={cfg()} />)
    await waitFor(() => expect(head('Libraries')).toHaveAttribute('aria-expanded', 'true'))
    expect(screen.getByText('Library settings')).toBeInTheDocument()
  })

  it('steps aside for the page\'s side view, and its toggle hides the side view', () => {
    openPanel()
    setPanelView('chat')
    render(<><PanelToggle /><StatusPanel view="chat" cfg={cfg()} /></>)
    expect(screen.getByRole('complementary', { name: 'Status' })).toBeInTheDocument()
    act(() => setSideShown('chat', true))
    expect(screen.queryByRole('complementary', { name: 'Status' })).toBeNull()
    const hide = vi.fn()
    window.addEventListener('ade:side-view-hide', e => hide((e as CustomEvent).detail))
    fireEvent.click(screen.getByRole('button', { name: 'Show the status panel' }))
    expect(hide).toHaveBeenCalledWith('chat')
    expect(localStorage.getItem('ade-status-panel')).toBe('1')
  })
})

describe('the cards', () => {
  it('say the one thing worth knowing on each header line', async () => {
    openPanel()
    render(<StatusPanel view="search" cfg={cfg()} />)
    // A task waiting on the viewer; a working agent and a running run of the
    // viewer's (someone else's run is not counted).
    await waitFor(() => expect(head('Activity')).toHaveTextContent('1 needs you · 2 running'))
    expect(head('Libraries')).toHaveTextContent('synced 2m ago')
    expect(head('Model')).toHaveTextContent('model-a')
    expect(head('Connections')).toHaveTextContent('1 needs attention')
    // Activity opens by default: live work only, then the viewer's runs.
    expect(screen.getByText('Review the results')).toBeInTheDocument()
    expect(screen.queryByText('Finished long ago')).toBeNull()
    expect(screen.queryByText('Retired one')).toBeNull()
    expect(screen.queryByText('theirs')).toBeNull()
    await waitFor(() => expect(screen.getByText('explorer')).toBeInTheDocument())
    expect(screen.queryByText('stopped')).toBeNull()
  })

  it('leave out the Model card while AI features are off', async () => {
    openPanel()
    render(<StatusPanel view="search" cfg={cfg({ aiEnabled: false })} />)
    await waitFor(() => expect(head('Libraries')).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: /^Model/ })).toBeNull()
    expect(head('Connections')).toBeInTheDocument()
  })

  it('say what Connections lists, grouped as the platform, MCP servers, and machines with remote libraries', async () => {
    openPanel()
    const remote = { ...lib, id: 'lab', label: 'Lab index', primary: false, site: 'cluster-a' }
    render(<StatusPanel view="search" cfg={cfg({ libraries: [lib, remote] })} />)
    await waitFor(() => expect(head('Connections')).toHaveTextContent('1 needs attention'))
    fireEvent.click(head('Connections'))
    const card = document.querySelector('[data-card=connections]') as HTMLElement
    expect(card).toHaveTextContent('What this Studio connects to beyond its own folder and index.')
    const groups = [...card.querySelectorAll('.status-group')].map(g => [
      g.querySelector('.status-group-label')?.textContent,
      [...g.querySelectorAll('.status-row-name')].map(n => n.textContent),
    ])
    expect(groups).toEqual([
      ['ACTIVATE platform', ['Platform']],
      ['Attached MCP servers', ['crm']],
      ['Machines with remote libraries', ['cluster-a']],
    ])
    fireEvent.click(screen.getByRole('button', { name: 'MCP server settings' }))
    expect(location.hash).toBe('#view=settings:rag')
  })

  it('shows a delegated session that stopped on an error in the last hour as failed, not working', () => {
    const now = Date.parse('2026-11-22T18:00:00Z')
    expect(delegatedState({ session: 's', objective: 'o', state: 'stopped', finished: '2026-11-22T17:40:00Z' }, now)).toBe('failed')
    expect(delegatedState({ session: 's', objective: 'o', state: 'stopped', finished: '2026-11-22T16:00:00Z' }, now)).toBe('stopped')
    expect(delegatedState({ session: 's', objective: 'o', state: 'waiting' }, now)).toBe('input-required')
    const failed = { id: 's', objective: 'o', state: 'failed' }
    expect(activitySummary({ tasks: [failed], fleet: [], runs: [], sessions: [] }).text).not.toMatch(/running/)
  })

  it('summarize from the data alone', () => {
    expect(activitySummary({ tasks: [], fleet: [], runs: [], sessions: [] }).text).toBe('idle')
    expect(activitySummary({ tasks: null, fleet: null, runs: null, sessions: [{} as never, {} as never] }).text).toBe('2 sessions')
    const lines = libraryLines([lib], [{ id: 'u-a', label: 'Mine', site: 'cluster-a', sourceDir: '~', sourceRoot: null, indexRoot: null, state: 'failed', run: null, error: 'boom', builtAt: null, directories: null, files: null, scheduler: null }], null)
    expect(lines.map(l => [l.label, l.kind, l.state])).toEqual([['Knowledge base', 'on this computer', 'indexed'], ['Mine', 'on cluster-a', 'failed']])
    expect(librariesSummary(lines, null).text).toBe('1 failed')
    // Where people sign in, the main library is the shared one.
    expect(libraryLines([lib], null, null, true, true)[0].kind).toBe('shared')
    // The main library's state is the index status's now, not the config's
    // from when the page loaded: a build that finished since shows at once.
    const stale = { ...lib, caps: { ...lib.caps, index: false } }
    expect(libraryLines([stale], null, null)[0].state).toBe('not indexed')
    expect(libraryLines([stale], null, null, true)[0]).toMatchObject({ state: 'indexed', tone: 'success' })
    expect(libraryLines([lib], null, null, false)[0].state).toBe('not indexed')
    // Another library keeps its own state.
    expect(libraryLines([{ ...stale, id: 'other', primary: false }], null, null, true)[0].state).toBe('not indexed')
    // A keep-copy library indexed since the page loaded reads as the live
    // list has it, not as the config did; the config's list stays the list.
    const copy = { ...stale, id: 'kc', label: 'Copy', primary: false }
    const live = [{ ...copy, caps: { ...copy.caps, index: true } }, { ...lib, id: 'not-mine', primary: false }]
    expect(freshLibraries([copy], live).map(l => [l.id, l.caps.index])).toEqual([['kc', true]])
    expect(libraryLines(freshLibraries([copy], live), null, null)[0]).toMatchObject({ label: 'Copy', state: 'indexed', tone: 'success' })
    expect(freshLibraries([copy], null)).toEqual([copy])
    const conns = connectionLines({ platform: false, authEnabled: true, ai: null, mcp: [{ name: 'crm', tools: 4, error: null, checkedAt: ago(1) }], libs: [lib], userLibs: null })
    expect(conns.map(c => `${c.kind} ${c.name}: ${c.meta}`)).toEqual(['platform Platform: sign in with ACTIVATE to use it', 'mcp crm: connected, 4 tools'])
    expect(connectionsSummary(conns).text).toBe('1 needs attention')
    const ai = { ok: false, models: 0, gatewayHost: '', message: null, lastCallFailure: null, checkedAt: ago(1) }
    expect(modelSummary({ ...ai, status: 'off' }, null)).toEqual({ text: 'AI features off', tone: 'muted' })
    expect(modelSummary({ ...ai, status: 'auth' }, null)).toEqual({ text: 'model key rejected', tone: 'warning' })
    // The endpoint asks for a key and none was sent: said so, not rejected.
    expect(modelSummary({ ...ai, status: 'auth', noKey: true }, null)).toEqual({ text: 'model asks for a key', tone: 'warning' })
  })

  it("say the platform row as far as it was checked, where the models come from an endpoint of the Studio's own", () => {
    const health = { ok: true, status: 'ok' as const, models: 1, gatewayHost: '127.0.0.1:7792', message: null, lastCallFailure: null, checkedAt: ago(1) }
    const platform = (o: { platform: boolean; authEnabled: boolean; ai: AiHealth }) => {
      const rows = connectionLines({ ...o, mcp: null, libs: [], userLibs: null })
      return { row: rows.find(r => r.key === 'platform'), summary: connectionsSummary(rows) }
    }
    // An endpoint beside an ACTIVATE sign-in: the endpoint's key never goes
    // to the platform, and the sign-in is not tried here. No warning.
    const beside = platform({ platform: true, authEnabled: false, ai: { ...health, platformAccess: false, endpoint: true } })
    expect(beside.row).toMatchObject({ name: 'Platform', meta: 'not checked', sub: "Signed in to ACTIVATE. The assistant uses this Studio's own endpoint.", tone: 'muted' })
    expect(beside.summary).toEqual({ text: '1 not checked', tone: null })
    // An endpoint and no sign-in: as before.
    expect(platform({ platform: false, authEnabled: true, ai: { ...health, platformAccess: false, endpoint: true } }).row)
      .toMatchObject({ meta: 'sign in with ACTIVATE to use it', tone: 'warning' })
    expect(platform({ platform: false, authEnabled: false, ai: { ...health, platformAccess: false, endpoint: true } }).row).toBeUndefined()
    // A platform key the models take and the platform refuses: still warns.
    const refused = platform({ platform: true, authEnabled: false, ai: { ...health, platformAccess: false, endpoint: false } })
    expect(refused.row).toMatchObject({ meta: 'your key does not reach it', tone: 'warning' })
    expect(refused.summary.text).toBe('1 needs attention')
    // A platform key the platform takes.
    expect(platform({ platform: true, authEnabled: false, ai: { ...health, platformAccess: true, endpoint: false } }).row).toMatchObject({ meta: 'connected', tone: 'success' })
  })

  it('leave out agents where the Agents page is hidden, and runs and sessions without Workflows or a platform', async () => {
    openPanel()
    const { unmount } = render(<StatusPanel view="search" cfg={cfg({ sections: ['chat', 'library', 'workflows'] })} />)
    await waitFor(() => expect(head('Activity')).toBeInTheDocument())
    expect(screen.queryByText('Review the results')).toBeNull()
    expect(screen.getByText('bench')).toBeInTheDocument()
    expect(asked).not.toContain('/api/delegated')
    expect(asked).not.toContain('/api/fleet')
    unmount()
    resetStatusPanelForTests(); asked = []
    const next = render(<StatusPanel view="search" cfg={cfg({ platform: false, localCode: true })} />)
    await waitFor(() => expect(screen.getByText('Review the results')).toBeInTheDocument())
    expect(screen.queryByText('bench')).toBeNull()
    expect(screen.queryByText('explorer')).toBeNull()
    expect(asked).not.toContain('/api/runs')
    expect(asked).not.toContain('/api/sessions')
    next.unmount()
    // Delegated work opens on the Code page, which needs ACTIVATE.
    resetStatusPanelForTests(); asked = []
    render(<StatusPanel view="search" cfg={cfg({ platform: false })} />)
    await waitFor(() => expect(asked).toContain('/api/fleet'))
    await act(async () => { await new Promise(r => setTimeout(r, 20)) })
    expect(screen.queryByText('Review the results')).toBeNull()
    expect(asked).not.toContain('/api/delegated')
  })

  it('polls only while open, and reads attached servers without contacting them after the first check', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      openPanel()
      const { unmount } = render(<StatusPanel view="search" cfg={cfg()} />)
      await waitFor(() => expect(asked).toContain('/api/settings/mcp-servers'))
      const first = asked.filter(u => u === '/api/delegated').length
      await act(async () => { await vi.advanceTimersByTimeAsync(10_000) })
      expect(asked.filter(u => u === '/api/delegated').length).toBe(first + 1)
      expect(asked).toContain('/api/settings/mcp-servers?cached=1')
      // The platform's session list waits for its minute.
      expect(asked.filter(u => u === '/api/sessions').length).toBe(1)
      unmount()
      const n = asked.length
      await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
      expect(asked.length).toBe(n)
    } finally { vi.useRealTimers() }
  })
})

describe('opening from the panel', () => {
  it('sends a run to the chat\'s side view on the chat page', async () => {
    openPanel()
    const post = vi.spyOn(window, 'postMessage')
    render(<StatusPanel view="chat" cfg={cfg()} />)
    fireEvent.click(await screen.findByText('bench'))
    expect(post).toHaveBeenCalledWith({ type: 'ade-side-view', run: 'bench-00041' }, window.location.origin)
  })

  it('goes to the Workflows page from elsewhere and opens the run in its side view', async () => {
    openPanel()
    const post = vi.spyOn(window, 'postMessage')
    render(<StatusPanel view="library" cfg={cfg()} />)
    fireEvent.click(await screen.findByText('bench'))
    expect(location.hash).toBe('#view=workflows')
    expect(post).not.toHaveBeenCalled()
    // The Workflows page's side view takes it once it is mounted.
    render(<PageSideViewHost />)
    expect(post).toHaveBeenCalledWith({ type: 'ade-side-view', target: 'page', run: 'bench-00041' }, window.location.origin)
  })

  it('opens an agent\'s task on the Agents page', async () => {
    openPanel()
    render(<StatusPanel view="library" cfg={cfg()} />)
    fireEvent.click(await screen.findByText('Review the results'))
    expect(location.hash).toBe('#view=code?session=20261021-120000-ab12cd34')
    fireEvent.click(screen.getByText('Queue watcher'))
    expect(location.hash).toBe('#view=agents:fleet?agent=watcher-1')
  })
})

// A library on another computer is in Status as its card in Settings has
// it, from what the Studio knows: a green dot and a count stood there
// through a refused sign-in, a deleted index and a computer that was off.
describe('a library on another computer', () => {
  const remote = (id: string, over: Partial<UserLibrary> = {}) => ({
    id, label: id, transport: 'ssh', site: 'ada@storage-lab1.example.org', destination: 'ada@storage-lab1.example.org', sourceDir: '~/x', sourceRoot: '/home/ada/x', indexRoot: '/home/ada/i',
    state: 'ready', run: null, error: null, builtAt: '2026-12-01T00:00:00Z', directories: 1, files: 19, scheduler: null, ...over,
  }) as unknown as UserLibrary
  const gone = (id: string, over: object) => ({ id, folderGone: false, indexGone: false, line: `why ${id}`, ...over })
  const serve = (libs: UserLibrary[], known: { current: object }) => {
    const base = fetch as unknown as (u: string) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url === '/api/user-libraries') { asked.push(url); return new Response(JSON.stringify({ libraries: libs, available: true })) }
      if (url === '/api/user-libraries/known') { asked.push(url); return new Response(JSON.stringify(known.current)) }
      return base(url)
    }))
  }
  const row = (label: string) => screen.getByText(label, { selector: '[data-card=libraries] .status-row-name' }).closest('.status-row') as HTMLElement
  const meta = (label: string) => row(label).querySelector('.status-row-meta')?.textContent

  it('says what is wrong there in its card\'s words, and asks no computer to find out', async () => {
    const reason = 'its index took too long to answer'
    const known = { current: { gone: [
      gone('refused', { unreached: 'sign-in' }), gone('away', { unreached: 'answer' }), gone('noindex', { indexGone: true }), gone('nofolder', { folderGone: true }), gone('shut', { indexUnread: true }),
    ], unasked: ['fresh'] } }
    serve([...['refused', 'away', 'noindex', 'nofolder', 'shut', 'fresh', 'well'].map(id => remote(id)), remote('slow', { lastSearch: { at: ago(9), reason, partial: false } }),
      remote('partly', { lastSearch: { at: ago(9), reason, partial: true } }), remote('busy', { state: 'updating' })], known)
    openPanel()
    render(<StatusPanel view="search" cfg={cfg()} />)
    await waitFor(() => expect(head('Libraries')).toHaveTextContent('6 unavailable'))
    fireEvent.click(head('Libraries'))
    expect(['refused', 'away', 'noindex', 'nofolder', 'shut', 'slow', 'fresh', 'well', 'partly', 'busy'].map(meta))
      .toEqual(['sign-in refused', 'not reachable', 'index gone', 'folder gone', 'cannot be read', 'last search failed', 'not checked yet', '19 files', '19 files', 'updating'])
    expect(row('refused')).toHaveAttribute('title', 'why refused')
    expect(row('slow')).toHaveAttribute('title', reason)
    expect(asked.filter(u => /\/there|\/check/.test(u))).toEqual([])
    // The computer they are on is not shown as well either.
    fireEvent.click(head('Connections'))
    expect(document.querySelector('[data-card=connections]')).toHaveTextContent('ada@storage-lab1.example.orgsign-in refused')
  })

  // For the first second after the page opened each was green with its old
  // count, a computer that refused the sign-in too.
  it('is not checked yet until the Studio has said what it knows, never well before', async () => {
    let list = (_: Response) => {}
    let known = (_: Response) => {}
    const base = fetch as unknown as (u: string) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url === '/api/user-libraries') return new Promise<Response>(f => { list = f })
      if (url === '/api/user-libraries/known') { asked.push(url); return new Promise<Response>(f => { known = f }) }
      return base(url)
    }))
    openPanel()
    const far = { ...lib, id: 'u-lab', label: 'u-lab', primary: false, site: 'ada@storage-lab1.example.org' }
    render(<StatusPanel view="search" cfg={cfg({ libraries: [lib, far] })} />)
    fireEvent.click(head('Libraries'))
    fireEvent.click(head('Connections'))
    const site = () => document.querySelector('[data-card=connections]')!.textContent
    // Before the list of the person's own has come: asked beside it.
    expect(meta('u-lab')).toBe('not checked yet')
    expect(site()).toContain('ada@storage-lab1.example.orgnot checked yet')
    expect(asked).toContain('/api/user-libraries/known')
    await act(async () => { list(new Response(JSON.stringify({ libraries: [remote('u-lab')], available: true }))) })
    await waitFor(() => expect(row('u-lab')).toHaveAttribute('title', expect.stringContaining('Last counted: 19 files.')))
    expect(meta('u-lab')).toBe('not checked yet')
    expect(site()).toContain('ada@storage-lab1.example.orgnot checked yet')
    expect(meta('Knowledge base')).toBe('indexed')
    await act(async () => { known(new Response(JSON.stringify({ gone: [], unasked: [] }))) })
    await waitFor(() => expect(meta('u-lab')).toBe('19 files'))
    expect(site()).toContain('1 library')
  })

  it('follows a search made here at once', async () => {
    const known = { current: { gone: [] as object[], unasked: [] } }
    serve([remote('u-lab')], known)
    openPanel()
    render(<StatusPanel view="search" cfg={cfg()} />)
    await waitFor(() => expect(asked).toContain('/api/user-libraries/known'))
    fireEvent.click(head('Libraries'))
    await waitFor(() => expect(meta('u-lab')).toBe('19 files'))
    known.current = { gone: [gone('u-lab', { indexGone: true })], unasked: [] }
    act(() => tellLastSearch({ 'u-lab': { at: ago(0), reason: 'its index is not there', partial: false } }))
    await waitFor(() => expect(meta('u-lab')).toBe('index gone'))
    known.current = { gone: [], unasked: [] }
    act(() => tellLastSearch({ 'u-lab': null }))
    await waitFor(() => expect(meta('u-lab')).toBe('19 files'))
  })

  // The Studio knew at 1.2 seconds what Status said at 11.
  it('is asked for again soon while it is not checked yet, and slower again where it stays so', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const known = { current: { gone: [] as object[], unasked: ['u-lab'] } }
      serve([remote('u-lab')], known)
      openPanel()
      render(<StatusPanel view="search" cfg={cfg()} />)
      await waitFor(() => expect(asked).toContain('/api/user-libraries/known'))
      fireEvent.click(head('Libraries'))
      const reads = () => asked.filter(u => u === '/api/user-libraries/known').length
      const pass = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
      await waitFor(() => expect(meta('u-lab')).toBe('not checked yet'))
      await pass(20_000)
      const soon = reads()
      expect(soon).toBeGreaterThanOrEqual(9)
      expect(soon).toBeLessThanOrEqual(13)
      await pass(10_000)
      const was = reads()
      await pass(60_000)
      expect(reads() - was).toBe(6)
      // Known at last: said, and read no more often than any other.
      known.current = { gone: [], unasked: [] }
      await pass(10_000)
      expect(meta('u-lab')).toBe('19 files')
      const at = reads()
      await pass(60_000)
      expect(reads() - at).toBe(6)
      expect(asked.filter(u => /\/there|\/check|\/search/.test(u))).toEqual([])
    } finally { vi.useRealTimers() }
  })

  // A page reloaded while its computer does not answer has its list of
  // libraries late: the cards had said it, Status 8 seconds after them.
  it('follows a card before the list of the person\'s libraries has come', async () => {
    const known = { current: { gone: [] as object[], unasked: [] } }
    const base = fetch as unknown as (u: string) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn((url: string) => {
      if (url === '/api/user-libraries') return new Promise<Response>(() => {})
      if (url === '/api/user-libraries/known') return Promise.resolve(new Response(JSON.stringify(known.current)))
      return base(url)
    }))
    openPanel()
    const far = { ...lib, id: 'u-lab', label: 'u-lab', primary: false, site: 'ada@storage-lab1.example.org' }
    render(<StatusPanel view="search" cfg={cfg({ libraries: [lib, far] })} />)
    fireEvent.click(head('Libraries'))
    await waitFor(() => expect(meta('u-lab')).toBe('indexed'))
    known.current = { gone: [gone('u-lab', { unreached: 'answer' })], unasked: [] }
    act(() => tellLibrariesLooked())
    await waitFor(() => expect(meta('u-lab')).toBe('not reachable'))
  })

  // For ten seconds after the Check that put a sign-in right, Status said
  // "last search failed" of each library there: it had read the list before.
  it('takes a Check that answered over the search before it', async () => {
    const said = { at: ago(1), reason: 'ada@storage-lab1.example.org refused the sign-in over ssh', partial: false }
    const known = { current: { gone: [] as object[], unasked: [], lastSearch: { a: said, b: said } as Record<string, object | null> } }
    serve([remote('a', { lastSearch: said }), remote('b', { lastSearch: said })], known)
    openPanel()
    render(<StatusPanel view="search" cfg={cfg()} />)
    await waitFor(() => expect(head('Libraries')).toHaveTextContent('2 unavailable'))
    fireEvent.click(head('Libraries'))
    expect(['a', 'b'].map(meta)).toEqual(['last search failed', 'last search failed'])
    known.current = { gone: [], unasked: [], lastSearch: { a: null, b: null } }
    act(() => tellLibrariesLooked())
    await waitFor(() => expect(['a', 'b'].map(meta)).toEqual(['19 files', '19 files']))
  })

  it('says a copy whose last pass failed as its card does, with its count, not as unavailable', async () => {
    const copy = { ...lib, id: 'copy', label: 'Lab seals', primary: false, writable: false }
    const why = 'ada@storage-lab1 refused the sign-in (Permission denied). Press Update now.'
    const live = { ...copy, build: { state: 'ready', error: null, files: 5 }, copyOf: { location: 'saved:a', path: '', error: why as string | null } }
    const base = fetch as unknown as (u: string) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn(async (url: string) => (url === '/api/libraries' ? new Response(JSON.stringify({ libraries: [lib, live] })) : base(url))))
    share({ stats: { libraries: [{ id: 'copy', label: 'Lab seals', site: null, writable: false, available: true, files: 5 }] } as never })
    openPanel()
    render(<StatusPanel view="search" cfg={cfg({ libraries: [lib, copy] })} />)
    await waitFor(() => expect(head('Libraries')).toHaveTextContent('1 not up to date'))
    fireEvent.click(head('Libraries'))
    expect(meta('Lab seals')).toBe('5 files')
    expect(row('Lab seals')).toHaveTextContent('ready; the last pass failed')
    expect(row('Lab seals')).toHaveAttribute('title', why)
    expect(libraryLines([live as never], null, null)[0]).toMatchObject({ tone: 'warning', kept: 'ready; the last pass failed' })
    // While it is copied again, and once that went through, nothing is wrong.
    expect(libraryLines([{ ...live, build: { ...live.build, state: 'updating' } } as never], null, null)[0].tone).toBe('success')
    expect(libraryLines([{ ...live, copyOf: { ...live.copyOf, error: null } } as never], null, null)[0].tone).toBe('success')
  })

  it('its computer\'s name breaks after the @ and each dot, not inside a word', async () => {
    serve([remote('u-lab')], { current: { gone: [], unasked: [] } })
    openPanel()
    render(<StatusPanel view="search" cfg={cfg()} />)
    await waitFor(() => expect(head('Libraries')).toBeInTheDocument())
    fireEvent.click(head('Libraries'))
    const name = await waitFor(() => row('u-lab').querySelector('.machine-label') as HTMLElement)
    expect(name.textContent).toBe('ada@storage-lab1.example.org')
    expect(name.innerHTML.replace(/<svg.*<\/svg>/, '')).toBe('ada@<wbr>storage-lab1.<wbr>example.<wbr>org')
  })
})
