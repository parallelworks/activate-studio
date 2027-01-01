import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PikoSetupDialog } from '../src/components/PikoSetup'
import { PIKO_SETUP_EVENT } from '../src/pwcode/pikoOffer'

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

afterEach(() => { vi.unstubAllGlobals() })

const INSTALL = { version: 'v8.6.0', size: 34532534, from: 'activate.parallel.works', to: '~/.local/bin', kind: 'pw', sha256: '717f80' }
const ENDPOINT = { host: 'lab.example.org', carries: true, keeps: 'file', kept: true }
const UNREACHED = 'activate.parallel.works could not be reached. Check the connection.'
const RAW = 'Get "https://activate.parallel.works/cli/manifest.json": dial tcp 127.0.0.1:443: connect: connection refused'

describe('the platform not reached', () => {
  // The dialog says it in a sentence with the host it tried, keeps the
  // network's words under Details, and offers Try again, which reads the
  // platform again: once it answers, the install is offered.
  it('says so plainly, with Try again, and offers the install once the platform is back', async () => {
    let up = false
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      asked.push(url)
      const base = { state: 'missing', endpoint: ENDPOINT, path: { line: 'x', file: '~/.zshrc', onPath: true } }
      const body = url === '/api/piko/offer?install=1'
        ? (up ? { ...base, install: INSTALL } : { ...base, reason: UNREACHED, again: true, detail: RAW })
        : base
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    const dialog = await screen.findByTestId('piko-setup-dialog')
    await waitFor(() => expect(dialog).toHaveTextContent(UNREACHED))
    expect(screen.getByText(UNREACHED).textContent).not.toContain('dial tcp')
    fireEvent.click(screen.getByText('Details'))
    expect(await screen.findByTestId('piko-reason-detail')).toHaveTextContent(RAW)
    expect(screen.queryByRole('button', { name: 'Install and use my endpoint' })).toBeNull()
    up = true
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    const install = await screen.findByRole('button', { name: 'Install and use my endpoint' })
    expect(install).toBeEnabled()
    expect(dialog).not.toHaveTextContent(UNREACHED)
    expect(asked.filter(u => u === '/api/piko/offer?install=1')).toHaveLength(2)
  })

  it('offers no Try again for a reason a second look does not change', async () => {
    const OLD = 'activate.parallel.works has pw v8.2.0, and piko in this Studio needs pw v8.3.0 or newer.'
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ state: 'missing', endpoint: ENDPOINT, reason: OLD }), { status: 200, headers: { 'Content-Type': 'application/json' } })))
    render(<PikoSetupDialog />)
    act(() => { window.dispatchEvent(new CustomEvent(PIKO_SETUP_EVENT)) })
    const dialog = await screen.findByTestId('piko-setup-dialog')
    await waitFor(() => expect(dialog).toHaveTextContent(OLD))
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Install and use my endpoint' })).toBeDisabled()
  })
})
