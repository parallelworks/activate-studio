import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { FolderShare, PublicLibrary } from '../src/api'
import { LibraryAccessSection } from '../src/components/LibraryAccess'
import { LibrarySwitch } from '../src/components/LibrarySwitch'

// An option picked with the keyboard is pressed as a PointerEvent, which
// jsdom does not have.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const EVERYONE = 'Everyone who signs in can read it. Administrators change files.'
afterEach(() => { vi.unstubAllGlobals() })

describe('a library card’s Access', () => {
  it('says who can open it, and no more to someone with nothing to set', () => {
    render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE} onChanged={() => {}} />)
    expect(screen.getByText(EVERYONE)).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByRole('combobox')).toBeNull()
  })

  it('an administrator’s choice of who may change files is saved at once, by the keyboard too', async () => {
    const save = vi.fn(async () => {})
    const changed = vi.fn()
    render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE} files={{ value: 'admins', save }} onChanged={changed} />)
    const select = screen.getByRole('combobox', { name: 'Who may change files in Notes' })
    expect(select).toHaveTextContent('Administrators only')
    const u = userEvent.setup()
    select.focus()
    await u.keyboard('{Enter}')
    await screen.findByRole('option', { name: 'Everyone adds; administrators change' })
    await u.keyboard('{ArrowUp}{Enter}')
    await waitFor(() => expect(changed).toHaveBeenCalled())
    expect(save.mock.calls).toEqual([['add']])
  })

  it('lists what is shared from a library of one’s own, and stops sharing it', async () => {
    let shares: Partial<FolderShare>[] = [
      { id: 's1', path: 'papers', kind: 'user', name: 'bob', access: 'read', recipients: 1 },
      { id: 's2', path: '', kind: 'group', name: 'lab', access: 'write', recipients: 0 },
    ]
    const deleted: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') { deleted.push(url); shares = shares.filter(s => !url.endsWith(s.id!)); return reply({ ok: true }) }
      return reply({ shares, acl: true, fs: 'ext4', account: 'ada' })
    }))
    const changed = vi.fn()
    render(<LibraryAccessSection id="u1" name="My library" who="You, and 1 person and 1 group you shared folders with." shares onChanged={changed} />)
    const list = await screen.findByRole('list', { name: 'Shared from My library' })
    expect(within(list).getAllByRole('listitem').map(i => i.textContent)).toEqual(['papers · bob · ReadStop sharing', 'All of it · Group lab · Read and writeStop sharing'])
    fireEvent.click(within(list).getByRole('button', { name: 'Stop sharing papers with bob' }))
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(1))
    expect(deleted).toEqual(['/api/user-libraries/u1/shares/s1'])
    expect(changed).toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Share My library…' }))
    expect(await screen.findByRole('dialog', { name: /Share/ })).toBeInTheDocument()
  })

  it('the Library’s picker says the same when it is pointed at or focused', async () => {
    const lib = (id: string, label: string, who?: string): PublicLibrary => ({
      id, label, primary: id === 'kb', writable: false, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false },
      access: { where: 'here', readAs: 'studio', write: false, index: 'built', ...(who ? { who } : {}) },
    })
    const { rerender } = render(<LibrarySwitch libraries={[lib('kb', 'Notes', EVERYONE), lib('b', 'Papers')]} />)
    fireEvent.focus(screen.getByRole('combobox', { name: /Library/ }))
    expect((await screen.findAllByText(EVERYONE)).length).toBeGreaterThan(0)
    const u = userEvent.setup()
    await u.click(screen.getByRole('combobox', { name: /Library/ }))
    expect(await screen.findByRole('option', { name: /^Notes/ })).toHaveAccessibleDescription(expect.stringContaining(EVERYONE))
    await u.keyboard('{Escape}')
    rerender(<LibrarySwitch libraries={[lib('kb', 'Notes'), lib('b', 'Papers')]} />)
    expect(screen.queryByText(EVERYONE)).toBeNull()
  })
})
