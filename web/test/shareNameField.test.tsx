import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ShareNameField, forgetShareNames } from '../src/components/ShareNameField'
import { ShareDialog } from '../src/components/ShareDialog'

// The account or group a share names is offered from the cluster the share
// is on, as the viewer lists it there, with only their own groups; a typed
// name still goes, and a cluster that does not list its directory says so.
const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status, headers: { 'Content-Type': 'application/json' } })
const A = { cluster: 'cluster-a', users: [{ name: 'ada', full: 'Ada Example' }, { name: 'cy' }], groups: [{ name: 'team', mine: true }, { name: 'lab' }], partial: false }
const B = { cluster: 'cluster-b', users: [{ name: 'zed' }], groups: [], partial: false }
let asked: string[]
let answers: Record<string, Response | (() => Response)>
beforeEach(() => {
  forgetShareNames()
  asked = []
  answers = {}
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.startsWith('/api/user-libraries/share-names')) {
      asked.push(url)
      const q = url.split('?')[1]!
      const a = answers[q]
      return typeof a === 'function' ? a() : a ?? json({ error: 'no such cluster' }, 404)
    }
    if (url.includes('/shares') && (!init || init.method === 'GET')) return json({ shares: [], acl: true, fs: 'ext4', account: 'bob' })
    return json({})
  }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

const settle = () => act(async () => { await new Promise(r => setTimeout(r, 20)) })
// The list draws only the rows that fit its height, which jsdom measures as
// zero, so layout is given a size for the test.
const rect = Element.prototype.getBoundingClientRect
const sizes = ['offsetHeight', 'clientHeight', 'offsetWidth', 'clientWidth'] as const
beforeEach(() => {
  for (const k of sizes) Object.defineProperty(HTMLElement.prototype, k, { configurable: true, get: () => 400 })
  Element.prototype.getBoundingClientRect = () => ({ x: 0, y: 0, top: 0, left: 0, width: 400, height: 400, right: 400, bottom: 400, toJSON() {} }) as DOMRect
})
afterEach(() => {
  Element.prototype.getBoundingClientRect = rect
  for (const k of sizes) delete (HTMLElement.prototype as unknown as Record<string, unknown>)[k]
})
const open = async (label: string) => {
  const u = userEvent.setup()
  await u.click(screen.getByRole('combobox', { name: label }))
  if (!screen.queryAllByRole('option').length) await u.keyboard('{ArrowDown}')
}

describe('the name a share is for', () => {
  it('lists the cluster’s people, and takes a typed name', async () => {
    answers['cluster=cluster-a'] = json(A)
    const set = vi.fn()
    render(<ShareNameField by={{ cluster: 'cluster-a' }} kind="user" value="" onChange={set} label="Account" />)
    await settle()
    await open('Account')
    expect(await screen.findByRole('option', { name: /^ada/ })).toBeInTheDocument()
    expect(screen.getByText('Ada Example')).toBeInTheDocument()
    await userEvent.setup().click(screen.getByRole('option', { name: /^cy/ }))
    expect(set).toHaveBeenLastCalledWith('cy')
    fireEvent.change(screen.getByRole('combobox', { name: 'Account' }), { target: { value: 'someone-new' } })
    expect(set).toHaveBeenLastCalledWith('someone-new')
  })

  it('offers only the person’s own groups', async () => {
    answers['cluster=cluster-a'] = json(A)
    render(<ShareNameField by={{ cluster: 'cluster-a' }} kind="group" value="" onChange={() => {}} label="Group" />)
    await settle()
    await open('Group')
    const options = await screen.findAllByRole('option')
    expect(options.map(o => o.textContent)).toEqual(['team'])
  })

  it('says which are ACTIVATE groups, and why the others of theirs cannot be chosen', async () => {
    answers['cluster=cluster-a'] = json({
      ...A, groups: [{ name: 'research', mine: true, activate: { description: 'Shared research', members: 4 } }, { name: 'team', mine: true }],
      absent: [{ name: 'away', description: 'Elsewhere', members: 2, why: 'away is not a group on cluster-a.' }],
    })
    const set = vi.fn()
    render(<ShareNameField by={{ cluster: 'cluster-a' }} kind="group" value="" onChange={set} label="Group" />)
    await settle()
    await open('Group')
    const research = await screen.findByRole('option', { name: /^research/ })
    expect(research).toHaveTextContent('ACTIVATE')
    expect(research).toHaveTextContent('Shared research · 4 members')
    expect(screen.getByRole('option', { name: /^team/ })).not.toHaveTextContent('ACTIVATE')
    const away = screen.getByRole('option', { name: /^away/ })
    expect(away).toHaveAttribute('aria-disabled', 'true')
    expect(away).toHaveTextContent('away is not a group on cluster-a.')
    await userEvent.setup({ pointerEventsCheck: 0 }).click(away)
    expect(set).not.toHaveBeenCalled()
  })

  it('offers only the names of the cluster the share is on', async () => {
    answers['cluster=cluster-a'] = json(A)
    answers['cluster=cluster-b'] = json(B)
    const { rerender } = render(<ShareNameField by={{ cluster: 'cluster-a' }} kind="user" value="" onChange={() => {}} label="Account" />)
    await settle()
    rerender(<ShareNameField by={{ cluster: 'cluster-b' }} kind="user" value="" onChange={() => {}} label="Account" />)
    await settle()
    await open('Account')
    expect(await screen.findByRole('option', { name: /^zed/ })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: /^ada/ })).toBeNull()
    expect(asked).toEqual(['/api/user-libraries/share-names?cluster=cluster-a', '/api/user-libraries/share-names?cluster=cluster-b'])
  })

  it('says to type a name where the cluster lists only part of its directory, or could not be asked', async () => {
    answers['cluster=cluster-a'] = json({ cluster: 'cluster-a', users: [], groups: [], partial: true, why: 'This cluster did not list its accounts and groups, so type a name.' })
    const set = vi.fn()
    const { unmount } = render(<ShareNameField by={{ cluster: 'cluster-a' }} kind="user" value="" onChange={set} label="Account" />)
    await settle()
    expect(screen.getByText(/did not list its accounts and groups, so type a name/)).toBeInTheDocument()
    fireEvent.change(screen.getByRole('combobox', { name: 'Account' }), { target: { value: 'dana' } })
    expect(set).toHaveBeenLastCalledWith('dana')
    unmount()
    render(<ShareNameField by={{ cluster: 'cluster-x' }} kind="user" value="" onChange={() => {}} label="Account" />)
    await settle()
    expect(screen.getByText(/could not be listed \(no such cluster\), so type a name/)).toBeInTheDocument()
  })

  it('is what the Share dialog asks for, from the space’s own cluster', async () => {
    answers['library=space-studio'] = json(A)
    render(<ShareDialog open onClose={() => {}} library="space-studio" path="proj" />)
    await settle()
    await open('Account')
    expect(await screen.findByRole('option', { name: /^ada/ })).toBeInTheDocument()
    expect(asked).toEqual(['/api/user-libraries/share-names?library=space-studio'])
  })
})
