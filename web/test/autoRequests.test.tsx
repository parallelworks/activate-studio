import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setLibrary, warmRemoteHosts } from '../src/api'
import { reloadAppConfig } from '../src/config'
import { readAnswer } from '../src/sharedRead'
import { resetTransfersProbe, transferApi, transfersPresent } from '../src/transferApi'

// What the page reads by itself (the counts, a warm-up, a probe, a page
// opened) says so (X-Studio-Auto), and the server then signs in to no
// computer that refused the sign-in. What a person does (Refresh) does
// not, and may try that computer once.
const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200, headers: { 'Content-Type': 'application/json' } })
const lib = (id: string) => ({ id, label: id, primary: id === 'kb', writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } })

let calls: { url: string; auto: boolean }[] = []
beforeEach(() => {
  calls = []
  resetTransfersProbe()
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    const h = new Headers(init?.headers)
    calls.push({ url, auto: h.get('X-Studio-Auto') === '1' })
    if (url.startsWith('/api/config')) return json({ appName: 'Studio', kbLabel: 'Projects', libraries: [lib('kb')] })
    if (url.startsWith('/api/transfers/locations')) return json({ locations: [] })
    if (url.startsWith('/api/tags')) return json({ tags: [] })
    if (url.startsWith('/api/query')) return json({ columns: ['path', 'bytes', 'modified'], rows: [] })
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

const auto = (prefix: string) => calls.filter(c => c.url.startsWith(prefix)).map(c => c.auto)

describe('requests the page makes by itself', () => {
  it('the counts, a warm-up and the transfers probe say so', async () => {
    await readAnswer('/api/kb/stats')
    warmRemoteHosts(50_000_000)
    await transfersPresent()
    await new Promise(r => setTimeout(r, 0))
    expect(auto('/api/kb/stats')).toEqual([true])
    expect(auto('/api/user-libraries/warm')).toEqual([true])
    expect(auto('/api/transfers/locations')).toEqual([true])
  })

  it('the transfer locations say so only where the page reads them by itself', async () => {
    await transferApi.locations()
    await transferApi.locations(true)
    expect(auto('/api/transfers/locations')).toEqual([false, true])
  })

  it('the Library overview reads its lists by itself as it opens, and as the person\'s own on Refresh', async () => {
    const { OverviewView } = await import('../src/views/OverviewView')
    render(<OverviewView onOpen={() => {}} />)
    await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 30)) })
    expect(auto('/api/query')).toEqual([true, true])
    fireEvent.click(await screen.findByRole('button', { name: /refresh/i }, { timeout: 10_000 }))
    await act(async () => { await new Promise(r => setTimeout(r, 30)) })
    expect(auto('/api/query')).toEqual([true, true, false, false])
  }, 20_000)
})
