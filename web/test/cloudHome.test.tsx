import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { forgetCloudHomes, underCloudHome } from '../src/cloudHome'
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

  it('pw code\'s folders on the Studio\'s own cluster are noted, asked of the Studio\'s cluster', async () => {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      asked.push(String(input))
      return reply({ cluster: 'c1', cloud: true, home: '/home/ada', homeShared: false, storage: [{ path: '/lustre', fs: 'lustre', kind: 'Lustre', folder: null }] })
    }))
    render(<PwCodeHomeNote />)
    expect(await screen.findByText('pw code folders are under home')).toBeInTheDocument()
    expect(document.body.textContent).toMatch(/c1 is a cloud cluster: home there is kept when the cluster is stopped and started, and deleted when it is destroyed\. Lustre is mounted at \/lustre\./)
    expect(asked).toEqual(['/api/user-libraries/cloud-home'])
  })

  it('says where pw code works when it is on attached storage, and why', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => reply({ cluster: 'c2', cloud: true, home: '/home/ada', homeShared: false,
      storage: [{ path: '/shared', fs: 'nfs4', kind: 'NFS', folder: '/shared/ada' }], pwcode: { chat: '/shared/ada/studio-chat', agents: '/shared/ada/studio-agents' } })))
    render(<PwCodeHomeNote />)
    expect(await screen.findByText('pw code folders are on attached storage')).toBeInTheDocument()
    expect(document.body.textContent).toMatch(/pw code works in \/shared\/ada\/studio-chat on c2 where you have no My library there, and agents in \/shared\/ada\/studio-agents\. NFS at \/shared outlives c2, and home there is deleted when the cluster is destroyed\. A folder under home can still be chosen/)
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

