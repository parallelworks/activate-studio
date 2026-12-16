import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { setLibrary, type PublicLibrary } from '../src/api'
import { LibrarySwitch } from '../src/components/LibrarySwitch'
import { libraryLabel, libraryMark, namedLocations } from '../src/libraryLabel'

const caps = { index: true, fullText: true, vectors: false }
const lib = (id: string, label: string, more: Partial<PublicLibrary> = {}): PublicLibrary =>
  ({ id, label, primary: false, writable: false, pinned: true, source: false, caps, ...more }) as PublicLibrary
const main = lib('kb', 'Team Knowledge Base', { primary: true, writable: true, source: true })
const bucket = lib('survey', 'Survey data', { fromBucket: true })
const remote = lib('far', 'Scratch', { site: 'cluster-a' })
const plain = lib('ref', 'Reference')

describe('a library name and its mark', () => {
  it('marks the main library shared only where people sign in', () => {
    expect(libraryLabel(main, true)).toBe('Team Knowledge Base (shared)')
    expect(libraryLabel(main, false)).toBe('Team Knowledge Base')
    expect(libraryMark(main, true)).toEqual({ kind: 'shared' })
  })

  it('marks a bucket library, with or without sign-in', () => {
    expect(libraryLabel(bucket, true)).toBe('Survey data (bucket)')
    expect(libraryLabel(bucket, false)).toBe('Survey data (bucket)')
    expect(libraryLabel(lib('b2', 'Logs', { access: { where: 'bucket' } as PublicLibrary['access'] }), false)).toBe('Logs (bucket)')
  })

  it('names the machine of a remote library, unless its line already says where it is', () => {
    expect(libraryLabel(remote, true)).toBe('Scratch (on cluster-a)')
    expect(libraryLabel(remote, true, { machine: false })).toBe('Scratch')
    expect(libraryLabel(bucket, true, { machine: false })).toBe('Survey data (bucket)')
    expect(libraryLabel(plain, true)).toBe('Reference')
  })

  it('carries one mark at most: the shared main library on a machine is shared', () => {
    expect(libraryLabel({ ...main, site: 'cluster-a' }, true)).toBe('Team Knowledge Base (shared)')
    expect(libraryLabel({ ...main, site: 'cluster-a' }, false)).toBe('Team Knowledge Base (on cluster-a)')
  })

  it('names the libraries among Transfers locations once, however often it is asked', () => {
    const locs = [
      { id: 'library:kb', kind: 'library', label: 'Team Knowledge Base' },
      { id: 'library:survey', kind: 'library', label: 'Survey data' },
      { id: 'cluster:cluster-a', kind: 'cluster', label: 'cluster-a' },
    ]
    const once = namedLocations(locs, [main, bucket], true)
    expect(once.map(l => l.label)).toEqual(['Team Knowledge Base (shared)', 'Survey data (bucket)', 'cluster-a'])
    expect(namedLocations(once, [main, bucket], true)).toEqual(once)
  })
})

describe('the Library switcher on a Studio people sign in to', () => {
  afterEach(() => { vi.unstubAllGlobals(); setLibrary('kb') })

  it('names the main library shared and a bucket library a bucket', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ appName: 'Studio', signIn: true, libraries: [main, bucket] }), { headers: { 'content-type': 'application/json' } })))
    setLibrary('kb')
    render(<LibrarySwitch libraries={[main, bucket]} />)
    const trigger = screen.getByRole('combobox', { name: 'Library' })
    await waitFor(() => expect(trigger).toHaveTextContent('Team Knowledge Base (shared)'))
    fireEvent.click(trigger)
    const options = await screen.findAllByRole('option')
    expect(options[0]).toHaveTextContent('Team Knowledge Base (shared)')
    expect(options[1]).toHaveTextContent('Survey data (bucket)')
  })
})
