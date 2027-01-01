import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ADD_LIBRARY_HASH } from '../src/components/UploadMenu'
import { INDEXING_TABS, SettingsView, settingsSections, settingsTarget } from '../src/views/SettingsView'
import { IndexStorageSettings } from '../src/components/IndexingSection'
import { holdUnsaved } from '../src/unsaved'

// A switch or checkbox forwards its press to its hidden input as a
// PointerEvent, which jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

// The list of libraries has tests of its own (librariesPage); here it only
// has to be on the right tab, without its page heading.
vi.mock('../src/components/LibrariesSection', () => ({
  KINDS: {},
  LibrariesSection: ({ heading = true }: { heading?: boolean }) => (
    <p>The libraries list{heading ? ', with its heading' : ''}</p>
  ),
}))

const EFFECTIVE = {
  appName: 'Studio', kbLabel: 'Notes', theme: 'light', accent: 'navy', surface: 'neutral', iconUrl: '', iconUrlDark: '',
  sweepIntervalSec: 300, searchEngine: 'parallel', gufiLog: false, historyIntervalSec: 86400, suggestedPrompts: [],
  visionModel: '', disabledTools: [], customTools: [], ragDefaultModel: '', ragTopK: 6, 
  ragAdvertiseRagModel: false, ragAdvertiseAgentModel: true, mcpEnabled: true, mcpServers: [], delegationEnabled: true,
  delegationMaxAgents: 6, maxToolRounds: 50, delegationMaxDepth: 1, agentExecution: 'runner', voicePreview: false, voiceService: '',
  ragProxyEnabled: true, ragEndpointAutoStart: false, ragEndpointName: '', requirePersonalKey: false, chatSharedHistory: true,
  bannerText: '', bannerColor: '#24612e', bannerWhenEmbedded: false, kbMission: '',
  sections: [], aiEnabled: true,
}

const SETTINGS = { threads: null as number | null, depth: 'text', documents: true, pdfReader: 'auto', ocr: false, imageDescriptions: false, legacyOffice: false, meaning: 'off', meaningSpeed: 'standard' }
const INDEX_INFO = {
  settings: SETTINGS, defaults: SETTINGS, single: true, cpus: 8, threads: 8,
  readers: { extractors: [], formats: [{ formats: 'PDF', readers: ['pdftotext'], ok: true, note: '' }], missing: [], install: { platform: 'linux', brew: null, apt: true, items: [] } },
  ai: { enabled: true, visionModel: '' },
  location: { current: '/data/index', default: '/data/index', folder: '/home/u/Notes', canChange: true, saved: '' },
}

const GiB = 2 ** 30
const MiB = 2 ** 20
const MEMORY = {
  limit: { limit: 6 * GiB, of: '50%', source: 'deployment', locked: false, total: 12 * GiB },
  used: { studio: 900 * MiB, server: 300 * MiB, computerLow: false, pressure: 0, available: 8 * GiB, at: new Date().toISOString() },
  stops: [{ pid: 9, name: 'studio-server', class: 'indexing', rss: 700 * MiB, total: 6 * GiB, limit: 6 * GiB, computerLow: false, at: new Date().toISOString() }],
  governed: true,
  canChange: true,
  floor: 556 * MiB,
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function stub(info: typeof INDEX_INFO = INDEX_INFO, memory: typeof MEMORY = MEMORY, libraries: unknown[] = []) {
  const s = { puts: [] as Record<string, unknown>[], indexPuts: [] as unknown[], memoryPuts: [] as unknown[] }
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input).split('?')[0]
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    if (url === '/api/settings' && method === 'PUT') { s.puts.push(body); return reply({ effective: { ...EFFECTIVE, ...body } }) }
    if (url === '/api/settings') return reply({ effective: EFFECTIVE, deploymentCredential: false, gufiLogFile: { path: '/data/logs/gufi-commands.log', bytes: 2048 } })
    if (url === '/api/setup/status') return reply({ firstRun: false, standalone: true, canRestart: true, launcher: true, port: 4180 })
    if (url === '/api/me/model-key') return reply({ authEnabled: false, single: true, verified: true, mode: 'none' })
    if (url === '/api/index/settings' && method === 'PUT') { s.indexPuts.push(body); return reply({ settings: { ...SETTINGS, ...body }, threads: 8, readers: INDEX_INFO.readers }) }
    if (url === '/api/index/settings') return reply(info)
    if (url === '/api/config') return reply({ appName: 'Studio', kbLabel: 'My library', signIn: false, libraries })
    if (url === '/api/memory' && method === 'PUT') { s.memoryPuts.push(body); return reply({ ...memory, limit: { ...memory.limit, limit: body.limit === 'off' ? 0 : 2 * GiB, of: body.limit, source: 'app' } }) }
    if (url === '/api/memory') return reply(memory)
    if (url === '/api/index/status') return reply({ running: false, job: null, queued: [], last: null, lastBuild: null, runs: [], indexed: true, threads: 8 })
    return reply({})
  }))
  return s
}

const at = (hash: string) => history.replaceState(null, '', `${location.pathname}${hash}`)
const tabNamed = (name: string) => screen.getByRole('tab', { name })
const panel = () => screen.getByRole('tabpanel')
const saveButton = () => within(panel()).queryByRole('button', { name: 'Save settings' })

beforeEach(() => { localStorage.clear() })
afterEach(() => { vi.unstubAllGlobals(); at('') })

describe('Settings, Indexing', () => {
  it('sits under Studio after General, and Libraries is no longer a section of its own', () => {
    const rows = settingsSections({ authEnabled: false })
    expect(rows.slice(0, 2)).toEqual([
      { id: 'general', label: 'General', group: 'Studio' },
      { id: 'indexing', label: 'Indexing', group: 'Studio' },
    ])
    expect(rows.map(r => r.id)).not.toContain('libraries')
    expect(INDEXING_TABS.map(t => t.label)).toEqual(['Libraries', 'Sync and search', 'Building', 'Embedding model', 'Storage and logs'])
  })

  it('maps its tabs and the old addresses to the section', () => {
    expect(settingsTarget('libraries')).toEqual({ section: 'indexing', tab: 'libraries' })
    expect(settingsTarget('sync-search')).toEqual({ section: 'indexing', tab: 'sync-search' })
    expect(settingsTarget('building')).toEqual({ section: 'indexing', tab: 'building' })
    expect(settingsTarget('storage')).toEqual({ section: 'indexing', tab: 'storage' })
    // The section's own address opens its first tab, as the rail does.
    expect(settingsTarget('indexing')).toEqual({ section: 'indexing', tab: 'libraries' })
  })

  it('#view=settings:libraries opens the Libraries tab, without a second heading', async () => {
    stub()
    at('#view=settings:libraries')
    render(<SettingsView />)
    expect(await screen.findByRole('heading', { level: 1, name: 'Indexing' })).toBeInTheDocument()
    expect(tabNamed('Libraries')).toHaveAttribute('aria-selected', 'true')
    expect(within(panel()).getByText('The libraries list')).toBeInTheDocument()
    expect(saveButton()).toBeNull()
    // The rail shows Indexing as the section open.
    expect(screen.getByRole('button', { name: 'Indexing' })).toHaveClass('active')
    expect(screen.queryByRole('button', { name: 'Libraries' })).toBeNull()
  })

  it('the + Add menu\'s address opens the Libraries tab and keeps ?add=1 for its form', async () => {
    stub()
    at(ADD_LIBRARY_HASH)
    render(<SettingsView />)
    expect(await screen.findByRole('tab', { name: 'Libraries' })).toHaveAttribute('aria-selected', 'true')
    expect(location.hash).toBe('#view=settings:libraries?add=1')
  })

  it('#view=settings:indexing opens the section on its first tab, Libraries', async () => {
    stub()
    at('#view=settings:indexing')
    render(<SettingsView />)
    expect(await screen.findByRole('tab', { name: 'Libraries' })).toHaveAttribute('aria-selected', 'true')
  })

  it('#view=settings:sync-search opens Sync and search, which saves through Save settings', async () => {
    const s = stub()
    at('#view=settings:sync-search')
    render(<SettingsView />)
    expect(await screen.findByRole('tab', { name: 'Sync and search' })).toHaveAttribute('aria-selected', 'true')
    for (const l of ['Search across libraries', 'Background sync interval (seconds, 0 pauses)', 'Corpus history snapshot (seconds between points)']) {
      expect(within(panel()).getByText(l)).toBeInTheDocument()
    }
    const box = within(panel()).getByRole('textbox', { name: 'Background sync interval (seconds, 0 pauses)' })
    fireEvent.change(box, { target: { value: '600' } })
    fireEvent.blur(box)
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts.at(-1)?.sweepIntervalSec).toBe(600))
    expect(s.puts.at(-1)?.searchEngine).toBe('parallel')
  })

  // The number field gives null for text it can't read ("12,5" in English)
  // and keeps that text, marked invalid. Save settings saves nothing then
  // and says which field, never 0 (which pauses the sync), 12 (read before
  // the comma) or 125. An emptied box is still 0.
  it('a number field holding text it can\'t read keeps it, and Save waits for it', async () => {
    const s = stub()
    at('#view=settings:sync-search')
    render(<SettingsView />)
    await screen.findByRole('tab', { name: 'Sync and search' })
    const box = within(panel()).getByRole('textbox', { name: 'Background sync interval (seconds, 0 pauses)' })
    // Typed a key at a time, as a person does: "12" reads before the comma.
    for (const text of ['1', '12', '12,', '12,5']) fireEvent.change(box, { target: { value: text } })
    fireEvent.blur(box)
    expect(box).toHaveValue('12,5')
    expect(box).toHaveAttribute('aria-invalid', 'true')
    fireEvent.click(saveButton()!)
    expect(await within(panel()).findByText('Background sync interval is not a number as typed, so nothing was saved.')).toBeInTheDocument()
    expect(s.puts).toHaveLength(0)
    fireEvent.change(box, { target: { value: '600' } })
    fireEvent.blur(box)
    expect(box).not.toHaveAttribute('aria-invalid')
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts).toHaveLength(1))
    expect(s.puts[0].sweepIntervalSec).toBe(600)
    fireEvent.change(box, { target: { value: '' } })
    fireEvent.blur(box)
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts).toHaveLength(2))
    expect(s.puts[1].sweepIntervalSec).toBe(0)
  })

  // Another tab or section and back: what was typed is shown again, still
  // marked, as Save still refuses it. A "Saved." from before goes once a
  // box is red.
  it('text it can\'t read stays shown and marked over a tab or section change', async () => {
    const s = stub()
    at('#view=settings:sync-search')
    render(<SettingsView />)
    await screen.findByRole('tab', { name: 'Sync and search' })
    const box = () => within(panel()).getByRole('textbox', { name: 'Background sync interval (seconds, 0 pauses)' })
    fireEvent.change(box(), { target: { value: '600' } })
    fireEvent.blur(box())
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts).toHaveLength(1))
    expect(await within(panel()).findByText('Saved.')).toBeInTheDocument()
    for (const text of ['1', '12', '12,', '12,5']) fireEvent.change(box(), { target: { value: text } })
    fireEvent.blur(box())
    expect(within(panel()).queryByText('Saved.')).toBeNull()
    fireEvent.click(tabNamed('Building'))
    await screen.findByRole('heading', { level: 2, name: 'How the index is built' })
    fireEvent.click(tabNamed('Sync and search'))
    expect(box()).toHaveValue('12,5')
    expect(box()).toHaveAttribute('aria-invalid', 'true')
    fireEvent.click(screen.getByRole('button', { name: 'General' }))
    fireEvent.click(screen.getByRole('button', { name: 'Indexing' }))
    fireEvent.click(tabNamed('Sync and search'))
    expect(box()).toHaveValue('12,5')
    expect(box()).toHaveAttribute('aria-invalid', 'true')
    fireEvent.click(saveButton()!)
    expect(await within(panel()).findByText('Background sync interval is not a number as typed, so nothing was saved.')).toBeInTheDocument()
    expect(s.puts).toHaveLength(1)
    // Changed to a number there, it saves.
    fireEvent.change(box(), { target: { value: '900' } })
    fireEvent.blur(box())
    expect(box()).not.toHaveAttribute('aria-invalid')
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts).toHaveLength(2))
    expect(s.puts[1].sweepIntervalSec).toBe(900)
  })

  it('the rail opens the section on Libraries, and each tab has its own address', async () => {
    stub()
    at('#view=settings:general')
    render(<SettingsView />)
    fireEvent.click(await screen.findByRole('button', { name: 'Indexing' }))
    expect(location.hash).toBe('#view=settings:libraries')
    expect(tabNamed('Libraries')).toHaveAttribute('aria-selected', 'true')
    // Embedding model is a feature preview's tab, off here.
    expect(screen.queryByRole('tab', { name: 'Embedding model' })).toBeNull()
    for (const t of INDEXING_TABS.slice(1).filter(t => t.value !== 'embedding')) {
      fireEvent.click(tabNamed(t.label))
      expect(location.hash).toBe(`#view=settings:${t.value}`)
    }
    // As App routes an address while Settings is open.
    act(() => { window.dispatchEvent(new CustomEvent('ade-view-section', { detail: { view: 'settings', section: 'libraries' } })) })
    expect(tabNamed('Libraries')).toHaveAttribute('aria-selected', 'true')
  })

  it('Building holds how it is built, what is read and what this computer reads, saved as they change', async () => {
    const s = stub()
    at('#view=settings:building')
    render(<SettingsView />)
    // Each group is a card under its heading, once the settings are read.
    expect(await screen.findByRole('heading', { level: 2, name: 'What is read from files' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'How the index is built' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'What is read from files' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'What this computer can read' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 2, name: 'Where the index is kept' })).toBeNull()
    expect(saveButton()).toBeNull()
    fireEvent.click(screen.getByRole('switch', { name: /LibreOffice/ }))
    await waitFor(() => expect(s.indexPuts).toContainEqual({ legacyOffice: true }))
    expect(s.puts).toEqual([])
  })

  it('Building says when a file of what is indexed cannot be read, and that nothing is indexed until it can', async () => {
    const unread = '/data/index/indexing.json cannot be read (permission denied), so nothing is indexed until it can be read, and the Studio does not write over it. Make it readable by the Studio\'s account.'
    stub({ ...INDEX_INFO, unread } as typeof INDEX_INFO)
    at('#view=settings:building')
    render(<SettingsView />)
    expect(await screen.findByText(unread)).toBeInTheDocument()
  })

  it('Storage and logs holds where the index is kept and the GUFI command log, which Save settings saves', async () => {
    const s = stub()
    at('#view=settings:storage')
    render(<SettingsView />)
    expect(await screen.findByText('/data/index')).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'Where the index is kept' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'GUFI command log' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copy the index folder' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Choose another place…' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 2, name: 'How the index is built' })).toBeNull()
    const box = screen.getByRole('checkbox', { name: /Log GUFI commands/ })
    expect(screen.queryByText('/data/logs/gufi-commands.log')).toBeNull()
    fireEvent.click(box)
    expect(screen.getByText('/data/logs/gufi-commands.log')).toBeInTheDocument()
    expect(screen.getByText(/One JSON object per line in/)).toHaveTextContent('(2 KB), one previous file kept past 10 MB.')
    fireEvent.click(saveButton()!)
    await waitFor(() => expect(s.puts.at(-1)?.gufiLog).toBe(true))
  })

  it('a Studio for one person has no choice of who opens the index\'s folders, and asks nothing of it', async () => {
    stub()
    at('#view=settings:storage')
    render(<SettingsView />)
    expect(await screen.findByText('/data/index')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 2, name: "Who can open the index's folders" })).toBeNull()
    const asked = vi.mocked(fetch).mock.calls.map(([u]) => String(u).split('?')[0])
    expect(asked).not.toContain('/api/index/access')
  })

  it('Storage and logs says how to move the Studio off home on the cloud cluster it runs on', async () => {
    const work = { field: 'Work Directory', from: '/home/u/studio-work', to: '/shared/u/studio-work' }
    const kb = { field: 'Knowledge Base Directory', from: '/home/u/knowledge-base', to: '/shared/u/knowledge-base' }
    const on = (storage: string, moves: typeof work[]) =>
      stub({ ...INDEX_INFO, location: { ...INDEX_INFO.location, current: '/home/u/studio-work/data/index', cloudHome: { storage, moves } } as typeof INDEX_INFO.location })
    const note = async () => {
      const title = await screen.findByText('Under home on a cloud cluster')
      return title.closest<HTMLElement>('[role]') ?? panel()
    }
    at('#view=settings:storage')

    on('/shared/u', [work, kb])
    let shown = render(<SettingsView />)
    let box = await note()
    expect(box).toHaveTextContent(/settings, chats and libraries, and its knowledge base \(\/home\/u\/knowledge-base\), are under home on the cloud cluster it runs on\. Home there is on the cluster's own disks, and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed\.\s*To move all of it to \/shared\/u, on shared storage:/)
    expect(box).not.toHaveTextContent(/stopped and started/)
    const steps = within(box).getAllByRole('listitem')
    expect(steps).toHaveLength(3)
    expect(steps[0]).toHaveTextContent('Stop the Studio: run its workflow with Session Method set to Cleanup.')
    expect(steps[1]).toHaveTextContent('mkdir -p -m 700 /shared/u/studio-work && cp -a /home/u/studio-work/. /shared/u/studio-work/')
    expect(steps[1]).toHaveTextContent('cp -a /home/u/knowledge-base/. /shared/u/knowledge-base/')
    expect(steps[2]).toHaveTextContent('Launch the workflow with Work Directory set to /shared/u/studio-work and Knowledge Base Directory set to /shared/u/knowledge-base.')
    shown.unmount()

    on('/shared/u', [work])
    shown = render(<SettingsView />)
    box = await note()
    expect(box).toHaveTextContent(/settings, chats and libraries are under home.*To move them to \/shared\/u/)
    expect(box).not.toHaveTextContent(/knowledge base/i)
    shown.unmount()

    on('', [{ ...work, to: '' }])
    const { unmount } = render(<SettingsView />)
    box = await note()
    expect(box).toHaveTextContent('To keep them, mount shared storage on the cluster at /shared.')
    expect(within(box).queryAllByRole('listitem')).toHaveLength(0)
    unmount()
    stub()
    render(<SettingsView />)
    expect(await screen.findByText('/data/index')).toBeInTheDocument()
    expect(screen.queryByText('Under home on a cloud cluster')).toBeNull()
  })

  it('Building and Storage call the main library by its name, as every other page does (Q)', async () => {
    stub()
    at('#view=settings:building')
    const { unmount } = render(<SettingsView />)
    expect(await screen.findByText(/^Index of My library\. Each setting/)).toBeInTheDocument()
    await waitFor(() => expect(screen.getByText('Index depth of My library')).toBeInTheDocument())
    expect(screen.getByText(/How deep My library is indexed/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'More actions for the index of My library' })).toBeInTheDocument()
    expect(panel()).not.toHaveTextContent(/main folder/i)
    unmount()
    at('#view=settings:storage')
    render(<SettingsView />)
    expect(await screen.findByText('/data/index')).toBeInTheDocument()
    expect(screen.getByText('The index of My library and its caches, on this computer.')).toBeInTheDocument()
  })
})

describe('Settings, Indexing, Threads', () => {
  // Text the number field can't read stays in the box, marked invalid, and
  // its Save waits for it: never 12, read before the comma.
  it('keeps text it can\'t read, and Save waits for a number', async () => {
    // Saved as 8: null, the default, is not what was typed either.
    const s = stub({ ...INDEX_INFO, settings: { ...SETTINGS, threads: 8 } })
    at('#view=settings:building')
    render(<SettingsView />)
    const box = await screen.findByRole('textbox', { name: 'Threads' })
    const save = within(box.closest('.ix-inline') as HTMLElement).getByRole('button', { name: 'Save' })
    for (const text of ['1', '12', '12,', '12,5']) fireEvent.change(box, { target: { value: text } })
    fireEvent.blur(box)
    expect(box).toHaveValue('12,5')
    expect(box).toHaveAttribute('aria-invalid', 'true')
    expect(save).toBeDisabled()
    // The greyed Save says why, beside it.
    const row = box.closest('.ix-threads') as HTMLElement
    expect(within(row).getByText('Threads is not a number as typed.')).toBeInTheDocument()
    fireEvent.change(box, { target: { value: '4' } })
    fireEvent.blur(box)
    expect(save).not.toBeDisabled()
    expect(within(row).queryByText('Threads is not a number as typed.')).toBeNull()
    fireEvent.click(save)
    await waitFor(() => expect(s.indexPuts).toEqual([{ threads: 4 }]))
  }, 15000)
})

describe('Settings, Indexing, Memory limit', () => {
  it('shows the limit, where it came from and what the Studio holds, and saves a new one', async () => {
    const s = stub()
    at('#view=settings:building')
    render(<SettingsView />)
    await screen.findByText('Threads')
    const field = await screen.findByRole('textbox', { name: 'Memory limit' }, { timeout: 5000 })
    expect(screen.getByText(/Now: 6\.0 GiB \(50% of 12\.0 GiB\), from the deployment/)).toBeTruthy()
    expect(screen.getByText(/The Studio holds 900 MiB of it now/)).toBeTruthy()
    expect(screen.getByText(/Last stopped: studio-server \(indexing, 700 MiB\)/)).toBeTruthy()
    fireEvent.change(field, { target: { value: '2G' } })
    const save = screen.getByRole('button', { name: 'Save memory limit' })
    await act(async () => { fireEvent.click(save) })
    await waitFor(() => expect(s.memoryPuts).toEqual([{ limit: '2G' }]))
    expect(await screen.findByText(/Now: 2\.0 GiB, from this setting/)).toBeTruthy()
  }, 15000)

  it('asks before turning the limit off', async () => {
    const s = stub()
    at('#view=settings:building')
    render(<SettingsView />)
    await screen.findByText('Threads')
    const field = await screen.findByRole('textbox', { name: 'Memory limit' }, { timeout: 5000 })
    expect(screen.getByText(/at least 556 MiB/)).toBeTruthy()
    fireEvent.change(field, { target: { value: 'off' } })
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Save memory limit' })) })
    expect(await screen.findByText('Turn the memory limit off?')).toBeTruthy()
    expect(s.memoryPuts).toEqual([])
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Turn it off' })) })
    await waitFor(() => expect(s.memoryPuts).toEqual([{ limit: 'off' }]))
  }, 15000)

  it('is shown, not changeable, to someone who is not an administrator', async () => {
    stub(INDEX_INFO, { ...MEMORY, canChange: false, stops: [] })
    at('#view=settings:building')
    render(<SettingsView />)
    await screen.findByText('Threads')
    const field = await screen.findByRole('textbox', { name: 'Memory limit' }, { timeout: 5000 })
    expect(field).toBeDisabled()
    expect(screen.getByText('Only an administrator of this Studio can change it.')).toBeTruthy()
    expect(screen.queryByText(/Last stopped/)).toBeNull()
  }, 15000)

  it('stays changeable when the main library is read-only, as it is the Studio\'s', async () => {
    stub(INDEX_INFO, MEMORY, [{ id: 'kb', label: 'My library', primary: true, readOnlyWhy: 'Shared with you read-only' }])
    at('#view=settings:building')
    render(<SettingsView />)
    await screen.findByText('Threads')
    const field = await screen.findByRole('textbox', { name: 'Memory limit' }, { timeout: 5000 })
    expect(field).not.toBeDisabled()
  }, 15000)
})

describe('Moving the index with text in the Library not saved', () => {
  it('asks first: Keep editing moves nothing; Save or Discard moves it once', async () => {
    stub({ ...INDEX_INFO, location: { ...INDEX_INFO.location, current: '/data/elsewhere' } })
    const base = globalThis.fetch as unknown as (input: string, init?: RequestInit) => Promise<Response>
    const moves: unknown[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      if (String(input) === '/api/index/location') { moves.push(JSON.parse(String(init?.body))); return reply({ moved: true, restarting: false, note: 'Moved.' }) }
      return base(input, init)
    }))
    const asks: { then: () => void; o?: { stay?: () => void } }[] = []
    const drop = holdUnsaved({ path: 'notes/plan.md', ask: (then, o) => asks.push({ then, o }) })
    try {
      render(<IndexStorageSettings />)
      fireEvent.click(await screen.findByRole('button', { name: 'Back to the default' }))
      await waitFor(() => expect(asks).toHaveLength(1))
      asks[0].o?.stay?.()
      await new Promise(r => setTimeout(r, 20))
      expect(moves).toEqual([])
      fireEvent.click(screen.getByRole('button', { name: 'Back to the default' }))
      await waitFor(() => expect(asks).toHaveLength(2))
      drop()
      asks[1].then()
      await waitFor(() => expect(moves).toEqual([{ path: '' }]))
    } finally { drop() }
  })
})
