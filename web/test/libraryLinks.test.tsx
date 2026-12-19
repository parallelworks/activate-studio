import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { toast } from '@parallelworks/ui'
import { LibraryLinks } from '../src/components/LibraryLinks'

type Call = { method: string; body?: Record<string, unknown> }

function serve(answer: (c: Call) => [number, unknown]) {
  const calls: Call[] = []
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('fetch', vi.fn(async (_: string, init?: RequestInit) => {
    const c: Call = { method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : undefined }
    calls.push(c)
    const [status, a] = answer(c)
    return new Response(JSON.stringify(a), { status, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('links that lead outside the library, in Settings', () => {
  const refused = [{ path: 'docs/ref', target: '/data/reference' }, { path: 'docs/set.json', target: '/srv/ix/settings.json', own: true }]

  it('counts those not opened, names each, and takes the folders one a line', async () => {
    vi.spyOn(toast, 'success').mockImplementation(() => '')
    const calls = serve(c => [200, c.method === 'PUT' ? { held: true, folders: ['/data/reference, old'], count: 1, refused: [refused[1]] } : { held: true, folders: [], count: 2, refused }])
    render(<LibraryLinks main="My library" />)
    expect(await screen.findByText('2 links are not opened')).toBeTruthy()
    expect(screen.getByText('docs/ref')).toBeTruthy()
    expect(screen.getByText('/data/reference')).toBeTruthy()
    expect(screen.getAllByText(/never opened/).length).toBe(1)
    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/Everyone who can read My library can read/)).toBeTruthy()
    fireEvent.change(within(dialog).getByLabelText('Folders'), { target: { value: ' /data/reference, old \n\n' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls.find(c => c.method === 'PUT')?.body).toEqual({ folders: ['/data/reference, old'] }))
    expect(await screen.findByText('1 link is not opened')).toBeTruthy()
  })

  it('keeps the window open with the reason where a folder is refused', async () => {
    serve(c => c.method === 'PUT' ? [400, { error: '/nowhere cannot be opened on the Studio\'s host' }] : [200, { held: true, folders: [], count: 0, refused: [] }])
    render(<LibraryLinks main="My library" />)
    expect(await screen.findByText(/No link in the index leads/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Change…' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Folders'), { target: { value: '/nowhere' } })
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/cannot be opened on the Studio's host/)).toBeTruthy()
  })

  it('says where the rest are when only the first are listed', async () => {
    serve(() => [200, { held: true, folders: ['/data'], count: 1200, refused: [refused[0]] }])
    render(<LibraryLinks main="My library" />)
    expect(await screen.findByText('1,200 links are not opened')).toBeTruthy()
    expect(screen.getByText('The first 1 are shown.')).toBeTruthy()
  })
})
