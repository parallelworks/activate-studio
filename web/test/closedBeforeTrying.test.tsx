import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryView } from '../src/views/QueryView'
import { closedSaid } from '../src/assistantFolders'
import type { PublicLibrary } from '../src/api'

// What a page part closed by the shared library's folder permissions says
// before anything is tried: the server's words (closedWhy), where the part
// reads the shared library.
const Q = 'Not available while the shared library follows its folders’ permissions (Preview): Query does not read it as you yet.'
const lib = (id: string, extra: Partial<PublicLibrary> = {}) => ({ id, label: id, primary: id === 'kb', writable: false, caps: {}, ...extra }) as unknown as PublicLibrary
const shared = lib('kb', { closedWhy: { query: Q, stats: 'S', attachments: 'A' } })

describe('closedSaid', () => {
  it('is the shared library’s words for the part, and null where the part is open', () => {
    expect(closedSaid([shared, lib('u-mine')], 'query')).toBe(Q)
    expect(closedSaid([shared], 'attachments')).toBe('A')
    expect(closedSaid([shared], 'map')).toBeNull()
    expect(closedSaid([lib('kb'), lib('u-mine')], 'query')).toBeNull()
  })

  it('is null for a scope without the shared library', () => {
    expect(closedSaid([shared, lib('u-mine')], 'query', 'all')).toBe(Q)
    expect(closedSaid([shared, lib('u-mine')], 'query', ['kb', 'u-mine'])).toBe(Q)
    expect(closedSaid([shared, lib('u-mine')], 'query', ['u-mine'])).toBeNull()
  })
})

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
let runs = 0
beforeEach(() => {
  runs = 0
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/query') { runs++; return json({ columns: [], rows: [], elapsedMs: 1, truncated: false }) }
    if (url === '/api/query/saved') return json([])
    if (url === '/api/config') return json({ appName: 'Studio', libraries: [{ ...shared, caps: { index: true } }] })
    return json({})
  }))
})
afterEach(() => vi.unstubAllGlobals())

describe('the Query page', () => {
  it('says Query is closed before a run, where it reads the shared library alone', async () => {
    render(<QueryView onOpen={() => {}} />)
    expect(await screen.findByText(Q)).toBeInTheDocument()
    expect(runs).toBe(0)
  })
})
