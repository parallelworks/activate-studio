import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SettingsView } from '../src/views/SettingsView'
import { WorkflowsSection } from '../src/components/WorkflowsSection'
import { ownNavWidth, saveNavWidth } from '../src/config'
import { holdUnsaved } from '../src/unsaved'
import { setOneColumn } from '../src/oneColumn'

// A switch presses its hidden input with a PointerEvent, which jsdom does not have.
if (!('PointerEvent' in window)) Object.assign(window, { PointerEvent: class extends MouseEvent {} })

const LOCKED = "On a Studio with sign-in, only its administrators change its settings."

const EFFECTIVE = {
  appName: 'Studio', kbLabel: 'Notes', theme: 'light', accent: 'navy', surface: 'neutral', navWidth: 240, iconUrl: '', iconUrlDark: '',
  sweepIntervalSec: 300, searchEngine: 'parallel', historyIntervalSec: 86400, suggestedPrompts: ['What is here?'],
  visionModel: '', disabledTools: [], customTools: [{ name: 'greet', description: 'Says hi', command: 'echo hi' }], ragDefaultModel: '', ragTopK: 6,
  ragAdvertiseRagModel: false, ragAdvertiseAgentModel: true, mcpEnabled: true, mcpServers: [], delegationEnabled: true,
  delegationMaxAgents: 6, maxToolRounds: 50, delegationMaxDepth: 1, agentExecution: 'runner', voicePreview: false, voiceService: '',
  ragProxyEnabled: true, ragEndpointAutoStart: false, ragEndpointName: '', requirePersonalKey: false, chatSharedHistory: true,
  bannerText: '', bannerColor: '#24612e', bannerWhenEmbedded: false, kbMission: 'Our lab.', workflowCollection: ['hello'],
  sections: [], aiEnabled: true,
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

/** A Studio with sign-in, seen by someone who is (or is not) one of its administrators. */
function stub(locked: boolean, toolsApproved = true, toolsOff = false) {
  const puts: unknown[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url === '/api/settings' && init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return reply({ effective: EFFECTIVE }) }
    if (url === '/api/settings') return reply({ effective: EFFECTIVE, deploymentCredential: true, customToolsApproved: toolsApproved, ...(toolsOff ? { customToolsOff: true } : {}), ...(locked ? { locked: LOCKED } : {}) })
    if (url === '/api/config') return reply({ appName: 'Studio', aiEnabled: true, platform: true, signIn: true, settingsLocked: locked, navWidth: 240, user: { id: 'u', username: 'u' } })
    if (url.startsWith('/api/setup/status')) return reply({ firstRun: false, standalone: false, branding: { light: null, dark: null } })
    if (url === '/api/me/model-key') return reply({ authEnabled: true, verified: true, mode: 'none' })
    if (url === '/api/chat/tools') return reply({ tools: [] })
    if (url === '/api/extensions') return reply({ dir: '/x/extensions', tools: [{ name: 'hello', description: 'From a file', file: 'hello.json', command: 'echo hello' }], skills: [], agents: [], personas: [] })
    if (url === '/api/workflows/catalog') return reply({ workflows: [{ name: 'hello', displayName: 'Hello' }], source: 'deployment', marketplace: [] })
    return reply({})
  }))
  return puts
}

const at = (hash: string) => history.replaceState(null, '', `${location.pathname}${hash}`)

beforeEach(() => { localStorage.clear() })
afterEach(() => { vi.unstubAllGlobals(); at('') })

describe('Settings on a Studio with sign-in, for someone who is not an administrator', () => {
  it('shows the Studio\'s settings read only, and says why', async () => {
    stub(true)
    at('#view=settings:ai')
    render(<SettingsView />)
    const save = await screen.findByRole('button', { name: 'Save settings' })
    expect(save).toBeDisabled()
    expect(save.closest('fieldset')).toHaveAttribute('disabled')
    // The library's switches and checkboxes are not form controls a fieldset reaches: each is disabled itself.
    expect(screen.getByRole('switch', { name: 'AI features' })).toHaveAttribute('aria-disabled', 'true')
    for (const box of screen.getAllByRole('checkbox')) expect(box).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getAllByText(/only its administrators change its settings\. They show here as they are set/).length).toBeGreaterThan(0)
  })

  it('shows the line about the deployment\'s defaults to administrators only', async () => {
    stub(true)
    at('#view=settings:appearance')
    const { unmount } = render(<SettingsView />)
    await screen.findByText('Theme in this browser')
    expect(screen.queryByText(/environment defaults/)).toBeNull()
    unmount()
    stub(false)
    render(<SettingsView />)
    expect(await screen.findByText(/environment defaults/)).toBeInTheDocument()
  })

  it('leaves the theme in this browser theirs', async () => {
    stub(true)
    at('#view=settings:appearance')
    render(<SettingsView />)
    const theme = await screen.findByText('Theme in this browser')
    expect(theme.closest('.settings-locked')).toBeNull()
    expect(screen.getByRole('textbox', { name: 'Product name' })).toBeDisabled()
  })

  it('says custom tools wait for an administrator', async () => {
    stub(false, false)
    at('#view=settings:tools')
    render(<SettingsView />)
    expect(await screen.findByText(/These custom tools do not run yet/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save settings' })).toBeEnabled()
  })

  it('shows no custom tools to change where they are off, and says why', async () => {
    const puts = stub(false, false, true)
    at('#view=settings:tools')
    render(<SettingsView />)
    expect(await screen.findByText(/Custom tools are off on this Studio/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add custom tool' })).toBeNull()
    expect(screen.queryByRole('textbox', { name: 'Command' })).toBeNull()
    expect(screen.queryByText(/These custom tools do not run yet/)).toBeNull()
    // The rest of the section still saves, with the kept tools sent back as they were.
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(puts).toHaveLength(1))
    expect((puts[0] as { customTools: unknown }).customTools).toEqual(EFFECTIVE.customTools)
  })

  it('says tool files do not run where custom tools are off', async () => {
    stub(false, true, true)
    at('#view=settings:ext')
    render(<SettingsView />)
    expect(await screen.findByText(/Tool files do not run on this Studio/)).toBeInTheDocument()
  })

  it('shows only the person\'s own feature preview switch, and reads nothing of the GUFI preview', async () => {
    stub(true)
    at('#view=settings:previews')
    render(<SettingsView />)
    expect(await screen.findByTestId('previews-admins')).toHaveTextContent("The other feature previews are set by this Studio's administrators.")
    fireEvent.click(screen.getByRole('switch', { name: 'One sidebar' }))
    expect(localStorage.getItem('ade-one-column')).toBe('1')
    act(() => setOneColumn(false))
    expect(screen.queryByRole('switch', { name: 'GUFI common external database schema' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Save settings' })).toBeNull()
    const gets = (globalThis.fetch as unknown as { mock: { calls: unknown[][] } }).mock.calls.map(c => String(c[0]))
    expect(gets.some(u => u.startsWith('/api/extdb'))).toBe(false)
  })

  it('shows the workflow collection read only', async () => {
    stub(true)
    render(<WorkflowsSection />)
    expect(await screen.findByText(/The collection shows here as they set it/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Remove' })).toBeDisabled()
  })
})

describe('An administrator', () => {
  it('sees the GUFI preview switch', async () => {
    stub(false)
    at('#view=settings:previews')
    render(<SettingsView />)
    expect(await screen.findByRole('switch', { name: 'GUFI common external database schema' })).toBeEnabled()
  })

  it('changes them as before', async () => {
    stub(false)
    at('#view=settings:ai')
    render(<SettingsView />)
    expect(await screen.findByRole('button', { name: 'Save settings' })).toBeEnabled()
    expect(screen.queryByText(/They show here as they are set/)).toBeNull()
  })
})

describe('The sidebar width', () => {
  it('is kept in the browser for someone who may not change the Studio\'s settings', async () => {
    const puts = stub(true)
    window.dispatchEvent(new Event('ade:config-changed'))
    // The app's config, as read once it arrives.
    const { useAppConfig } = await import('../src/config')
    function Probe() { const c = useAppConfig(); return <span>{c.loaded ? `locked ${String(c.settingsLocked)}` : 'loading'}</span> }
    render(<Probe />)
    await screen.findByText('locked true')
    await saveNavWidth(320)
    expect(ownNavWidth()).toBe(320)
    expect(puts).toEqual([])
    await waitFor(() => expect(document.documentElement.style.getPropertyValue('--nav-w')).toBe('320px'))
  })
})

describe('Save on a Settings tab with several Save rows', () => {
  it('reports the result next to the Save that was pressed, and only there', async () => {
    const puts = stub(false)
    at('#view=settings:rag')
    render(<SettingsView />)
    await screen.findByRole('heading', { name: 'External access' })
    const saves = await screen.findAllByRole('button', { name: 'Save settings' })
    expect(saves.length).toBeGreaterThan(2)
    fireEvent.click(saves[1]!)
    await waitFor(() => expect(screen.getByText('Saved.')).toBeInTheDocument())
    expect(puts).toHaveLength(1)
    expect(screen.getAllByText('Saved.')).toHaveLength(1)
    expect(within(saves[1]!.parentElement!).getByText('Saved.')).toBeInTheDocument()
    fireEvent.click(saves[2]!)
    await waitFor(() => expect(within(saves[2]!.parentElement!).getByText('Saved.')).toBeInTheDocument())
    expect(screen.getAllByText('Saved.')).toHaveLength(1)
  })
})

describe('Save settings that reloads the page', () => {
  // jsdom cannot reload, and its location.reload cannot be replaced: the
  // page's location is stood in for once it has saved, reload alone counted.
  const savedAndReloading = async () => {
    stub(false)
    at('#view=settings:tools')
    const view = render(<SettingsView />)
    fireEvent.click(await screen.findByRole('button', { name: 'Save settings' }))
    expect(await screen.findByText('Saved. Reloading…')).toBeInTheDocument()
    const real = window.location
    const reload = vi.fn()
    vi.stubGlobal('location', new Proxy({}, { get: (_, k) => k === 'reload' ? reload : Reflect.get(real, k) }))
    return { view, reload }
  }

  it('reloads 600 ms after it saved', async () => {
    const { reload } = await savedAndReloading()
    expect(reload).not.toHaveBeenCalled()
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1), { timeout: 2000 })
  })

  it('asks first where text in the Library is not saved: Keep editing saves nothing; Save or Discard saves once', async () => {
    const puts = stub(false)
    at('#view=settings:tools')
    const view = render(<SettingsView />)
    const asks: { then: () => void; o?: { stay?: () => void } }[] = []
    const drop = holdUnsaved({ path: 'notes/plan.md', ask: (then, o) => asks.push({ then, o }) })
    try {
      fireEvent.click(await screen.findByRole('button', { name: 'Save settings' }))
      await waitFor(() => expect(asks).toHaveLength(1))
      asks[0].o?.stay?.()
      await new Promise(r => setTimeout(r, 20))
      expect(puts).toEqual([])
      fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
      await waitFor(() => expect(asks).toHaveLength(2))
      drop()
      asks[1].then()
      expect(await screen.findByText('Saved. Reloading…')).toBeInTheDocument()
      expect(puts).toHaveLength(1)
    } finally { drop() }
    // The reload it ends in, stood in for (jsdom cannot reload).
    const real = window.location
    const reload = vi.fn()
    vi.stubGlobal('location', new Proxy({}, { get: (_, k) => k === 'reload' ? reload : Reflect.get(real, k) }))
    view.unmount()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('reloads at once where Settings is left before then, and leaves no timer behind', async () => {
    const { view, reload } = await savedAndReloading()
    view.unmount()
    expect(reload).toHaveBeenCalledTimes(1)
    await new Promise(r => setTimeout(r, 800))
    expect(reload).toHaveBeenCalledTimes(1)
  })
})
