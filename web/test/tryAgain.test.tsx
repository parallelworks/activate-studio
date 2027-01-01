import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { forgetCloudHomes, useCloudHome, useMovePlans, useMyFolder } from '../src/cloudHome'
import { LibraryAccessSection } from '../src/components/LibraryAccess'
import { SharedWithMe } from '../src/components/SharedWithMe'
import { tellAnswered } from '../src/lastSearch'

// What the page asks by itself of a computer that refused the sign-in is
// not tried there, so each such ask has a way out: a Try again that asks
// as the person (one try), or an ask again once that library answers.

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const auto = (init?: RequestInit) => !!new Headers(init?.headers).get('X-Studio-Auto')

/** A computer that refuses the sign-in until put right: each ask of the
 *  person's while refused is a try there, and the page's own asks are
 *  told the refusal without one. */
function computer(answer: (url: string) => unknown, fails: (url: string) => unknown) {
  const s = { refused: true, tries: 0, asks: [] as { url: string; auto: boolean }[] }
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const a = auto(init)
    s.asks.push({ url, auto: a })
    if (!a && s.refused) s.tries++
    return s.refused ? reply(fails(url), fails(url) === null ? 502 : 200) : reply(answer(url))
  }))
  return s
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); forgetCloudHomes() })

describe('Try again', () => {
  it('on folders shared on a system that could not be checked tries it once, as the person', async () => {
    const said = 'c1 refused the sign-in.'
    const c = computer(
      () => ({ shares: [{ id: 's1', label: 'papers', folder: '/shared/bob/papers', from: 'bob', kind: 'user', name: 'ada', access: 'read', site: 'c1' }], unreached: [] }),
      () => ({ shares: [], unreached: [{ site: 'c1', name: 'c1', why: said }] }))
    const again = vi.fn()
    render(<SharedWithMe compact system="c1" onAdded={() => {}} onTryAgain={again} />)
    expect(await screen.findByText(/could not be checked/)).toBeInTheDocument()
    expect(c.tries).toBe(0)
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(c.asks).toHaveLength(2))
    expect(c.tries).toBe(1)
    expect(again).toHaveBeenCalledTimes(1)
    // Put right: the next Try again lists the folders.
    c.refused = false
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('papers')).toBeInTheDocument()
    expect(c.tries).toBe(1)
  })

  it('on what a library of one’s own shares tries its computer once, as the person', async () => {
    const c = computer(() => ({ shares: [{ id: 's1', path: 'papers', kind: 'user', name: 'bob', access: 'read', recipients: 1 }] }), () => null)
    render(<LibraryAccessSection id="u1" name="My library" who="You." shares onChanged={() => {}} />)
    expect(await screen.findByText(/could not be read/)).toBeInTheDocument()
    expect(c.tries).toBe(0)
    c.refused = false
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('list', { name: 'Shared from My library' })).toBeInTheDocument()
    expect(c.asks.map(a => a.auto)).toEqual([true, false])
  })

  it('in Add a library asks the suggested folder and the cluster’s home again, as the person', async () => {
    const c = computer(u => (u.includes('/space/folder') ? { folder: '/shared/ada/studio' } : { cluster: 'c1', cloud: true, home: '/home/ada' }), () => null)
    function Form() {
      const [round, setRound] = useState(0)
      const my = useMyFolder('c1', round)
      const home = useCloudHome('c1', round)
      return <><p>folder {my.folder || 'none'}</p><p>home {home?.home ?? 'none'}</p><button onClick={() => setRound(n => n + 1)}>again</button></>
    }
    render(<Form />)
    await waitFor(() => expect(c.asks).toHaveLength(2))
    expect(c.tries).toBe(0)
    c.refused = false
    fireEvent.click(screen.getByRole('button', { name: 'again' }))
    expect(await screen.findByText('folder /shared/ada/studio')).toBeInTheDocument()
    expect(await screen.findByText('home /home/ada')).toBeInTheDocument()
    expect(c.asks.slice(2).map(a => a.auto)).toEqual([false, false])
  })
})

describe('asked again once a library answers', () => {
  it('a move plan that could not be asked, for that library only, by the page', async () => {
    const c = computer(() => ({ index: '/shared/ada/ix', folder: null, why: null }), () => null)
    function Plans() {
      const plans = useMovePlans(['u1', 'u2'])
      return <p>{Object.keys(plans).sort().join(',') || 'none'}</p>
    }
    render(<Plans />)
    await waitFor(() => expect(c.asks).toHaveLength(2))
    c.refused = false
    act(() => tellAnswered(['docs']))
    await new Promise(r => setTimeout(r, 50))
    expect(c.asks).toHaveLength(2)
    act(() => tellAnswered(['u1']))
    expect(await screen.findByText('u1')).toBeInTheDocument()
    expect(c.asks.map(a => [a.url, a.auto])).toEqual([
      ['/api/user-libraries/u1/move', true], ['/api/user-libraries/u2/move', true], ['/api/user-libraries/u1/move', true]])
    expect(c.tries).toBe(0)
  })

  it('a cluster’s home that could not be asked, by the page', async () => {
    const c = computer(() => ({ cluster: 'c1', cloud: true, home: '/home/ada' }), () => null)
    function Home() {
      const home = useCloudHome('c1')
      return <p>home {home?.home ?? 'none'}</p>
    }
    render(<Home />)
    await waitFor(() => expect(c.asks).toHaveLength(1))
    c.refused = false
    act(() => tellAnswered(['u1']))
    expect(await screen.findByText('home /home/ada')).toBeInTheDocument()
    expect(c.asks.map(a => a.auto)).toEqual([true, true])
    expect(c.tries).toBe(0)
  })
})
