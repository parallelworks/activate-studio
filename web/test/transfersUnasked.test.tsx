import { render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TransferPane, locationLines } from '../src/components/TransferPane'
import { ReadySummary } from '../src/components/TransfersReady'
import { copyLocationItems } from '../src/components/CopyLibraryForm'
import {
  NOT_ASKED, TransferError, destinationWhy, heardAt, heardOf, placesReady, sourceWhy, type TransferLocation,
} from '../src/transferApi'

// A location on another computer the list has no answer from yet (the
// server's Location.Unasked), beside one that answered.
const unasked: TransferLocation = { id: 'saved:drop', kind: 'saved', label: 'File drop', detail: 'box.example.com, /data', writable: true, indexed: false, browsable: true, available: false, unasked: true }
const answered: TransferLocation = { id: 'saved:disk', kind: 'saved', label: 'Lab disk', detail: 'disk.example.com, /data', writable: true, indexed: false, browsable: true, available: true }

beforeEach(() => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => { vi.unstubAllGlobals() })

/** The server's browse: entries, or what its computer was told. */
function serveBrowse(refused: boolean) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    calls.push(String(input))
    if (refused) return new Response(JSON.stringify({ error: 'ada@box.example.com: Permission denied (publickey).' }), { status: 502, headers: { 'Content-Type': 'application/json' } })
    return new Response(JSON.stringify({ location: unasked.id, path: '', parent: null, entries: [{ name: 'notes.txt', type: 'file', size: 4, mtime: '2026-12-01T09:00:00Z' }], truncated: false }), { headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

/** A pane over a list the page holds, which hears what a listing found. */
function Page({ onList }: { onList?: (ls: TransferLocation[]) => void }) {
  const [locs, setLocs] = useState([answered, unasked])
  return <TransferPane name="First location" locations={locs} state={{ locationId: unasked.id, path: '', selected: [] }} onChange={() => {}}
    onLoaded={() => {}} refreshKey={0} onAsked={(id, heard) => setLocs(ls => { const next = heardAt(ls, id, heard); onList?.(next); return next })} />
}

describe('a location not checked yet', () => {
  it('reads as neither reachable nor gone, and can be chosen', () => {
    expect(locationLines(unasked).description).toBe(`box.example.com, /data. ${NOT_ASKED}`)
    expect(locationLines(unasked).description).not.toMatch(/Unavailable|not reachable/)
    expect(sourceWhy('copy', unasked)).toBe('File drop is not checked yet.')
    expect(destinationWhy(unasked)).toBe('File drop is not checked yet.')
    const item = copyLocationItems([unasked]).flatMap(g => g.items).find(i => i.value === unasked.id)!
    expect(item.disabled).toBe(false)
    expect(item.description).toBe(`box.example.com, /data. ${NOT_ASKED}`)
  })

  it('is listed once chosen, and the list then has it as its computer answered', async () => {
    const calls = serveBrowse(false)
    let list: TransferLocation[] = []
    render(<Page onList={ls => { list = ls }} />)
    expect(await screen.findByText('notes.txt')).toBeInTheDocument()
    await waitFor(() => expect(list.find(l => l.id === unasked.id)).toMatchObject({ available: true, unasked: false }))
    // One browse: the list taking the answer lists nothing again.
    expect(calls.filter(c => c.startsWith('/api/transfers/browse'))).toHaveLength(1)
  })

  it('says what its computer said when the listing is refused', async () => {
    serveBrowse(true)
    let list: TransferLocation[] = []
    render(<Page onList={ls => { list = ls }} />)
    expect(await screen.findByText('File drop is not reachable')).toBeInTheDocument()
    expect(screen.getByText('ada@box.example.com: Permission denied (publickey).')).toBeInTheDocument()
    expect(list.find(l => l.id === unasked.id)).toMatchObject({ available: false, unasked: false, why: 'ada@box.example.com: Permission denied (publickey).' })
  })

  it('is told apart in what is ready: not counted, and not among those not usable', () => {
    const ready = placesReady([answered, unasked], null)
    expect(ready.saved).toBe(1)
    expect(ready.notNow).toEqual([])
    expect(ready.unasked).toEqual(['File drop'])
    render(<ReadySummary ready={ready} />)
    expect(screen.getByText('Not checked yet: File drop.')).toBeInTheDocument()
  })

  it('takes a listing\'s answer: a 502 or 400 is its computer away, any other answer is its computer\'s', () => {
    expect(heardOf(new TransferError('refused', 502))).toEqual({ available: false, why: 'refused' })
    expect(heardOf(new TransferError('not a folder', 400))).toEqual({ available: false, why: 'not a folder' })
    expect(heardOf(new TransferError('no such folder', 404))).toEqual({ available: true })
    // Only a location not checked yet takes it.
    expect(heardAt([answered], answered.id, { available: false, why: 'x' })).toEqual([answered])
  })
})
