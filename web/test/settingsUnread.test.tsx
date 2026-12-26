import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SettingsView } from '../src/views/SettingsView'

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const effective = { appName: 'Studio', theme: 'light', accent: 'none', surface: 'warm', navWidth: 240, sections: [], aiEnabled: true,
  suggestedPrompts: [], disabledTools: [], customTools: [], mcpServers: [], bannerText: '', bannerColor: '#24612e' }

function stub(unread?: string) {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/settings') return reply({ effective, ...(unread ? { unread } : {}) })
    if (url === '/api/config') return reply({ appName: 'Studio', navWidth: 240, user: { id: 'u', username: 'u' } })
    if (url.startsWith('/api/setup/status')) return reply({ standalone: true, branding: { light: null, dark: null } })
    if (url === '/api/updates') return reply({ error: 'not here' }, 404)
    return reply({})
  }))
}

afterEach(() => { vi.unstubAllGlobals() })

describe('a settings file the Studio could not read', () => {
  it('is said at the top of Settings, with the file and why', async () => {
    const said = 'The settings file /data/settings.json could not be read (not JSON): the settings show as the deployment sets them.'
    stub(said)
    render(<SettingsView />)
    expect(await screen.findByText(said)).toBeInTheDocument()
  })

  it('says nothing where it was read', async () => {
    stub()
    render(<SettingsView />)
    await screen.findByRole('tablist', { name: 'General settings' })
    expect(screen.queryByText(/could not be read/)).toBeNull()
  })
})
