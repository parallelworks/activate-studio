import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SettingsView } from '../src/views/SettingsView'

// A switch forwards its press to its hidden input as a PointerEvent, which
// jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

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

afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', '#') })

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

  it('marks a form loaded then, and loads it again when its save is refused', async () => {
    const readsAgain = 'The settings file reads again. Nothing was saved. These are the settings it holds, so make your change again.'
    let gets = 0
    const puts: Record<string, unknown>[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/settings' && init?.method === 'PUT') {
        puts.push(JSON.parse(String(init.body)))
        // The second answers an error too: a save reloads the page, which
        // jsdom cannot.
        return puts.length === 1 ? reply({ error: readsAgain }, 409) : reply({ error: 'stop here' }, 500)
      }
      if (url === '/api/settings') {
        gets++
        return reply({ effective, ...(gets === 1 ? { unread: 'The settings file /data/settings.json could not be read (permission denied).' } : {}) })
      }
      if (url === '/api/config') return reply({ appName: 'Studio', navWidth: 240, user: { id: 'u', username: 'u' } })
      if (url.startsWith('/api/setup/status')) return reply({ standalone: true, branding: { light: null, dark: null } })
      if (url === '/api/updates') return reply({ error: 'not here' }, 404)
      return reply({})
    }))
    history.replaceState(null, '', '#view=settings:previews')
    render(<SettingsView />)
    fireEvent.click(await screen.findByRole('switch', { name: 'GUFI common external database schema' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    expect(await screen.findByText(readsAgain)).toBeInTheDocument()
    expect(puts[0].loadedWhileUnread).toBe(true)
    await waitFor(() => expect(gets).toBe(2))
    fireEvent.click(await screen.findByRole('switch', { name: 'GUFI common external database schema' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(puts.length).toBe(2))
    expect(puts[1].loadedWhileUnread).toBeUndefined()
  })
})
