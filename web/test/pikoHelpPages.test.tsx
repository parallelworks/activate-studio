import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { HelpView } from '../src/views/HelpView'

const HELP = readFileSync(path.resolve(process.cwd(), '../docs/HELP.md'), 'utf8')
const PAGES = ['A piko chat', 'Sign piko in on a machine']

function serve(aiEnabled: boolean) {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/help') return new Response(HELP, { status: 200 })
    if (url === '/api/config') return new Response(JSON.stringify({ appName: 'Studio', aiEnabled, loaded: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
}

// piko's chat and its sign-in on a machine were parts of Assistant, and are
// pages of their own after it.
describe('piko in Help', () => {
  afterEach(() => { vi.unstubAllGlobals(); history.replaceState(null, '', location.pathname) })

  it('has both pages right after Assistant, each opening from the rail and its link', async () => {
    serve(true)
    render(<HelpView />)
    await screen.findByRole('button', { name: 'Assistant' })
    await waitFor(() => {
      const rail = [...document.querySelectorAll('button')].map(b => b.textContent?.trim())
      expect(rail.slice(rail.indexOf('Assistant'), rail.indexOf('Assistant') + 3)).toEqual(['Assistant', ...PAGES])
    })
    fireEvent.click(screen.getByRole('button', { name: 'Sign piko in on a machine' }))
    expect(await screen.findByRole('heading', { name: 'Sign piko in on a machine' })).toBeInTheDocument()
    expect(screen.getByText(/Or sign it in by hand/)).toBeInTheDocument()
    expect(location.hash).toBe('#view=help:sign-piko-in-on-a-machine')
    fireEvent.click(screen.getByRole('button', { name: 'Assistant' }))
    expect(await screen.findByText(/How a piko chat works/)).toBeInTheDocument()
    window.dispatchEvent(new CustomEvent('ade-view-section', { detail: { view: 'help', section: 'a-piko-chat' } }))
    expect(await screen.findByRole('heading', { name: 'A piko chat' })).toBeInTheDocument()
    expect(screen.getByText(/shows over the message box: the machine and the folder/)).toBeInTheDocument()
  })

  it('leaves both out with AI features off, as Assistant', async () => {
    serve(false)
    render(<HelpView />)
    await screen.findByRole('button', { name: 'Library' })
    // The configuration is cached from the last test; ask for it again.
    window.dispatchEvent(new Event('ade:config-changed'))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Assistant' })).toBeNull())
    for (const p of PAGES) expect(screen.queryByRole('button', { name: p })).toBeNull()
  })
})
