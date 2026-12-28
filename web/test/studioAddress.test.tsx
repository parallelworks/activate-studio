import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ServerSection } from '../src/components/ServerSection'
import { studioAddress } from '../src/studioAddress'
import { SettingsView } from '../src/views/SettingsView'

// The desktop app's window shows the page through a loopback port of its
// own, which can change from one start to the next, while the Studio
// listens on its port (Settings, General, Server). What Settings offers to
// copy is at the Studio's port, which stays; in a browser and on a hosted
// or remote Studio it stays the page's address.

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const EFFECTIVE = {
  appName: 'Studio', kbLabel: 'Notes', theme: 'light', accent: 'navy', surface: 'neutral', navWidth: 240, iconUrl: '', iconUrlDark: '',
  sweepIntervalSec: 300, searchEngine: 'parallel', historyIntervalSec: 86400, suggestedPrompts: [],
  visionModel: '', disabledTools: [], customTools: [], ragDefaultModel: '', ragTopK: 6,
  ragAdvertiseRagModel: false, ragAdvertiseAgentModel: true, mcpEnabled: true, mcpServers: [], delegationEnabled: true,
  delegationMaxAgents: 6, maxToolRounds: 50, delegationMaxDepth: 1, agentExecution: 'runner', voicePreview: false, voiceService: '',
  ragProxyEnabled: true, ragEndpointAutoStart: false, ragEndpointName: '', requirePersonalKey: false, chatSharedHistory: true,
  bannerText: '', bannerColor: '#24612e', bannerWhenEmbedded: false, kbMission: '',
  sections: ['library', 'search', 'query', 'overview', 'history', 'settings', 'help'], aiEnabled: true,
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

/** A Studio on port 5970 with sign-in off, as the desktop app runs it. */
function stub() {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/settings') return reply({ effective: EFFECTIVE, deploymentCredential: false })
    if (url.startsWith('/api/setup/status')) return reply({ firstRun: false, standalone: true, canRestart: true, launcher: true, port: 5970, portNext: null, branding: { light: null, dark: null } })
    if (url === '/api/me/model-key') return reply({ authEnabled: false, single: true, verified: true, mode: 'none' })
    if (url === '/api/config') return reply({ appName: 'Studio', aiEnabled: true, platform: false, user: { id: 'u', username: 'u' } })
    if (url === '/api/chat/tools') return reply({ tools: [] })
    // Model access, also on this page, has nothing to say here.
    if (url === '/api/updates' || url.startsWith('/api/access')) return reply({ error: 'not here' }, 404)
    return reply({})
  }))
}

/** What each copy button matching `names` puts on the clipboard. */
async function copied(names: RegExp) {
  const writeText = vi.fn(async (_t: string) => {})
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  const buttons = screen.getAllByRole('button', { name: names })
  for (const b of buttons) await act(async () => { fireEvent.click(b) })
  await waitFor(() => expect(writeText).toHaveBeenCalledTimes(buttons.length))
  return writeText.mock.calls.map(c => c[0])
}

const at = (hash: string) => history.replaceState(null, '', `${location.pathname}${hash}`)
const studio = `${location.protocol}//${location.hostname}:5970`
const offered = /MCP address|piko command|MCP settings|endpoint address/

beforeEach(() => { localStorage.clear(); expect(location.port).not.toBe('5970') })
afterEach(() => { vi.unstubAllGlobals(); at('') })

describe("Settings' addresses in the app's window", () => {
  it("Server's MCP endpoint is at the Studio's port, not the window's", async () => {
    stub()
    vi.stubGlobal('__studioShell', {})
    render(<ServerSection pollMs={5} />)
    expect(await screen.findByText(/now 5970/)).toBeInTheDocument()
    expect(await screen.findByText(`${studio}/api/mcp`)).toBeInTheDocument()
    expect(document.body.textContent).not.toContain(location.origin)
    expect(await copied(/MCP address/)).toEqual([`${studio}/api/mcp`])
  })

  it("External access's addresses and commands are at the Studio's port", async () => {
    stub()
    vi.stubGlobal('__studioShell', {})
    at('#view=settings:rag')
    render(<SettingsView />)
    expect(await screen.findByText(`pw code mcp add --transport http studio-kb ${studio}/api/mcp`)).toBeInTheDocument()
    expect(screen.getByText(`${studio}/api/mcp`)).toBeInTheDocument()
    expect(screen.getByText(`${studio}/v1`)).toBeInTheDocument()
    expect(document.body.textContent).not.toContain(location.origin)
    const texts = await copied(offered)
    expect(texts).toEqual(expect.arrayContaining([`${studio}/api/mcp`, `${studio}/v1`, `pw code mcp add --transport http studio-kb ${studio}/api/mcp`]))
    expect(texts.find(t => t.includes('mcpServers'))).toContain(`"url": "${studio}/api/mcp"`)
    for (const t of texts) expect(t).not.toContain(location.origin)
  })
})

describe("Settings' addresses elsewhere", () => {
  it("in a browser they stay at the page's address", async () => {
    stub()
    at('#view=settings:rag')
    render(<SettingsView />)
    expect(await screen.findByText(`pw code mcp add --transport http studio-kb ${location.origin}/api/mcp`)).toBeInTheDocument()
    const texts = await copied(offered)
    expect(texts.length).toBeGreaterThanOrEqual(4)
    for (const t of texts) expect(t).toContain(location.origin)
  })

  it("a hosted or remote Studio keeps its address; in the window, the Studio's port once known", () => {
    const hosted = { origin: 'https://studio.example.org', protocol: 'https:', hostname: 'studio.example.org' }
    expect(studioAddress(4180, false, hosted)).toBe('https://studio.example.org')
    expect(studioAddress(undefined, false, hosted)).toBe('https://studio.example.org')
    const window = { origin: 'http://127.0.0.1:46875', protocol: 'http:', hostname: '127.0.0.1' }
    expect(studioAddress(5970, true, window)).toBe('http://127.0.0.1:5970')
    expect(studioAddress(undefined, true, window)).toBeNull()
    // A Studio that says no port (sign-in on) keeps the page's address.
    expect(studioAddress(null, true, window)).toBe('http://127.0.0.1:46875')
  })
})
