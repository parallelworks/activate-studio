import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { openUpdates } from '../src/api'
import { ServerSection, addressOn } from '../src/components/ServerSection'
import { GENERAL_TABS, SettingsView, settingsTarget } from '../src/views/SettingsView'
import { VoicePreview } from '../src/components/VoicePreview'
import { reloadAppConfig, useAppConfig } from '../src/config'

function Config() { useAppConfig(); return null }

// A switch forwards its press to its hidden input as a PointerEvent, which
// jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const EFFECTIVE = {
  appName: 'Studio', kbLabel: 'Notes', theme: 'light', accent: 'navy', surface: 'neutral', iconUrl: '', iconUrlDark: '',
  sweepIntervalSec: 300, searchEngine: 'parallel', historyIntervalSec: 86400, suggestedPrompts: ['What is in my folder?'],
  visionModel: '', disabledTools: [], customTools: [], ragDefaultModel: '', ragTopK: 6, 
  ragAdvertiseRagModel: false, ragAdvertiseAgentModel: true, mcpEnabled: true, mcpServers: [], delegationEnabled: true,
  delegationMaxAgents: 6, maxToolRounds: 50, delegationMaxDepth: 1, agentExecution: 'runner', voicePreview: false, voiceService: '', ursaPreview: false, ursaDashboard: '',
  ragProxyEnabled: true, ragEndpointAutoStart: false, ragEndpointName: '', requirePersonalKey: false, chatSharedHistory: true,
  bannerText: '', bannerColor: '#24612e', bannerWhenEmbedded: false, kbMission: 'My own files.',
  sections: [], aiEnabled: true,
}

interface Server {
  setup: Record<string, unknown>
  puts: Record<string, unknown>[]
  posts: { url: string; body: unknown }[]
  portReply: Record<string, unknown>
  noCors: string[]
  problems: Record<string, string>
  /** The GUFI preview saved on, and /api/extdb's libraries. */
  extdb?: boolean
  /** /api/extdb's vectorsOn: false where the server sets EXTDB_VECTORS=0. */
  noVectors?: boolean
  /** The voice preview saved on with this service address. */
  voice?: string
  /** /api/voice/status's answer. */
  voiceStatus?: Record<string, unknown>
  /** The URSA preview saved on with this command. */
  ursa?: string
  /** /api/harness/ursa/check's answer. */
  ursaCheck?: Record<string, unknown>
  /** The header stored for a service's address. */
  token?: string
  /** How far the pw CLI's sign-in is. */
  login?: string
  /** /api/voice/local's answers: how it stands, and after each action. */
  local?: Record<string, unknown>
  actions?: Record<string, Record<string, unknown>>
  /** /api/platform/clusters. */
  clusters?: Record<string, unknown>[]
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function stub(over: Partial<Server> = {}): Server {
  const s: Server = {
    setup: { firstRun: false, standalone: true, canRestart: true, launcher: true, port: 4180, portNext: null, branding: { light: null, dark: null } },
    puts: [], posts: [], noCors: [], problems: {},
    portReply: { saved: true, restarting: true, port: 4190 },
    ...over,
  }
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    if (init?.mode === 'no-cors') { s.noCors.push(url); return new Response(null, { status: 200 }) }
    if (url === '/api/settings' && method === 'PUT') { s.puts.push(body); return reply({ effective: { ...EFFECTIVE, ...body } }) }
    if (url === '/api/extdb') return reply({ preview: !!s.extdb, gufiBin: '/opt/gufi/bin', issue: 'https://github.com/parallelworks/activate-studio/issues/1', vectorsOn: !s.noVectors, libraries: [
      { id: 'kb', label: 'Notes', kind: 'folder', index: '/data/index/gufi/kb', spread: '/data/index/extdb/spread', extTree: '/data/index/extdb/spread/ext', artifact: '/data/index/extdb/ext-text.db', format: 'ext', fsid: 'laptop:/', files: 5, shards: 3, writing: false, writtenAt: '2026-12-01T10:00:00Z', extOnly: true },
      { id: 'hpc', label: 'HPC', kind: 'folder', index: '/data/index/libraries/hpc/index/HPC', spread: '/data/index/libraries/hpc/spread', extTree: '/data/index/libraries/hpc/spread/ext', artifact: '/data/index/libraries/hpc/ext-text.db', format: 'ext', fsid: '//ada@nas/share', files: 0, shards: 0, writing: false, extOnly: true, kept: 7, error: "7 files keep their text in the index's own tables: GUFI's external databases cannot key them (the index log says why)" },
      { id: 'papers', label: 'Papers', kind: 'folder', index: '/data/index/libraries/papers/index', spread: '/data/index/libraries/papers/spread', extTree: '/data/index/libraries/papers/spread/ext', artifact: '/data/index/libraries/papers/ext-text.db', format: 'studio', writing: false },
      { id: 'cut', label: 'Cut', kind: 'folder', index: '/data/index/libraries/cut/index', spread: '/data/index/libraries/cut/spread', extTree: '/data/index/libraries/cut/spread/ext', artifact: '/data/index/libraries/cut/records-inode-text.db', format: 'studio', writing: false, stopped: 'Writing stopped partway. Press Write now to finish it.' },
      { id: 'elsewhere', label: 'Elsewhere', kind: 'folder', index: '/data/index/libraries/elsewhere/index', spread: '/data/index/libraries/elsewhere/spread', extTree: '/data/index/libraries/elsewhere/spread/ext', artifact: '/data/index/libraries/elsewhere/records-inode-text.db', format: 'studio', writing: false, running: 'process 4242 on other-host.example since 2026-12-24T05:00:00.000Z' },
      { id: 'cluster-runs', label: 'runs', kind: 'remote', host: 'cluster.example.org', index: '/home/ada/.activate-studio/indexes/runs-1a2b3c4d/runs', spread: '/home/ada/.activate-studio/indexes/runs-1a2b3c4d/.extdb/spread', extTree: '/home/ada/.activate-studio/indexes/runs-1a2b3c4d/.extdb/spread/ext', artifact: '/home/ada/.activate-studio/indexes/runs-1a2b3c4d/.extdb/ext-text.db', format: 'studio', writing: false, error: "gufi_query in /opt/gufi/bin cannot read GUFI's common external databases: unrecognized option" },
      { id: 'cluster-done', label: 'done', kind: 'remote', host: 'cluster.example.org', index: '/home/ada/i/done', spread: '/home/ada/i/.extdb/spread', extTree: '/home/ada/i/.extdb/spread/ext', artifact: '/home/ada/i/.extdb/ext-text.db', format: 'ext', fsid: 'cluster.example.org:/home', files: 3, shards: 2, writing: false },
      { id: 'cluster-models', label: 'models', kind: 'remote', host: 'cluster.example.org', index: '/home/ada/.activate-studio/indexes/models-5e6f7a8b/models', spread: '/home/ada/.activate-studio/indexes/models-5e6f7a8b/.extdb/spread', extTree: '/home/ada/.activate-studio/indexes/models-5e6f7a8b/.extdb/spread/ext', artifact: '/home/ada/.activate-studio/indexes/models-5e6f7a8b/.extdb/ext-text.db', format: 'studio', writing: false, building: true },
    ] })
    if (url.startsWith('/api/extdb/') && method === 'POST') { s.posts.push({ url, body }); return reply({ ok: true }) }
    if (url === '/api/harness/ursa/check') { s.posts.push({ url, body }); return reply(s.ursaCheck ?? { ok: true, detail: '/opt/ursa-dashboard' }) }
    if (url.startsWith('/api/service-credential')) {
      if (method === 'PUT') { s.puts.push(body); s.token = body.value ? 'X-Key' : '' }
      return reply({ stored: !!s.token, header: s.token ?? '' })
    }
    if (url === '/api/access') return reply({ single: true })
    if (url === '/api/access/cli/login') {
      if (method === 'POST') s.posts.push({ url, body })
      return reply({ login: { host: 'platform.example', state: s.login ?? 'waiting', url: 'https://platform.example/device', code: 'AB-CD', context: null, message: null } })
    }
    if (url === '/api/voice/status') return reply(s.voiceStatus ?? { service: s.voice, answers: true })
    if (url === '/api/platform/clusters' && s.clusters) return reply({ clusters: s.clusters })
    if (url.startsWith('/api/voice/local/')) {
      s.posts.push({ url, body })
      const next = s.actions?.[url.split('/').pop()!]
      if (next?.error) return reply(next, 409)
      if (next) s.local = next
      return reply(s.local)
    }
    if (url.startsWith('/api/voice/local') && s.local) return reply(s.local)
    if (url === '/api/settings') return reply({ effective: { ...EFFECTIVE, extdbPreview: !!s.extdb, voicePreview: !!s.voice, voiceService: s.voice ?? '', ursaPreview: s.ursa !== undefined, ursaDashboard: s.ursa ?? '' }, deploymentCredential: false, gufiLogFile: { path: '/data/logs/gufi-commands.log', bytes: 2048 }, iconProblems: s.problems })
    if (url.startsWith('/api/setup/status')) return reply(s.setup)
    if (url === '/api/setup/port') { s.posts.push({ url, body }); return reply(s.portReply) }
    if (url === '/api/me/model-key') return reply({ authEnabled: false, single: true, verified: true, mode: 'none' })
    if (url === '/api/config') return reply({ appName: 'Studio', user: { id: 'u', username: 'u' } })
    if (url === '/api/updates') return reply({ error: 'not here' }, 404)
    return reply({})
  }))
  return s
}

const tabNamed = (name: string) => screen.getByRole('tab', { name })
const at = (hash: string) => history.replaceState(null, '', `${location.pathname}${hash}`)

beforeEach(() => { localStorage.clear() })
afterEach(() => { vi.unstubAllGlobals(); at('') })

describe('Settings, General tabs', () => {
  it('maps an address to its section and tab, old ones included', () => {
    expect(settingsTarget('general')).toEqual({ section: 'general', tab: 'appearance' })
    expect(settingsTarget(undefined)).toEqual({ section: 'general', tab: 'appearance' })
    expect(settingsTarget('updates')).toEqual({ section: 'general', tab: 'updates' })
    expect(settingsTarget('server')).toEqual({ section: 'general', tab: 'server' })
    expect(settingsTarget('access')).toEqual({ section: 'access', tab: 'appearance' })
    // Branding joined Appearance; its address opens it at the Branding group.
    expect(settingsTarget('branding')).toEqual({ section: 'general', tab: 'appearance', anchor: 'branding' })
    // Libraries and the old Indexing tab moved to the Indexing section.
    expect(settingsTarget('libraries')).toEqual({ section: 'indexing', tab: 'libraries' })
    expect(settingsTarget('indexing')).toEqual({ section: 'indexing', tab: 'libraries' })
    expect(settingsTarget('nonsense')).toEqual({ section: 'general', tab: 'appearance' })
    // No tab shares an id with a section.
    for (const t of GENERAL_TABS) expect(settingsTarget(t.value).section).toBe('general')
  })

  it('opens #view=settings:general on Appearance, keeps every setting a tab away, and gives each tab its address', async () => {
    stub()
    at('#view=settings:general')
    render(<SettingsView />)
    expect(await screen.findByRole('heading', { level: 1, name: 'General' })).toBeInTheDocument()
    expect(tabNamed('Appearance')).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('button', { name: 'Run setup again' })).toBeInTheDocument()
    // Without updates (a server that has none), no Updates tab.
    await waitFor(() => expect(screen.queryByRole('tab', { name: 'Updates' })).toBeNull())

    // Appearance last, since a click on the tab already open changes nothing.
    const where: Record<string, (string | RegExp)[]> = {
      Sidebar: ['Library', 'Search', 'Query'],
      'AI features': ['Assistant, Agents, and other features that call a model', 'Mission and context', 'Suggested questions (one per line)', 'Vision model for image captioning'],
      Server: ['Port'],
      Appearance: ['Theme', 'Text size', 'Surface tone', 'Accent color', 'Branding', 'Product name', 'Icon', 'Classification banner (empty for none)'],
    }
    for (const [tab, labels] of Object.entries(where)) {
      fireEvent.click(tabNamed(tab))
      const id = GENERAL_TABS.find(t => t.label === tab)!.value
      expect(location.hash).toBe(`#view=settings:${id}`)
      const panel = screen.getByRole('tabpanel')
      for (const l of labels) {
        await waitFor(() => expect(within(panel).getAllByText(l).length).toBeGreaterThan(0), { timeout: 2000 })
      }
    }
    // Indexing is a section of its own now, not a tab here.
    expect(screen.queryByRole('tab', { name: 'Indexing' })).toBeNull()
    // No Branding tab: it is a group of Appearance.
    expect(screen.queryByRole('tab', { name: 'Branding' })).toBeNull()
    // A tab's own address opens it.
    at('#view=settings:sidebar')
    act(() => { window.dispatchEvent(new CustomEvent('ade-view-section', { detail: { view: 'settings', section: 'sidebar' } })) })
    expect(tabNamed('Sidebar')).toHaveAttribute('aria-selected', 'true')
  })

  it('#view=settings:setup, the address the macOS menu uses, opens setup over General where setup runs', async () => {
    stub()
    const opened = vi.fn()
    window.addEventListener('ade:setup-open', opened)
    try {
      at('#view=settings:setup')
      const { unmount } = render(<SettingsView />)
      await waitFor(() => expect(opened).toHaveBeenCalledTimes(1))
      expect(location.hash).toBe('#view=settings:general')
      expect(tabNamed('Appearance')).toHaveAttribute('aria-selected', 'true')
      // Asked again while Settings is open.
      act(() => { window.dispatchEvent(new CustomEvent('ade-view-section', { detail: { view: 'settings', section: 'setup' } })) })
      await waitFor(() => expect(opened).toHaveBeenCalledTimes(2))
      // Run setup again sits beside the General heading, on every tab.
      fireEvent.click(screen.getByRole('button', { name: 'Run setup again' }))
      expect(opened).toHaveBeenCalledTimes(3)
      unmount()

      // Where users sign in there is no setup to open.
      stub({ setup: { firstRun: false, standalone: false, canRestart: false } })
      at('#view=settings:setup')
      render(<SettingsView />)
      await waitFor(() => expect(location.hash).toBe('#view=settings:general'))
      expect(opened).toHaveBeenCalledTimes(3)
      expect(screen.queryByRole('button', { name: 'Run setup again' })).toBeNull()
    } finally { window.removeEventListener('ade:setup-open', opened) }
  })

  it('the update notice and the footer open the Updates tab', async () => {
    stub()
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url === '/api/updates') {
        return reply({ mode: 'app', current: { version: 'v1.140', builtAt: null }, policy: { check: true, install: 'manual', channel: 'stable' },
          latest: null, available: false, canInstall: true, reason: null, state: 'idle', progress: null, error: null, checkedAt: null, previous: null })
      }
      if (url === '/api/settings') return reply({ effective: EFFECTIVE })
      if (url.startsWith('/api/setup/status')) return reply({ standalone: true, launcher: true, port: 4180 })
      return reply({})
    }))
    at('#view=settings:server')
    render(<SettingsView />)
    expect(await screen.findByRole('tab', { name: 'Server' })).toHaveAttribute('aria-selected', 'true')
    openUpdates()
    expect(location.hash).toBe('#view=settings:updates')
    // The app routes the address to the page, as App's hash handler does.
    act(() => { window.dispatchEvent(new CustomEvent('ade-view-section', { detail: { view: 'settings', section: 'updates' } })) })
    expect(await screen.findByRole('tab', { name: 'Updates' })).toHaveAttribute('aria-selected', 'true')
  })

  it('Appearance saves as it changes: the theme for this window and as the default, the accent and surface', async () => {
    const s = stub()
    at('#view=settings:appearance')
    render(<SettingsView />)
    fireEvent.click(await screen.findByRole('button', { name: 'Dark' }))
    await waitFor(() => expect(s.puts).toContainEqual({ theme: 'dark' }))
    expect(localStorage.getItem('ade-theme')).toBe('dark')
    fireEvent.click(screen.getByRole('button', { name: 'Teal' }))
    await waitFor(() => expect(s.puts).toContainEqual({ accent: 'teal' }))
  })

  it('Appearance has the text size of this browser: it applies at once and is not sent to the server', async () => {
    const s = stub()
    at('#view=settings:appearance')
    render(<SettingsView />)
    const size = within(await screen.findByRole('group', { name: 'Text size' }))
    expect(size.getAllByRole('button').map(b => b.textContent)).toEqual(['Small', 'Standard', 'Large', 'Larger'])
    expect(size.getByRole('button', { name: 'Standard' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(size.getByRole('button', { name: 'Large' }))
    expect(document.documentElement.dataset.textSize).toBe('large')
    expect(localStorage.getItem('ade-text-size')).toBe('large')
    expect(size.getByRole('button', { name: 'Large' })).toHaveAttribute('aria-pressed', 'true')
    expect(s.puts).toEqual([])
    fireEvent.click(size.getByRole('button', { name: 'Standard' }))
    expect(document.documentElement.dataset.textSize).toBe('standard')
    expect(localStorage.getItem('ade-text-size')).toBeNull()
  })

  it('says beside the brand icon when the server cannot show the configured one, and again once it is changed', async () => {
    const s = stub({ problems: { light: 'there is no file at that path on the server' } })
    s.setup = { ...s.setup, standalone: false }
    at('#view=settings:appearance')
    render(<SettingsView />)
    const warning = await screen.findByText('The brand icon cannot be shown: there is no file at that path on the server. The Studio mark is shown instead.')
    // Beside the icon settings, in Branding.
    const field = screen.getByLabelText('Brand icon (URL, or a path on the server)')
    expect(field.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    s.problems = {}
    fireEvent.change(field, { target: { value: '/data/branding/logo.png' } })
    fireEvent.blur(field)
    await waitFor(() => expect(s.puts).toContainEqual({ iconUrl: '/data/branding/logo.png' }))
    await waitFor(() => expect(screen.queryByText(/cannot be shown/)).toBeNull())
  })

  it('names each icon that cannot be shown, and says nothing when all can', async () => {
    const s = stub({ problems: { dark: 'its server answered 404', favicon: 'it is not an image' } })
    at('#view=settings:appearance')
    render(<SettingsView />)
    expect(await screen.findByText('The dark mode icon cannot be shown: its server answered 404. The Studio mark is shown instead.')).toBeTruthy()
    expect(screen.getByText('The tab icon (APP_FAVICON) cannot be shown: it is not an image. The Studio mark is shown instead.')).toBeTruthy()
    cleanup()
    s.problems = {}
    render(<SettingsView />)
    await screen.findByText('Product name')
    expect(screen.queryByText(/cannot be shown/)).toBeNull()
  })

  it('Feature previews: voice off, and the GUFI switch says what it does, with its links', async () => {
    const s = stub()
    at('#view=settings:previews')
    render(<SettingsView />)
    const sw = await screen.findByRole('switch', { name: 'GUFI common external database schema' })
    expect(sw).toHaveAttribute('aria-checked', 'false')
    expect(screen.getByRole('switch', { name: 'Voice conversations' })).toHaveAttribute('aria-checked', 'false')
    expect(screen.queryByLabelText('Voice service address')).toBeNull()
    expect(screen.getByRole('switch', { name: 'URSA in chat' })).toHaveAttribute('aria-checked', 'false')
    expect(screen.queryByLabelText('URSA command or dashboard address')).toBeNull()
    expect(screen.queryByText(/Kyutai|Unmute/)).toBeNull()
    const box = screen.getByTestId('extdb-preview')
    expect(box.textContent).toContain('--external-copy ext')
    expect(box.textContent).toContain('those already converted stay in the new format and stay searchable')
    expect(box.textContent).toContain("Once converted, a library keeps its text and vectors in GUFI's format alone: the Studio's own copies in its index are dropped, and each later update writes only the folders it changed.")
    expect(box.textContent).toContain('Vectors for search by meaning are written with the text, so Write now on a large bucket library takes a while.')
    expect(box.textContent).not.toContain('EXTDB_VECTORS')
    expect(within(box).getByRole('link', { name: /How it works and its risks/ })).toHaveAttribute('href', 'https://github.com/parallelworks/activate-studio/blob/main/docs/EXTDB-PREVIEW.md')
    expect(within(box).getByRole('link', { name: /The preview's issue/ })).toHaveAttribute('href', 'https://github.com/parallelworks/activate-studio/issues/1048')
    // Off as saved: no library list.
    expect(screen.queryByText('Write now')).toBeNull()
    fireEvent.click(sw)
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(s.puts.at(-1)).toMatchObject({ extdbPreview: true }))
  })

  it('switches URSA on, saves where it is, and says what it does on this computer', async () => {
    at('#view=settings:previews')
    const s = stub()
    render(<SettingsView />)
    fireEvent.click(await screen.findByRole('switch', { name: 'URSA in chat' }))
    const box = screen.getByTestId('ursa-preview')
    expect(box.textContent).toContain('It writes files and runs commands on this computer without asking first.')
    expect(box.textContent).toContain("pip install 'ursa-ai[dashboard]'")
    expect(within(box).getByRole('link', { name: /URSA/ })).toHaveAttribute('href', 'https://pypi.org/project/ursa-ai/')
    // Not saved yet, so there is nothing to check.
    expect(within(box).queryByRole('button', { name: 'Check' })).toBeNull()
    fireEvent.change(screen.getByLabelText('URSA command or dashboard address'), { target: { value: '/opt/ursa/bin/ursa-dashboard' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(s.puts.at(-1)).toMatchObject({ ursaPreview: true, ursaDashboard: '/opt/ursa/bin/ursa-dashboard' }))
  })

  it('checks that URSA starts, and says why when it does not', async () => {
    at('#view=settings:previews')
    const s = stub({ ursa: '' })
    render(<SettingsView />)
    const check = await screen.findByRole('button', { name: 'Check' })
    fireEvent.click(check)
    expect(await screen.findByText('URSA answers')).toBeInTheDocument()
    expect(s.posts.at(-1)?.url).toBe('/api/harness/ursa/check')
    s.ursaCheck = { ok: false, detail: 'URSA is not installed here.' }
    fireEvent.click(check)
    expect(await screen.findByText('URSA is not installed here.')).toBeInTheDocument()
  })

  it('Feature previews, voice: the switch shows the address, both are saved, and a saved service is checked', async () => {
    const s = stub()
    at('#view=settings:previews')
    render(<SettingsView />)
    const sw = await screen.findByRole('switch', { name: 'Voice conversations' })
    const box = screen.getByTestId('voice-preview')
    expect(box.textContent).toContain("Adds a Voice button to the chat's composer, beside send")
    expect(box.textContent).toContain('port 8770')
    expect(within(box).getByRole('link', { name: /Speakrail/ })).toHaveAttribute('href', 'https://github.com/speakrail/speakrail')
    expect(screen.queryByTestId('voice-signin')).toBeNull()
    fireEvent.click(sw)
    fireEvent.change(screen.getByLabelText('Voice service address'), { target: { value: 'http://127.0.0.1:8770' } })
    // Not saved yet: nothing to check.
    expect(within(box).queryByRole('button', { name: 'Check' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(s.puts.at(-1)).toMatchObject({ voicePreview: true, voiceService: 'http://127.0.0.1:8770' }))
    cleanup()

    s.voice = 'http://127.0.0.1:8770'
    render(<SettingsView />)
    expect(await screen.findByText('The voice service answers.')).toBeInTheDocument()
    // Nothing is stored for a service on this computer.
    expect(screen.queryByTestId('service-token')).toBeNull()
    cleanup()
    s.voiceStatus = { service: s.voice, answers: false, detail: 'Nothing answers at 127.0.0.1:8770. Start the voice service, or check the address.' }
    render(<SettingsView />)
    expect(await screen.findByText(/Nothing answers at 127.0.0.1:8770/)).toBeInTheDocument()
    expect(screen.queryByTestId('connect-activate')).toBeNull()
  })

  it('Feature previews, voice at an ACTIVATE endpoint: without a sign-in, it is made in place and the service checked again', async () => {
    const s = stub()
    s.voice = 'https://voice.sessions.example'
    s.voiceStatus = { service: s.voice, answers: false, detail: 'voice.sessions.example is an ACTIVATE endpoint. Connect ACTIVATE to use it.', needs: 'activate', platform: 'platform.example' }
    at('#view=settings:previews')
    render(<SettingsView />)
    const connect = await screen.findByTestId('connect-activate')
    expect(within(connect).getByRole('link', { name: 'Settings, Accounts' })).toHaveAttribute('href', '#view=settings:accounts?open=activate')
    fireEvent.click(await within(connect).findByRole('button', { name: 'Connect ACTIVATE' }))
    await waitFor(() => expect(s.posts.at(-1)).toEqual({ url: '/api/access/cli/login', body: { host: 'platform.example' } }))
    expect(await within(connect).findByText('AB-CD')).toBeInTheDocument()
    s.voiceStatus = { service: s.voice, answers: true, detail: 'The voice service answers, and takes your ACTIVATE sign-in.' }
    s.login = 'done'
    expect(await screen.findByText('The voice service answers, and takes your ACTIVATE sign-in.', {}, { timeout: 4000 })).toBeInTheDocument()
    expect(screen.queryByTestId('connect-activate')).toBeNull()
  })

  it('Feature previews, voice at another https address: an access token is stored and forgotten, and never shown', async () => {
    const s = stub()
    s.voice = 'https://voice.example/live'
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('service-token')
    const field = within(box).getByLabelText('Access token')
    expect(field).toHaveAttribute('type', 'password')
    fireEvent.change(field, { target: { value: 'x-key: s3cret' } })
    fireEvent.click(within(box).getByRole('button', { name: 'Store' }))
    await waitFor(() => expect(s.puts.at(-1)).toEqual({ url: 'https://voice.example', value: 'x-key: s3cret' }))
    await waitFor(() => expect(field).toHaveAttribute('placeholder', 'Stored (X-Key)'))
    expect(field).toHaveValue('')
    fireEvent.click(within(box).getByRole('button', { name: 'Forget' }))
    await waitFor(() => expect(s.puts.at(-1)).toEqual({ url: 'https://voice.example', value: '' }))
    await waitFor(() => expect(field).toHaveAttribute('placeholder', 'None'))
  })

  const FITS = { state: 'none', on: false, fit: { computer: 'NVIDIA RTX 4080, 16 GB', reasons: [], options: [
    { id: 'nvidia-e4b-16gb', label: 'Gemma 4 E4B (16 GB GPU)', download: 16.9e9, disk: 42.1e9, images: true },
    { id: 'nvidia-e4b-12gb', label: 'Gemma 4 E4B, smaller recognizer (12 GB GPU)', download: 14.9e9, disk: 40.1e9, images: true },
  ] } }
  const HERE = { setup: 'nvidia-e4b-16gb', label: 'Gemma 4 E4B (16 GB GPU)' }

  it('Feature previews, voice: one button sets voice up on this computer and turns it on', async () => {
    const s = stub({ local: FITS, actions: {
      setup: { state: 'installing', on: false, installed: HERE, job: { label: 'Downloading the models', done: 4e9, total: 16.9e9, started: '2026-12-09T10:00:00Z' } },
    } })
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('voice-local')
    expect(box.textContent).toContain('This computer can run the voice service itself (NVIDIA RTX 4080, 16 GB)')
    expect(box.textContent).toContain('takes 42 GB of disk')
    expect(screen.getByTestId('voice-licenses').textContent).toContain('prohibit impersonating people')
    expect(screen.getByTestId('voice-licenses').textContent).toContain('NVIDIA CUDA')
    expect(screen.getByTestId('voice-preview').textContent).not.toContain('8770')
    fireEvent.click(within(box).getByRole('button', { name: 'Set up voice' }))
    expect(await within(box).findByText('Downloading the models')).toBeInTheDocument()
    expect(s.posts.at(-1)).toEqual({ url: '/api/voice/local/setup', body: { setup: 'nvidia-e4b-16gb' } })
    expect(box.textContent).toContain('4.0 GB of 17 GB')
    // Its end turns the switch on without a save, and the address is this computer.
    s.local = { state: 'ready', on: true, installed: HERE }
    expect(await within(box).findByText('Voice runs on this computer', undefined, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Voice conversations' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByLabelText('Voice service address')).toHaveAttribute('placeholder', 'This computer')
    expect(s.puts).toEqual([])
  })

  it('Feature previews, voice: a setup that stopped says why and goes on, and what is set up stops, updates and goes', async () => {
    const s = stub({ voice: 'http://127.0.0.1:8770', local: { state: 'unfinished', on: false, installed: HERE, detail: 'Speakrail could not be fetched from GitHub' }, actions: {
      setup: { error: 'Another Speakrail already runs on this computer' },
      stop: { state: 'stopped', on: true, installed: { ...HERE, update: true } },
      remove: { ...FITS },
    } })
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('voice-local')
    expect(await within(box).findByText('Speakrail could not be fetched from GitHub')).toBeInTheDocument()
    fireEvent.click(within(box).getByRole('button', { name: 'Try again' }))
    expect(await within(box).findByText('Another Speakrail already runs on this computer')).toBeInTheDocument()
    cleanup()

    s.local = { state: 'ready', on: true, installed: HERE }
    render(<SettingsView />)
    const run = await screen.findByTestId('voice-local')
    expect(within(run).queryByRole('button', { name: 'Update' })).toBeNull()
    // It is this computer's, so there is no address to show or check.
    expect(screen.getByLabelText('Voice service address')).toHaveValue('')
    expect(screen.queryByRole('button', { name: 'Check' })).toBeNull()
    fireEvent.click(within(run).getByRole('button', { name: 'Stop' }))
    expect(await within(run).findByText(/starts when you press Voice/)).toBeInTheDocument()
    expect(within(run).getByRole('button', { name: 'Update' })).toBeInTheDocument()
    fireEvent.click(within(run).getByRole('button', { name: 'Remove' }))
    expect(s.posts.map(p => p.url)).not.toContain('/api/voice/local/remove')
    fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(s.posts.map(p => p.url)).toContain('/api/voice/local/remove'))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Voice conversations', hidden: true })).toHaveAttribute('aria-checked', 'false'))
    expect(within(screen.getByTestId('voice-local')).getByRole('button', { name: 'Set up voice', hidden: true })).toBeInTheDocument()
  })

  it('Feature previews, voice: says why this computer cannot run it and keeps the address', async () => {
    const s = stub({ local: { state: 'none', on: false, fit: { computer: 'NVIDIA GTX 1070, 8 GB', options: [], reasons: ['Voice needs a GPU with 12 GB of memory, and the NVIDIA GTX 1070 has 8 GB.'] } } })
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('voice-local')
    expect(box.textContent).toContain('the NVIDIA GTX 1070 has 8 GB')
    expect(within(box).queryByRole('button', { name: 'Set up voice' })).toBeNull()
    expect(within(box).getByRole('button', { name: 'Check again' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('switch', { name: 'Voice conversations' }))
    expect(screen.getByLabelText('Voice service address')).toHaveAttribute('placeholder', 'http://127.0.0.1:8770')
    cleanup()

    // Nor is it offered where a service answers at the address already, or
    // where ACTIVATE started the Studio.
    s.local = FITS
    s.voice = 'http://127.0.0.1:8770'
    render(<SettingsView />)
    expect(await screen.findByText('The voice service answers.')).toBeInTheDocument()
    expect(screen.queryByTestId('voice-local')).toBeNull()
    cleanup()
    s.voice = undefined
    s.local = { state: 'none', on: false, elsewhere: 'On a Studio started from ACTIVATE, the speakrail workflow runs the voice service.' }
    render(<SettingsView />)
    await screen.findByRole('switch', { name: 'Voice conversations' })
    expect(screen.queryByTestId('voice-local')).toBeNull()
    expect(screen.getByTestId('voice-preview').textContent).toContain('speakrail workflow')
  })

  it('Feature previews, voice: on a Studio ACTIVATE started, one button runs the speakrail workflow on its host', async () => {
    const hosted = { hosted: true, on: false }
    const s = stub({ local: { ...FITS, ...hosted, resource: 'pw://ann/gpu' }, actions: {
      setup: { ...FITS, ...hosted, resource: 'pw://ann/gpu', trust: 'It asks for access to your account variables (*).' },
      stop: { ...hosted, on: true, state: 'stopped', run: 'calm-otter', installed: HERE },
    } })
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('voice-local')
    expect(box.textContent).toContain("This Studio's host can run the voice service (NVIDIA RTX 4080, 16 GB)")
    expect(box.textContent).not.toContain('This computer')
    fireEvent.click(within(box).getByRole('button', { name: 'Set up voice' }))
    const ask = await screen.findByRole('dialog')
    expect(ask.textContent).toContain('account variables (*)')
    expect(s.posts.at(-1)).toEqual({ url: '/api/voice/local/setup', body: { setup: 'nvidia-e4b-16gb', resource: 'pw://ann/gpu' } })
    s.actions!.setup = { ...hosted, on: true, state: 'starting', run: 'calm-otter', installed: HERE, detail: 'The speakrail workflow is starting it (run calm-otter). It can take half an hour.' }
    fireEvent.click(within(ask).getByRole('button', { name: 'Approve and start' }))
    await waitFor(() => expect(s.posts.at(-1)!.body).toEqual({ setup: 'nvidia-e4b-16gb', resource: 'pw://ann/gpu', trust: true }))
    expect(await within(box).findByText(/run calm-otter/)).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Voice conversations', hidden: true })).toHaveAttribute('aria-checked', 'true'))
    s.local = { ...hosted, on: true, state: 'ready', run: 'calm-otter', installed: HERE }
    expect(await within(box).findByText("The voice service runs on this Studio's host", undefined, { timeout: 3000 })).toBeInTheDocument()
    fireEvent.click(within(box).getByRole('button', { name: 'Stop', hidden: true }))
    expect(await within(box).findByText('The voice service is stopped')).toBeInTheDocument()
    expect(within(box).getByRole('button', { name: 'Start', hidden: true })).toBeInTheDocument()
  })

  it('Feature previews, voice: offered to the administrator of a hosted Studio people sign in to', async () => {
    stub({ local: { ...FITS, hosted: true, resource: 'pw://ann/gpu' } })
    render(<VoicePreview checked={false} service="" saved="" signIn onChange={() => {}} onService={() => {}} onLocal={() => {}} />)
    expect(await screen.findByRole('button', { name: 'Set up voice' })).toBeEnabled()
    expect(screen.getByTestId('voice-signin')).toBeInTheDocument()
  })

  it('Feature previews, voice: a hosted Studio that does not know its host asks which it is', async () => {
    const s = stub({ local: { ...FITS, hosted: true }, clusters: [
      { value: 'pw://ann/gpu', label: 'GPU box', status: 'active' }, { value: 'shared', label: 'Shared', status: 'active' }, { value: 'pw://ann/old', label: 'Old', status: 'off' },
    ] })
    at('#view=settings:previews')
    render(<SettingsView />)
    const box = await screen.findByTestId('voice-local')
    const pick = await within(box).findByRole('combobox', { name: "This Studio's host" })
    expect(within(box).getByRole('button', { name: 'Set up voice' })).toBeDisabled()
    fireEvent.click(pick)
    expect((await screen.findAllByRole('option')).map(o => o.textContent)).toEqual(['GPU box', 'Shared'])
    expect(s.posts).toEqual([])
  })

  it('Feature previews, GUFI on: each library with its paths, copy buttons, format, and Write now', async () => {
    const s = stub({ extdb: true })
    at('#view=settings:previews')
    render(<SettingsView />)
    const kb = await screen.findByTestId('extdb-kb')
    expect(within(kb).getByText('/data/index/gufi/kb')).toBeInTheDocument()
    expect(within(kb).getByText('/data/index/extdb/spread/ext')).toBeInTheDocument()
    expect(within(kb).getByText('GUFI format')).toBeInTheDocument()
    expect(within(kb).getByRole('button', { name: 'Copy GUFI index path' })).toBeInTheDocument()
    expect(within(kb).getByRole('button', { name: 'Copy ext spread tree path' })).toBeInTheDocument()
    expect(kb.textContent).toContain("5 files in 3 shards, and no copy in its index's own tables")
    // Text GUFI's format cannot key stays in the index's own tables, and the card says how much.
    const hpc = screen.getByTestId('extdb-hpc')
    expect(hpc.textContent).toContain("0 files in 0 shards; 7 files keep their text in its index's own tables")
    expect(hpc.textContent).not.toContain('no copy')
    const papers = screen.getByTestId('extdb-papers')
    expect(within(papers).getByText("Studio's own format")).toBeInTheDocument()
    fireEvent.click(within(papers).getByRole('button', { name: 'Write now' }))
    await waitFor(() => expect(s.posts.map(p => p.url)).toContain('/api/extdb/papers/write'))
    expect(screen.queryByTestId('extdb-no-vectors')).toBeNull()
  })

  it('Feature previews, GUFI on: a write stopped partway says so, and Write now finishes it', async () => {
    const s = stub({ extdb: true })
    at('#view=settings:previews')
    render(<SettingsView />)
    const cut = await screen.findByTestId('extdb-cut')
    expect(cut.textContent).toContain('Writing stopped partway. Press Write now to finish it.')
    fireEvent.click(within(cut).getByRole('button', { name: 'Write now' }))
    await waitFor(() => expect(s.posts.map(p => p.url)).toContain('/api/extdb/cut/write'))
    expect(s.posts.find(p => p.url === '/api/extdb/cut/write')?.body).toBeUndefined()
  })

  it('Feature previews, GUFI on: a write that may still run elsewhere offers no Write now, and Write anyway only after a confirm', async () => {
    const s = stub({ extdb: true })
    at('#view=settings:previews')
    render(<SettingsView />)
    const row = await screen.findByTestId('extdb-elsewhere')
    expect(row.textContent).toContain('Writing may still be running: process 4242 on other-host.example since 2026-12-24T05:00:00.000Z.')
    expect(within(row).queryByRole('button', { name: 'Write now' })).toBeNull()
    fireEvent.click(within(row).getByRole('button', { name: 'Write anyway' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('process 4242 on other-host.example since 2026-12-24T05:00:00.000Z')
    expect(dialog).toHaveTextContent('Two writes at once can damage the index')
    expect(s.posts.map(p => p.url)).not.toContain('/api/extdb/elsewhere/write')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Write anyway' }))
    await waitFor(() => expect(s.posts.map(p => p.url)).toContain('/api/extdb/elsewhere/write'))
    expect(s.posts.find(p => p.url === '/api/extdb/elsewhere/write')?.body).toEqual({ anyway: true })
  })

  it('Feature previews, GUFI on where the server sets EXTDB_VECTORS=0: says the text is written alone', async () => {
    stub({ extdb: true, noVectors: true })
    at('#view=settings:previews')
    render(<SettingsView />)
    expect((await screen.findByTestId('extdb-no-vectors')).textContent).toBe('This server sets EXTDB_VECTORS=0, so libraries are written with their text alone.')
  })

  it('Feature previews, GUFI on: a library built on another system, with its host, and Write now there', async () => {
    const s = stub({ extdb: true })
    at('#view=settings:previews')
    render(<SettingsView />)
    const runs = await screen.findByTestId('extdb-cluster-runs')
    expect(within(runs).getByText('on cluster.example.org')).toBeInTheDocument()
    expect(within(runs).getByText('/home/ada/.activate-studio/indexes/runs-1a2b3c4d/runs')).toBeInTheDocument()
    expect(within(runs).getByText('/home/ada/.activate-studio/indexes/runs-1a2b3c4d/.extdb/spread/ext')).toBeInTheDocument()
    expect(within(runs).getByRole('button', { name: 'Copy GUFI index path' })).toBeInTheDocument()
    expect(within(runs).getByText("Studio's own format")).toBeInTheDocument()
    // Why its last try kept the Studio's format, in one line.
    expect(runs.textContent).toContain('cannot read GUFI\'s common external databases')
    fireEvent.click(within(runs).getByRole('button', { name: 'Write now' }))
    await waitFor(() => expect(s.posts.map(p => p.url)).toContain('/api/extdb/cluster-runs/write'))
    // One being built is written by its build: no Write now meanwhile.
    // One already in GUFI's format is written again by its next build.
    const models = screen.getByTestId('extdb-cluster-models')
    expect(within(models).getByText('Building…')).toBeInTheDocument()
    expect(within(models).getByRole('button', { name: 'Write now' })).toBeDisabled()
    expect(within(screen.getByTestId('extdb-cluster-done')).getByRole('button', { name: 'Write now' })).toBeDisabled()
  })
})

describe('Settings, agent mode where people sign in', () => {
  // The configuration is kept between tests: read again for each.
  async function open(hash: string, signIn: boolean) {
    const s = stub()
    const inner = globalThis.fetch
    vi.stubGlobal('fetch', vi.fn((input: string, init?: RequestInit) =>
      String(input) === '/api/config' ? Promise.resolve(reply({ appName: 'Studio', user: { id: 'u', username: 'u' }, signIn })) : inner(input, init)))
    render(<Config />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    at(hash)
    render(<SettingsView />)
    return s
  }
  afterEach(() => cleanup())

  it('says who may use URSA there', async () => {
    await open('#view=settings:previews', true)
    expect(await screen.findByTestId('ursa-signin')).toHaveTextContent('where people sign in only the person the Studio runs as (PW_USER, who launched it) can use it.')
    cleanup()
    await open('#view=settings:previews', false)
    await screen.findByTestId('ursa-preview')
    expect(screen.queryByTestId('ursa-signin')).toBeNull()
  })

  it('says everyone who signs in is offered voice there', async () => {
    await open('#view=settings:previews', true)
    expect(await screen.findByRole('switch', { name: 'Voice conversations' })).toBeInTheDocument()
    expect((await screen.findByTestId('voice-signin')).textContent).toContain('Everyone who signs in gets the Voice button')
  })

  it('says so beside the grounded model, which keeps studio-rag', async () => {
    await open('#view=settings:rag', true)
    expect((await screen.findByTestId('agent-mode-signin')).textContent).toContain('studio-agent and studio-voice are refused and not listed')
  })

  it('says studio-rag answers only people of this Studio, and offers no platform registration', async () => {
    await open('#view=settings:rag', true)
    expect((await screen.findByTestId('rag-people-only')).textContent).toContain('it answers only people of this Studio')
    expect(screen.getByText('Not registered on the platform')).toBeInTheDocument()
    expect(screen.getByText(/so it would answer no one/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Register now' })).toBeNull()
    expect(screen.queryByText('Register on the platform automatically at startup')).toBeNull()
  })

  it('says nothing of it on a Studio of one', async () => {
    await open('#view=settings:previews', false)
    expect(await screen.findByRole('switch', { name: 'GUFI common external database schema' })).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Voice conversations' })).toBeInTheDocument()
    expect(screen.queryByTestId('voice-signin')).toBeNull()
    cleanup()
    await open('#view=settings:rag', false)
    expect((await screen.findAllByText(/^Grounded model/)).length).toBeGreaterThan(0)
    expect(screen.getByText(/The right choice inside tool-calling harnesses/)).toBeInTheDocument()
    expect(screen.queryByTestId('agent-mode-signin')).toBeNull()
    expect(screen.queryByTestId('rag-people-only')).toBeNull()
    expect(screen.queryByText(/so it would answer no one/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Register now' })).toBeInTheDocument()
    expect(screen.getByText('Register on the platform automatically at startup')).toBeInTheDocument()
  })
})

describe('Settings, General, Server', () => {
  it('saves a new port for the launcher, and the macOS window follows the Studio there', async () => {
    const s = stub()
    const asked: unknown[] = []
    vi.stubGlobal('webkit', { messageHandlers: { studioShell: { postMessage: async (m: unknown) => { asked.push(m); return true } } } })
    at('#view=settings:server')
    render(<ServerSection pollMs={5} navigate={() => { throw new Error('the window moves itself') }} />)
    expect(await screen.findByText(/now 4180/)).toBeInTheDocument()
    expect(screen.getByText(`${location.origin}/api/mcp`)).toBeInTheDocument()
    const box = screen.getByRole('textbox', { name: 'Port' })
    expect(screen.getByRole('button', { name: 'Save and restart' })).toBeDisabled()
    fireEvent.change(box, { target: { value: '4190' } })
    fireEvent.blur(box)
    fireEvent.click(screen.getByRole('button', { name: 'Save and restart' }))
    await waitFor(() => expect(asked).toEqual([{ action: 'studioMoved', port: 4190, hash: '#view=settings:server' }]))
    expect(s.posts).toEqual([{ url: '/api/setup/port', body: { port: 4190 } }])
    expect(screen.getByText('Restarting the Studio on port 4190…')).toBeInTheDocument()
  })

  it('in the macOS app, says how the app is uninstalled, from its menu or Terminal; elsewhere says nothing', async () => {
    stub({ setup: { firstRun: false, standalone: true, canRestart: true, launcher: true, port: 4180, portNext: null, macApp: '/Applications/ACTIVATE Studio.app' } })
    const { unmount } = render(<ServerSection pollMs={5} />)
    expect(await screen.findByText(/use Uninstall ACTIVATE Studio… in the app menu/)).toBeInTheDocument()
    expect(screen.getByText(/your documents are never removed/)).toBeInTheDocument()
    expect(screen.getByText('"/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --uninstall --purge')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Uninstall/ })).toBeNull()
    unmount()
    stub()
    render(<ServerSection pollMs={5} />)
    expect(await screen.findByText(/now 4180/)).toBeInTheDocument()
    expect(screen.queryByText(/Uninstall ACTIVATE Studio/)).toBeNull()
  })

  it('in a browser, moves to the new address once it answers', async () => {
    const s = stub()
    const went: string[] = []
    at('#view=settings:server')
    render(<ServerSection pollMs={5} navigate={u => went.push(u)} />)
    const box = await screen.findByRole('textbox', { name: 'Port' })
    fireEvent.change(box, { target: { value: '4190' } })
    fireEvent.blur(box)
    fireEvent.click(screen.getByRole('button', { name: 'Save and restart' }))
    await waitFor(() => expect(went).toEqual([`${addressOn(4190)}#view=settings:server`]))
    expect(s.noCors[0]).toBe(`${addressOn(4190)}api/version`)
    expect(addressOn(4190, { protocol: 'http:', hostname: '127.0.0.1' })).toBe('http://127.0.0.1:4190/')
  })

  it('says a saved port waits for the next start, and without a launcher names the variable', async () => {
    stub({ portReply: { saved: true, restarting: false, port: 4190, note: 'Saved. Restart the Studio to use this port.' } })
    const { unmount } = render(<ServerSection pollMs={5} />)
    const box = await screen.findByRole('textbox', { name: 'Port' })
    fireEvent.change(box, { target: { value: '4190' } })
    fireEvent.blur(box)
    fireEvent.click(screen.getByRole('button', { name: 'Save and restart' }))
    expect(await screen.findByText('Saved. Restart the Studio to use this port.')).toBeInTheDocument()
    expect(screen.getByText('Port 4190 is saved for the next start.')).toBeInTheDocument()
    unmount()

    stub({ setup: { standalone: true, launcher: false, port: 4080 } })
    render(<ServerSection />)
    expect(await screen.findByText(/It is the/)).toHaveTextContent('PORT environment variable, read when the Studio starts')
    expect(screen.queryByRole('textbox', { name: 'Port' })).toBeNull()
  })
})
