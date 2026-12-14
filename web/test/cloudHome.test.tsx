import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { clusterDiskFate, forgetCloudHomes, storageFolderFor, underCloudHome } from '../src/cloudHome'
import { makeLabel } from '../src/components/LibraryFormParts'
import { PwCodeHomeNote } from '../src/components/PwCodeHomeNote'
import { PWCodeGoneNotice } from '../src/components/PWCodeEngine'
import { GoneSessions, goneLineFor, useGoneSessions } from '../src/code/GoneSessions'

const reply = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

describe('home on a cloud cluster', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); forgetCloudHomes() })

  it('is a path under home there, written with ~ or in full, unless home is on shared storage', () => {
    const c = { cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false }
    expect(underCloudHome(c, '~/studio')).toBe(true)
    expect(underCloudHome(c, '/home/ada/.activate-studio/indexes/x')).toBe(true)
    expect(underCloudHome(c, '/home/adam/x')).toBe(false)
    expect(underCloudHome(c, '/shared/ada/studio')).toBe(false)
    expect(underCloudHome({ ...c, homeShared: true }, '~/studio')).toBe(false)
    expect(underCloudHome({ ...c, cloud: false }, '~/studio')).toBe(false)
  })

  it('says what becomes of a folder on a cloud cluster\'s own disks, and offers one on its storage', () => {
    const c = { cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false, storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/ada' }] }
    expect(clusterDiskFate(c, '~/studio')).toBe('c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed.')
    expect(clusterDiskFate(c, '/sharde/ada/studio')).toBe('c1 is a cloud cluster: /sharde/ada/studio is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed.')
    expect(clusterDiskFate(c, '/shared/ada/studio')).toBe('')
    expect(clusterDiskFate(c, '/sharedx/a')).not.toBe('')
    expect(clusterDiskFate({ ...c, homeShared: true }, '~/studio')).toBe('')
    expect(clusterDiskFate({ ...c, cloud: false }, '/scratch/x')).toBe('')
    expect(storageFolderFor(c, 'papers')).toBe('/shared/ada/papers')
    expect(storageFolderFor({ ...c, storage: [] }, 'papers')).toBe('')
  })

  it('names what the button makes', () => {
    expect(makeLabel([], [], 'Index')).toBe('Index')
    expect(makeLabel(['/a'], [], 'Index')).toBe('Make the folder and index')
    expect(makeLabel(['/a', '/b'], ['/b'], 'Build the index')).toBe('Make the folders with sudo and build the index')
  })

  it('pw code\'s folders on the Studio\'s own cluster are noted, asked of the Studio\'s cluster', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      asked.push(String(input))
      return reply({ cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false, storage: [{ path: '/lustre', fs: 'lustre', kind: 'Lustre', folder: null }] })
    }))
    render(<PwCodeHomeNote />)
    expect(await screen.findByText('pw code folders are under home')).toBeInTheDocument()
    expect(document.body.textContent).toMatch(/c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed\. Lustre is mounted at \/lustre\./)
    expect(asked).toEqual(['/api/user-libraries/cloud-home'])
  })

  it('says where pw code works when it is on attached storage, and why', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({ cluster: 'c2', cloud: true, home: '/home/ada', homeShared: false,
      storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/ada' }], pwcode: { chat: '/shared/ada/studio-chat', agents: '/shared/ada/studio-agents' } })))
    render(<PwCodeHomeNote />)
    expect(await screen.findByText('pw code folders are on attached storage')).toBeInTheDocument()
    expect(document.body.textContent).toMatch(/pw code works in \/shared\/ada\/studio-chat on c2 where you have no My library there, and agents in \/shared\/ada\/studio-agents\. NFS at \/shared outlives c2, and home there can be lost when its nodes are replaced, as for maintenance\. A folder under home can still be chosen/)
  })
})

describe('a chat whose pw code session is gone', () => {
  afterEach(() => cleanup())
  it('says so in that chat until dismissed', async () => {
    render(<PWCodeGoneNotice conversationId="c1" />)
    const line = "This chat's pw code session is no longer on c2, and its folder /home/ada/studio-chat is gone. A new session started in /shared/ada/studio-chat, with this chat's earlier messages."
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'other', gone: 'not this one' } })) })
    expect(screen.queryByText('not this one')).toBeNull()
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'c1', session: 's1', gone: line } })) })
    expect(await screen.findByText(line)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(line)).toBeNull()
  })

  it('a chat whose view found its session gone says what its link keeps', () => {
    const said = "This chat's pw code session is no longer on c2. Send a message to go on in a new session, with this chat's earlier messages."
    render(<PWCodeGoneNotice conversationId="c1" said={said} />)
    expect(screen.getByText(said)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(said)).toBeNull()
  })

  const movedLine = "This chat now continues in the Studio's own pw code, since pw code in your terminal may be on another ACTIVATE platform. Earlier messages came along."
  const tones = () => document.querySelector('.pwcode-notice > div')?.className ?? ''

  it('one that is gone is a warning', () => {
    render(<PWCodeGoneNotice conversationId="c1" said="This chat's pw code session is no longer on c2." />)
    expect(screen.getByText('pw code session gone')).toBeInTheDocument()
    expect(document.querySelector('.pwcode-notice svg')).not.toBeNull()
    expect(tones()).toMatch(/warning/)
  })

  it('one whose chat only moved to the Studio\'s own pw code is a quiet note, said by its view or by a message', () => {
    render(<PWCodeGoneNotice conversationId="c1" said={movedLine} moved />)
    expect(screen.getByText(movedLine)).toBeInTheDocument()
    expect(screen.queryByText(/gone/i)).toBeNull()
    expect(document.querySelector('.pwcode-notice svg')).toBeNull()
    expect(tones()).not.toMatch(/warning|error/)
    cleanup()

    render(<PWCodeGoneNotice conversationId="c1" />)
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'c1', session: 's1', gone: movedLine, moved: true } })) })
    expect(screen.getByText(movedLine)).toBeInTheDocument()
    expect(screen.queryByText(/gone/i)).toBeNull()
  })

  it('a chat says it once: dismissed, its next message does not say it again, and another chat still does', () => {
    const { rerender } = render(<PWCodeGoneNotice conversationId="c1" said={movedLine} moved />)
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'c1', session: 's1', gone: movedLine, moved: true } })) })
    rerender(<PWCodeGoneNotice conversationId="c1" />)
    expect(screen.queryByText(movedLine)).toBeNull()
    rerender(<PWCodeGoneNotice conversationId="c2" said={movedLine} moved />)
    expect(screen.getByText(movedLine)).toBeInTheDocument()
    rerender(<PWCodeGoneNotice conversationId="c1" said={movedLine} moved />)
    expect(screen.queryByText(movedLine)).toBeNull()
  })
})

describe('sessions a machine no longer has', () => {
  afterEach(() => { cleanup(); vi.unstubAllGlobals() })
  const gone = [{ machineId: 'm1', machine: 'c2', line: '2 pw code sessions this Studio opened are no longer on c2.', sessionLine: 'This pw code session is no longer on c2.',
    sessions: [{ session: 'a' }, { session: 'b' }] }]
  it('are said above the Code page once a listing has come, until dismissed', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (u: string) => { asked.push(String(u)); return reply({ gone }) }))
    function Page({ listed }: { listed: unknown }) { return <GoneSessions gone={useGoneSessions(listed)} /> }
    const { rerender } = render(<Page listed={undefined} />)
    expect(asked).toEqual([])
    rerender(<Page listed={{ sessions: [] }} />)
    expect(await screen.findByText(gone[0].line, {}, { timeout: 3000 })).toBeInTheDocument()
    expect(asked).toEqual(['/api/code-page/gone'])
    expect(goneLineFor(gone, 'b')).toBe('This pw code session is no longer on c2.')
    expect(goneLineFor(gone, 'z')).toBe('')
  })
})

