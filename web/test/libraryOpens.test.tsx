import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { LibraryAccessSection } from '../src/components/LibraryAccess'
import { changingText, opensNow, READ_FAILED, recheckText, restartPoll, whoLoses } from '../src/components/LibraryOpens'

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const EVERYONE = 'Everyone who signs in can read it. Administrators change files.'
const GOES = 'The folder is on overlay, a disk that goes with the container or the machine. When it goes, the index goes with it, and only administrators can open the library until you turn it on again or off. A folder on a disk that outlives it is better.'
const OFF = { on: false, state: 'off', inUse: false, restarts: false, tree: '/data/index/gufi/kb' }

/** The server: access as given, a check, and the last build. */
function stub(access: () => unknown, post?: (body: Record<string, unknown>) => Response) {
  const posts: Record<string, unknown>[] = []
  const asked: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    asked.push(String(url).split('?')[0])
    if (init?.method === 'POST') {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>
      posts.push(body)
      return post ? post(body) : reply({})
    }
    if (String(url).startsWith('/api/index/status')) return reply({ running: false, lastBuild: { id: 3, ms: 14 * 60 * 1000 } })
    return reply(access())
  }))
  return { posts, asked }
}

const card = (opens = true) => render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE}
  files={{ value: 'add', save: async () => {} }} opens={opens ? { running: false } : undefined} onChanged={() => {}} />)

afterEach(() => { vi.unstubAllGlobals() })

describe('the shared library’s card, Who can open it', () => {
  it('is not there for someone with nothing to set, nor asked about', () => {
    const { asked } = stub(() => OFF)
    render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE} onChanged={() => {}} />)
    expect(screen.queryByRole('combobox', { name: 'Who can open Notes' })).toBeNull()
    expect(asked).not.toContain('/api/index/access')
  })

  it('is not there for someone the server refuses', async () => {
    stub(() => ({ error: 'administrators' }))
    vi.mocked(fetch).mockImplementation(async () => reply({ error: 'administrators' }, 403))
    card()
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    expect(screen.queryByRole('combobox', { name: 'Who can open Notes' })).toBeNull()
  })

  it('says so where the setting cannot be read, with Retry, and is never shown as on', async () => {
    let fail = true
    stub(() => ({ ...OFF, on: true, state: 'on', inUse: true }))
    const real = vi.mocked(fetch).getMockImplementation()!
    vi.mocked(fetch).mockImplementation(async (url, init) =>
      fail && String(url).startsWith('/api/index/access') ? reply({ error: 'unavailable' }, 503) : real(url, init))
    card()
    expect(await screen.findByText(READ_FAILED)).toBeTruthy()
    expect(screen.queryByRole('combobox', { name: 'Who can open Notes' })).toBeNull()
    expect(screen.queryByText(/^On\./)).toBeNull()
    fail = false
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('combobox', { name: 'Who can open Notes' })).toBeTruthy()
    expect(screen.queryByText(READ_FAILED)).toBeNull()
  })

  it('a refusal shows nothing, not the line for a failed read', async () => {
    stub(() => OFF)
    vi.mocked(fetch).mockImplementation(async () => reply({ error: 'administrators' }, 403))
    card()
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    await new Promise(r => setTimeout(r, 20))
    expect(screen.queryByText(READ_FAILED)).toBeNull()
  })

  it('is off by default, marked Preview, and says nothing more', async () => {
    stub(() => OFF)
    card()
    const select = await screen.findByRole('combobox', { name: 'Who can open Notes' })
    expect(select).toHaveTextContent('Everyone who signs in')
    expect(screen.getByText('Preview')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText(/Not on yet|^On\./)).toBeNull()
  })

  it('says what happens before it is turned on, and turns it on with a place of its own, by the keyboard', async () => {
    let access: unknown = OFF
    const { posts } = stub(() => access, body => {
      if (body.confirm) { access = { ...OFF, on: true, place: '/shared/ix', moved: true }; return reply({ job: { id: 4 }, moves: true, restarts: false }) }
      return reply({ check: { tree: '/shared/ix/kb', reached: 'Only the accounts /shared lets in can get to it.', size: 2 * 1024 * 1024 * 1024,
        report: { folders: 40, open: 2, closed: 0, narrowed: 0, restricted: 3, shut: [{ path: 'projects/budget', users: ['ada'], groups: ['finance'] }] } } })
    })
    card()
    const u = userEvent.setup()
    const select = await screen.findByRole('combobox', { name: 'Who can open Notes' })
    select.focus()
    await u.keyboard('{Enter}')
    await u.click(await screen.findByRole('option', { name: 'Only people the folder permissions allow' }))
    const modal = await screen.findByRole('dialog')
    expect(within(modal).getByRole('button', { name: 'Check' })).toBeDisabled()
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    const what = await within(modal).findByRole('list', { name: 'What happens' })
    const top = [...what.querySelectorAll(':scope > li')]
    const lines = top.map(l => l.textContent)
    // What closes for everyone, by name, and what stays, first; then who
    // stops seeing which folders, the folders by name folded; what each
    // person needs; when.
    expect(lines[0]).toMatch(/^For everyone, administrators included: the assistant and piko stop reading Notes, and transfers, Query’s runs, the meaning map, .* close\. Only administrators change files\. Search, the Library, My library and other libraries stay open\. The assistant and piko go on without Notes: with their other libraries, or, for someone with none, with general answers and piko in their own folder\. Assistant chats begun before it is on do not go on, and piko chats from before answer only from what they hold; people start new ones\.$/)
    expect(lines[1]).toMatch(/^3 folders of the library are closed to some people\. They stop seeing them/)
    const which = top[1].querySelector('details')!
    expect(which.open).toBe(false)
    expect(which.querySelector('summary')!.textContent).toBe('Which')
    expect([...which.querySelectorAll('li')].map(l => l.textContent)).toEqual(['projects/budget: open to ada, group finance.', 'And 2 more folders.'])
    expect(lines[2]).toMatch(/login access to this cluster and their own ACTIVATE sign-in/)
    expect(lines[3]).toMatch(/^The last build took 14 minutes\. Until it is built again and in use, everything is as before\. Restart the Studio to use it: stop its server and start it again\./)
    expect(lines).toHaveLength(4)
    // The rest is folded under Details.
    const more = within(modal).getByText('Details').closest('details')!
    expect(more.open).toBe(false)
    expect(more).toHaveTextContent(/built again at \/shared\/ix\/kb\..*the one in use takes 2\.0 GB/)
    expect(more).toHaveTextContent('New folders and files get the access of the folder they are put in.')
    fireEvent.click(within(modal).getByRole('button', { name: 'Turn it on' }))
    expect(await screen.findByText(/^Not on yet\. .*everyone who signs in can still open every folder of the library, and the index is not synced\./)).toBeInTheDocument()
    expect(posts.filter(p => p.confirm)).toEqual([{ on: true, place: '/shared/ix', confirm: true }])
    // Saved, and waiting for the next start: no second choice meanwhile but off.
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).toHaveTextContent('Only people the folder permissions allow')
  })

  it('holds turning it on while the administrator cannot read the library as themselves', async () => {
    stub(() => OFF, () => reply({ check: { tree: '/shared/ix/kb', reached: 'Only the accounts /shared lets in can get to it.', size: 1,
      readCheck: 'Your account on here may not open the top of Notes.', report: { folders: 1, open: 0, closed: 0, narrowed: 0 } } }))
    card()
    const u = userEvent.setup()
    ;(await screen.findByRole('combobox', { name: 'Who can open Notes' })).focus()
    await u.keyboard('{Enter}')
    await screen.findByRole('option', { name: 'Only people the folder permissions allow' })
    await u.keyboard('{ArrowDown}{Enter}')
    const modal = await screen.findByRole('dialog', { name: 'Only people the folder permissions allow' })
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    const why = await within(modal).findByText(/^Your account on here may not open the top of Notes\. Turning it on waits until you can read it as yourself\.$/)
    expect(within(modal).getByRole('button', { name: 'Turn it on' })).toBeDisabled()
    // The greyed button's reason comes first in the dialog, before What happens.
    expect(why.compareDocumentPosition(within(modal).getByRole('list', { name: 'What happens' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('holds turning it on while the Studio\'s GUFI could be changed by another account, and says which', async () => {
    stub(() => OFF, () => reply({ check: { tree: '/shared/ix/kb', reached: 'Only the accounts /shared lets in can get to it.', size: 1,
      gufiWhy: 'Other accounts can change /opt/gufi/bin. The setting needs GUFI programs that only the Studio\'s account or root can change.', report: { folders: 1, open: 0, closed: 0, narrowed: 0 } } }))
    card()
    const u = userEvent.setup()
    ;(await screen.findByRole('combobox', { name: 'Who can open Notes' })).focus()
    await u.keyboard('{Enter}')
    await screen.findByRole('option', { name: 'Only people the folder permissions allow' })
    await u.keyboard('{ArrowDown}{Enter}')
    const modal = await screen.findByRole('dialog', { name: 'Only people the folder permissions allow' })
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    expect(await within(modal).findByText(/^Other accounts can change \/opt\/gufi\/bin\./)).toBeInTheDocument()
    expect(within(modal).getByText('It cannot be turned on with this GUFI')).toBeInTheDocument()
    expect(within(modal).getByRole('button', { name: 'Turn it on' })).toBeDisabled()
  })

  it('says while it is on that people have no GUFI to run, and what the read once the index was in use said', async () => {
    stub(() => ({ on: true, state: 'on', inUse: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 },
      gufi: 'the Studio\'s GUFI cannot be run by every account (not every account may pass /home/studio), and a copy that every account may run could not be made at /shared/ix/gufi-bin: no room',
      inUseCheck: 'Read as ada once this index was in use: Your account on teamcluster cannot read the top of Notes\'s index with GUFI. Nothing was closed for it.' }), () => reply({}))
    card()
    expect(await screen.findByText('People cannot read it as themselves now')).toBeInTheDocument()
    expect(screen.getByText(/is refused, with a sentence saying so, until people’s own accounts have a GUFI to run on its index: the Studio's GUFI cannot be run by every account .* could not be made at \/shared\/ix\/gufi-bin: no room$/)).toBeInTheDocument()
    expect(screen.getByText(/^Read as ada once this index was in use: .* Nothing was closed for it\.$/)).toBeInTheDocument()
  })

  it('says when protection is on, and that an older version needs it off first; turning it off says what happens', async () => {
    let access: unknown = { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } }
    const { posts } = stub(() => access, () => { access = { ...(access as object), on: false, moved: true }; return reply({ job: { id: 5 }, moves: true, restarts: true }) })
    card()
    expect(await screen.findByText(/^On\. Each person opens only the folders, and the part of the index, that their own account may open\. Parts of the Studio that do not yet read the library as the person are closed while this is on\.$/)).toBeInTheDocument()
    expect(screen.getByText(/To go back to a version of the Studio from before this setting, turn it off first\./)).toBeInTheDocument()
    const u = userEvent.setup()
    screen.getByRole('combobox', { name: 'Who can open Notes' }).focus()
    await u.keyboard('{Enter}')
    await u.click(await screen.findByRole('option', { name: 'Everyone who signs in' }))
    const modal = await screen.findByRole('dialog')
    expect(modal).toHaveTextContent(/A version of the Studio from before this setting needs it turned off first\./)
    fireEvent.click(within(modal).getByRole('button', { name: 'Turn it off' }))
    expect(await screen.findByText(/^Being turned off\. .*The Studio restarts by itself/)).toBeInTheDocument()
    expect(posts).toEqual([{ on: false, place: '', confirm: true }])
  })

  it('a pass that could not finish: says what brings it back, a sync asked for or the next one', async () => {
    const on = { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', failed: 'permission denied', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } }
    stub(() => ({ ...on, byHand: true }))
    const { unmount } = card()
    expect(await screen.findByText(/until one can: permission denied Syncs run only when asked: once the cause is gone, start one with Sync now\./)).toBeInTheDocument()
    unmount()
    stub(() => on)
    card()
    expect(await screen.findByText(/until one can: permission denied The next sync tries again by itself\./)).toBeInTheDocument()
  })

  it('says when whether it is on cannot be read, what it closed, and turns it off from there, which builds the index', async () => {
    let access: unknown = { on: false, state: 'notKnown', inUse: false, unknown: 'index-access.json cannot be read', tree: '/data/index/gufi/kb', closed: ['/data/index/gufi/kb'], unread: true, restarts: true }
    const { posts } = stub(() => access, () => { access = { ...(access as object), moved: true }; return reply({ job: { id: 6 }, moves: true, restarts: true }) })
    card()
    expect(await screen.findByText(/cannot be read, so only administrators can open it, and its index is not built or synced\. Turning it off builds the index again .*\/data\/index\/gufi\/kb is closed to other accounts.*remove it by hand\. index-access\.json cannot be read/)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Turn it off…' }))
    const modal = await screen.findByRole('dialog')
    expect(modal).toHaveTextContent(/Which index was in use cannot be told, so the index is built again without the folders’ permissions/)
    fireEvent.click(within(modal).getByRole('button', { name: 'Turn it off' }))
    expect(await screen.findByText(/^Being turned off\. .*only administrators can open the library\. The Studio restarts by itself/)).toBeInTheDocument()
    expect(posts).toEqual([{ on: false, place: '', confirm: true }])
  })

  it('says when the setting was made for another main folder, and removes what it left', async () => {
    let access: unknown = { ...OFF, other: { root: '/data/kb', tree: '/shared/ix/kb' } }
    const { posts } = stub(() => access, () => { access = OFF; return reply(OFF) })
    card()
    expect(await screen.findByText(/made for \/data\/kb, the main folder before, so it is off for this one\. That folder’s index at \/shared\/ix\/kb stays closed/)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Remove it…' }))
    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove it' }))
    await waitFor(() => expect(posts).toEqual([{ removeOther: true }]))
    await waitFor(() => expect(screen.queryByText(/main folder before/)).toBeNull())
  })

  it('words each state, and who loses sight of what', () => {
    expect(opensNow({ on: false, state: 'off', tree: '' }).tone).toBeNull()
    expect(opensNow({ on: true, state: 'off', inUse: false, tree: '' }).text).toMatch(/^Not on yet/)
    expect(opensNow({ on: true, state: 'on', inUse: true, tree: '' }).text).toMatch(/^On\./)
    expect(opensNow({ on: false, state: 'on', inUse: true, tree: '' }).text).toMatch(/^Being turned off/)
    expect(whoLoses({ folders: 3, open: 0, closed: 0, narrowed: 0, restricted: 0 })).toEqual([expect.stringMatching(/no one loses sight/)])
    expect(whoLoses({ folders: 3, open: 0, closed: 0, narrowed: 0, restricted: 1, shut: [{ path: '', users: [] }] })).toEqual([
      expect.stringMatching(/^1 folder of the library is closed to some people\. They stop seeing it, and what is in it/), 'The top folder: open to no one but its owner.'])
    // Cut at the first few, nearest the top: the rest is counted.
    expect(whoLoses({ folders: 9, open: 0, closed: 0, narrowed: 0, restricted: 7, shut: [{ path: 'a', users: ['ada'] }, { path: 'b', groups: ['lab'] }] })).toEqual([
      expect.stringMatching(/^7 folders/), 'a: open to ada.', 'b: open to group lab.', 'And 5 more folders.'])
    expect(whoLoses({ folders: 9, open: 0, closed: 0, narrowed: 0, restricted: 2, shut: [{ path: 'a', users: ['ada'] }, { path: 'b/c', users: ['bo'] }] })).toEqual([
      expect.stringMatching(/^2 folders/), 'a: open to ada.', 'b/c: open to bo.'])
    // Not known is not open to everyone.
    expect(whoLoses(undefined)).toEqual([expect.stringMatching(/^There is no index yet, so who may open which folder is not known/)])
    expect(whoLoses({ folders: 3, open: 0, closed: 2, unlisted: 2, narrowed: 0, restricted: 0 })).toEqual([
      expect.stringMatching(/^For 2 folders, who may open them is not known: it cannot be read, or the access list is longer than the index can carry\. They are closed to everyone but the Studio’s account/)])
  })
})

describe('the card when it is not known for a reason it can name', () => {
  const NK = { on: false, state: 'notKnown', inUse: false, restarts: true, tree: '/data/index/gufi/kb', closed: ['/shared/ix/kb'] }

  it('a record that cannot be written: says why, and Turn it on is not offered', async () => {
    stub(() => ({ ...NK, required: true, canTurnOn: true, closed: [] }), () => reply({ check: { tree: '/shared/ix/kb', reached: 'x', recordWhy: 'The folder /home/studio/.config cannot be written.', report: { folders: 4, open: 0, closed: 0, narrowed: 0 } } }))
    card()
    fireEvent.click(await screen.findByRole('button', { name: 'Turn it on…' }))
    const modal = await screen.findByRole('dialog', { name: 'Only people the folder permissions allow' })
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    expect(await within(modal).findByText(/It cannot be turned on: the record of this setting.*cannot be written\. The folder \/home\/studio\/\.config cannot be written\./)).toBeInTheDocument()
    expect(within(modal).getByRole('button', { name: 'Turn it on' })).toBeDisabled()
  })

  it('the setting lost with the Studio’s data: says so, and turns it on again or off', async () => {
    let access: unknown = { ...NK, lost: true, canTurnOn: true, unknown: 'the setting was on for this library' }
    const { posts } = stub(() => access, body => {
      if (body.confirm) { access = { ...NK, on: true, lost: true, moved: true, place: '/shared/ix' }; return reply({ job: { id: 7 }, moves: true, restarts: true }) }
      return reply({ check: { tree: '/shared/ix/kb-2', reached: 'Only the accounts /shared lets in can get to it.', fileSystem: 'nfs4, mounted at /shared', report: { folders: 4, open: 0, closed: 0, narrowed: 0 } } })
    })
    card()
    expect(await screen.findByText(/^The setting was on for this library, and the Studio’s data folder no longer holds it.*only administrators can open the library, and its index is not built or synced, until you turn it on again or off\./)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn it off…' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Turn it on again…' }))
    const modal = await screen.findByRole('dialog', { name: 'Only people the folder permissions allow' })
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    expect(await within(modal).findByText('The folder is on nfs4, mounted at /shared.')).toBeInTheDocument()
    fireEvent.click(within(modal).getByRole('button', { name: 'Turn it on' }))
    expect(await screen.findByText(/^On from the next start: the index has been built again/)).toBeInTheDocument()
    expect(posts.filter(p => p.confirm)).toEqual([{ on: true, place: '/shared/ix', confirm: true }])
  })

  it('a library that looks moved: offers the same library, moved, beside turning it off, with the check first', async () => {
    let access: unknown = { ...NK, movedFrom: '/data/old-kb', unknown: 'the folder the setting was made for, /data/old-kb, is not there' }
    const { posts } = stub(() => access, body => {
      if (!body.confirm) return reply({ from: '/data/old-kb', check: { tree: '/shared/ix/kb-2', size: 2048, reached: 'Every account on this system can get to it.', report: { folders: 4, open: 0, closed: 0, narrowed: 0, restricted: 0 } } })
      access = { ...NK, on: true, moved: true, movedFrom: '/data/old-kb' }
      return reply({ job: { id: 8 }, moves: true, restarts: false })
    })
    card()
    expect(await screen.findByText(/^The setting was made for \/data\/old-kb, and the main folder is now another: the library looks moved/)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Turn it off…' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'This is the same library, moved…' }))
    const modal = await screen.findByRole('dialog', { name: 'The same library, moved' })
    expect(modal).toHaveTextContent(/beside the index of \/data\/old-kb, which is removed once the new one is in use/)
    // What a copy made without its permissions would open, before asking.
    expect(await within(modal).findByText(/Every folder of the library is open to everyone who signs in/)).toBeInTheDocument()
    expect(modal).toHaveTextContent(/A copy made without the folders’ permissions opens as it is now/)
    expect(modal).toHaveTextContent('/shared/ix/kb-2')
    expect(posts).toEqual([{ moved: true }])
    fireEvent.click(within(modal).getByRole('button', { name: 'Build it again' }))
    expect(await screen.findByText(/^On from the next start/)).toBeInTheDocument()
    expect(posts).toEqual([{ moved: true }, { moved: true, confirm: true }])
  })

  it('a copy that keeps none of the closed folders: says so first, with both counts, and needs a second yes', async () => {
    const opens = 'The index from before the library moved kept 3 folders from some accounts, and the folder it is in now keeps none from anyone: a copy made without its folders’ permissions, built again, opens all of it to everyone who signs in.'
    let access: unknown = { ...NK, movedFrom: '/data/old-kb', unknown: 'the folder the setting was made for, /data/old-kb, is not there' }
    const { posts } = stub(() => access, body => {
      if (!body.confirm) return reply({ from: '/data/old-kb', check: { tree: '/shared/ix/kb-2', size: 2048, closedBefore: 3, closedNow: 0, opens, report: { folders: 4, open: 0, closed: 0, narrowed: 0, restricted: 0 } } })
      access = { ...NK, on: true, moved: true, movedFrom: '/data/old-kb' }
      return reply({ job: { id: 9 }, moves: true, restarts: false })
    })
    card()
    fireEvent.click(await screen.findByRole('button', { name: 'This is the same library, moved…' }))
    const modal = await screen.findByRole('dialog', { name: 'The same library, moved' })
    expect(await within(modal).findByText(opens)).toBeInTheDocument()
    fireEvent.click(within(modal).getByRole('button', { name: 'Build it again' }))
    expect(await within(modal).findByText(/Confirm again to build it all the same\.$/)).toBeInTheDocument()
    expect(posts).toEqual([{ moved: true }])
    fireEvent.click(within(modal).getByRole('button', { name: 'Build it again all the same' }))
    expect(await screen.findByText(/^On from the next start/)).toBeInTheDocument()
    expect(posts).toEqual([{ moved: true }, { moved: true, confirm: true, confirmOpens: true }])
  })

  it('where INDEX_BASE has a disk of its own, says what a start without it does before the button, and the one press is the yes', async () => {
    const mount = 'INDEX_BASE (/data/ix) is on a disk of its own, mounted at /data. A start without that disk cannot tell the setting was on, so everyone who signs in opens the whole library. Launched with STUDIO_FOLDER_PERMISSIONS=required, it stays closed instead.'
    let access: unknown = OFF
    const { posts } = stub(() => access, body => {
      if (body.confirm) { access = { ...OFF, on: true, place: '/shared/ix', moved: true }; return reply({ job: { id: 4 }, moves: true, restarts: false }) }
      return reply({ check: { tree: '/shared/ix/kb', reached: 'Every account on this system can get to it.', size: 1024, mount, goes: GOES, report: { folders: 4, open: 0, closed: 0, narrowed: 0, restricted: 0 } } })
    })
    card()
    const u = userEvent.setup()
    const select = await screen.findByRole('combobox', { name: 'Who can open Notes' })
    select.focus()
    await u.keyboard('{Enter}')
    await u.click(await screen.findByRole('option', { name: 'Only people the folder permissions allow' }))
    const modal = await screen.findByRole('dialog')
    fireEvent.change(within(modal).getByLabelText(/Folder to keep the index in/), { target: { value: '/shared/ix' } })
    fireEvent.click(within(modal).getByRole('button', { name: 'Check' }))
    const what = await within(modal).findByRole('list', { name: 'What happens' })
    await within(what).findByText(/^If the Studio starts without this disk:/)
    const lines = [...what.querySelectorAll(':scope > li')]
    // The warnings the press says yes to are the second lines of What
    // happens, before the folder field, and not folded away.
    expect(lines[1].textContent).toBe(`If the Studio starts without this disk: ${mount}`)
    expect(lines[2].textContent).toBe(GOES)
    const field = within(modal).getByLabelText(/Folder to keep the index in/)
    expect(lines[1].compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(lines[1].closest('details')).toBeNull()
    expect(within(modal).queryByText(/Confirm again/)).toBeNull()
    fireEvent.click(within(modal).getByRole('button', { name: 'Turn it on' }))
    expect(await screen.findByText(/^Not on yet\./)).toBeInTheDocument()
    expect(posts.filter(p => p.confirm)).toEqual([{ on: true, place: '/shared/ix', confirm: true, confirmMount: true }])
  })

  it('a record of this INDEX_BASE and library on another disk: a warning, first on the card', async () => {
    const gone = 'The setting was on for this library at /data/ix, on another disk than the one there now, as when the Studio starts before that disk is mounted or with another disk in its place. It cannot be told from another Studio at the same path, so it is off here, and everyone who signs in can open the library now.'
    stub(() => ({ ...OFF, diskGone: [gone] }))
    card()
    const warning = await screen.findByText(gone)
    const select = screen.getByRole('combobox', { name: 'Who can open Notes' })
    // Before the choice itself.
    expect(warning.compareDocumentPosition(select) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(select).not.toBeDisabled()
  })

  it('Keep it off, beside the warning, saves off and ends it', async () => {
    const gone = 'Everyone who signs in can open the library now. The setting was on for this library at /data/ix, on another disk than the one there now.'
    let access: unknown = { ...OFF, diskGone: [gone] }
    const { posts } = stub(() => access, body => {
      if (body.keepOff) { access = { ...OFF, elsewhere: ['The setting was on for this library at /data/ix on another disk.'] }; return reply(access) }
      return reply({})
    })
    card()
    expect(await screen.findByText(gone)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Keep it off' }))
    expect(await screen.findByText('The setting was on for this library at /data/ix on another disk.')).toBeInTheDocument()
    expect(screen.queryByText(gone)).toBeNull()
    expect(posts).toEqual([{ keepOff: true }])
  })

  it('says while a start looks in every database of the index', async () => {
    const looking = "The Studio is looking in every database of the index for what GUFI's rollup writes, as at a start that has no note of them; until it is done, only administrators can open the library."
    stub(() => ({ ...OFF, on: true, state: 'on', inUse: true, looking }))
    card()
    expect(await screen.findByText(looking)).toBeInTheDocument()
  })

  it('names a record of the setting made for another index, which decides nothing here', async () => {
    stub(() => ({ ...OFF, elsewhere: ['The setting was on for this library in another index, at /old/ix on hostb. It decides nothing for this Studio, whose own setting is kept in INDEX_BASE.'] }))
    card()
    expect(await screen.findByText(/^The setting was on for this library in another index, at \/old\/ix on hostb\./)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).not.toBeDisabled()
  })

  it('a place whose disk is not there: says to restart once it is, and checks again', async () => {
    let answer = { state: 'notKnown', why: '/mnt/ix is not there' }
    const { posts } = stub(() => ({ ...NK, placeMissing: true, unknown: 'the index’s place /mnt/ix is not there' }), () => reply({ recheck: answer }))
    card()
    expect(await screen.findByText(/^The folder the index is kept in is not there\. If its disk was not there \(mounted\) when the Studio started, restart the Studio once it is\./)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Still not known: /mnt/ix is not there')
    answer = { state: 'on', why: '' }
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(/^A start would find it on now\. Restart the Studio to use it/))
    expect(posts).toEqual([{ recheck: true }, { recheck: true }])
  })

  it('launched asking for it: says so, and it can be chosen; turned off on the page, still says what the launch asks', async () => {
    stub(() => ({ ...NK, required: true, canTurnOn: true, closed: [] }))
    const { unmount } = card()
    expect(await screen.findByText(/^The Studio was launched asking that the library open only to the people its folder permissions allow, and that is not on yet\./)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Who can open Notes' })).not.toBeDisabled()
    expect(screen.getByRole('button', { name: 'Turn it on…' })).toBeInTheDocument()
    unmount()
    vi.unstubAllGlobals()
    stub(() => ({ ...OFF, required: true }))
    card()
    expect(await screen.findByText(/launched asking that the library open only to the people its folder permissions allow\. An administrator turned that off here\./)).toBeInTheDocument()
  })

  it('launched asking for it with a setting that cannot be read: says why, and offers no Turn it on, only Turn it off', async () => {
    const why = '/data/index/index-access.json cannot be read: open /data/index/index-access.json: permission denied'
    stub(() => ({ ...NK, required: true, canTurnOn: false, unread: true, unknown: why, closed: [] }))
    card()
    expect(await screen.findByText(new RegExp(`As the setting itself cannot be read.*${why.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`))).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn it on…' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Turn it off…' })).toBeInTheDocument()
  })

  it('built again because its record of what it read is not its own, and a tree waiting for its disk', async () => {
    expect(opensNow({ ...NK, rebuild: true } as never).text).toMatch(/is being built again whole with the folders’ permissions, and is on from the start after that/)
    expect(opensNow({ ...NK, rebuild: true, on: true, moved: true } as never).text).toMatch(/^On from the next start/)
    expect(recheckText({ state: 'off', restarts: true })).toMatch(/The Studio restarts to use it/)
    // Where it cannot restart itself, the steps the server names; the apps
    // restart it themselves, so none says to quit the app.
    expect(recheckText({ state: 'on', restarts: false, restartBy: 'workflow' })).toBe('A start would find it on now. Restart the Studio to use it: stop it and start it again from its workflow.')
    expect(recheckText({ state: 'off', restarts: false, restartBy: 'server' })).toBe('A start would find it off now. Restart the Studio to use it: stop its server and start it again.')
    expect(recheckText({ state: 'off', restarts: false })).not.toMatch(/quit/)
    stub(() => ({ ...OFF, awaited: '/mnt/ix/kb' }))
    card()
    expect(await screen.findByText(/is not there now, as when its disk is not mounted\. It is closed and removed at the first start that finds it\./)).toBeInTheDocument()
  })

  it('says when the record kept apart cannot be read or written, and the setting holds', async () => {
    stub(() => ({ ...OFF, recordWhy: 'The record of the setting outside INDEX_BASE could not be written again.' }))
    card()
    expect(await screen.findByText(/The setting holds, but its record kept apart from the Studio’s data/)).toBeInTheDocument()
    expect(screen.getByText(/could not be written again/)).toBeInTheDocument()
  })
})

describe('the card while a change is built, and the restart after', () => {
  it('while it is turned on, shows what was chosen, Being turned on, and that the Studio restarts by itself after', async () => {
    stub(() => ({ ...OFF, restarts: true, changing: 'on' }))
    render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE} files={{ value: 'add', save: async () => {} }} opens={{ running: true }} onChanged={() => {}} />)
    const select = await screen.findByRole('combobox', { name: 'Who can open Notes' })
    expect(select).toHaveTextContent('Only people the folder permissions allow')
    expect(select).toBeDisabled()
    expect(screen.getByText(/^Being turned on\. The index is being built with the folders’ permissions\. The Studio restarts by itself once it is built\. Until then everything is as before\.$/)).toBeInTheDocument()
    expect(screen.queryByText(/Wait for indexing to finish/)).toBeNull()
  })

  it('while it is turned off, the same', async () => {
    stub(() => ({ on: true, state: 'on', inUse: true, restarts: true, tree: '/shared/ix/kb', changing: 'off' }))
    render(<LibraryAccessSection id="kb" name="Notes" who={EVERYONE} opens={{ running: true }} onChanged={() => {}} />)
    const select = await screen.findByRole('combobox', { name: 'Who can open Notes' })
    expect(select).toHaveTextContent('Everyone who signs in')
    expect(screen.getByText(/^Being turned off\. The index is being built again without the folders’ permissions\. The Studio restarts by itself once it is built\./)).toBeInTheDocument()
    expect(screen.queryByText(/^On\./)).toBeNull()
  })

  it('the restart: says the Studio is restarting, reads again by itself, and is on after, never the line for a failed read', async () => {
    restartPoll.ms = 20
    let phase = 0
    const waiting = { ...OFF, on: true, restarts: true, place: '/shared/ix', moved: true }
    stub(() => waiting)
    const real = vi.mocked(fetch).getMockImplementation()!
    vi.mocked(fetch).mockImplementation(async (url, init) => {
      if (!String(url).startsWith('/api/index/access')) return real(url, init)
      phase++
      if (phase === 1) return reply(waiting)
      if (phase < 4) throw new TypeError('Failed to fetch')
      return reply({ on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } })
    })
    card()
    expect(await screen.findByText(/^Not on yet\./)).toBeInTheDocument()
    expect(await screen.findByText(/^The Studio is restarting to put it in use\./)).toBeInTheDocument()
    expect(screen.queryByText(READ_FAILED)).toBeNull()
    expect(await screen.findByText(/^On\. Each person opens only the folders/)).toBeInTheDocument()
    expect(screen.queryByText(/restarting/)).toBeNull()
    restartPoll.ms = 3000
  })

  it('built, before the Studio restarts: says it is restarting, reads again by itself until it is on, and has the page read the library again', async () => {
    restartPoll.ms = 20
    let n = 0
    stub(() => (++n < 4 ? { ...OFF, restarts: true, changing: 'on' } : { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } }))
    const changed = vi.fn()
    const at = (running: boolean) => <LibraryAccessSection id="kb" name="Notes" who={EVERYONE} opens={{ running }} onChanged={changed} />
    const { rerender } = render(at(false))
    // Not seen building yet: being turned on, not built.
    expect(await screen.findByText(/^Being turned on\./)).toBeInTheDocument()
    rerender(at(true))
    rerender(at(false))
    expect(await screen.findByText('Built with the folders’ permissions. The Studio is restarting to put it in use.')).toBeInTheDocument()
    expect(await screen.findByText(/^On\./)).toBeInTheDocument()
    expect(changed).toHaveBeenCalled()
    restartPoll.ms = 3000
  })

  it('a restart that does not come back in the usual time: the line for a failed read, with Retry', async () => {
    restartPoll.ms = 10
    restartPoll.giveUpMs = 60
    let first = true
    const waiting = { ...OFF, on: true, restarts: true, place: '/shared/ix', moved: true }
    stub(() => waiting)
    const real = vi.mocked(fetch).getMockImplementation()!
    vi.mocked(fetch).mockImplementation(async (url, init) => {
      if (!String(url).startsWith('/api/index/access')) return real(url, init)
      if (first) { first = false; return reply(waiting) }
      return reply({ error: 'bad gateway' }, 502)
    })
    card()
    expect(await screen.findByText(/^The Studio is restarting/)).toBeInTheDocument()
    expect(await screen.findByText(READ_FAILED, {}, { timeout: 2000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    restartPoll.ms = 3000
    restartPoll.giveUpMs = 120_000
  })

  it('not known, turning it on or off says only administrators open the library until then, in the dialog and while it builds', async () => {
    stub(() => ({ on: false, state: 'notKnown', inUse: false, restarts: true, tree: '/data/index/gufi/kb', lost: true, canTurnOn: true }))
    card()
    fireEvent.click(await screen.findByRole('button', { name: 'Turn it on again…' }))
    const modal = await screen.findByRole('dialog')
    const lines = [...within(modal).getByRole('list', { name: 'What happens' }).querySelectorAll(':scope > li')].map(l => l.textContent)
    expect(lines[lines.length - 1]).toMatch(/Until it is built again and in use, only administrators can open the library\./)
    expect(changingText({ on: false, state: 'notKnown', tree: '', restarts: true, changing: 'on' })).toBe('Being turned on. The index is being built with the folders’ permissions. The Studio restarts by itself once it is built. Until then, only administrators can open the library.')
    expect(changingText({ on: true, state: 'notKnown', tree: '', restarts: true, changing: 'off' })).toMatch(/^Being turned off\. .* Until then, only administrators can open the library\.$/)
  })

  it('while the start checks the index, the state line says it is on once the check is done, not in green', () => {
    const v = opensNow({ on: true, state: 'on', inUse: true, tree: '', looking: 'The Studio is checking the index as it starts.' })
    expect(v.tone).toBe('info')
    expect(v.text).toMatch(/^On, from when the check above is done/)
  })

  it('the read once it is in use: tells the administrator it waits for that it is them, and says so while it is read, reading again until it is done', async () => {
    restartPoll.ms = 20
    let n = 0
    const on = { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } }
    stub(() => (++n === 1 ? { ...on, inUseWaits: 'ada', inUseWaitsYou: true } : n < 4 ? { ...on, inUseReading: 'ada' } : on))
    const { unmount } = card()
    expect(await screen.findByText(/^The library is read once more as you, to check that it opens to you, once your ACTIVATE sign-in is back/)).toBeInTheDocument()
    expect(screen.queryByText(/next opens the Studio/)).toBeNull()
    unmount()
    card()
    expect(await screen.findByText('The library is being read once more as ada, to check that it opens to them.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText(/being read once more/)).toBeNull())
    restartPoll.ms = 3000
  })

  it('the read once it is in use: waits for the administrator’s sign-in, says so, and Check again reads it as you now', async () => {
    let access: Record<string, unknown> = { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 }, inUseWaits: 'ada' }
    const { posts } = stub(() => access, () => {
      access = { ...access, inUseWaits: undefined, inUseCheck: 'Read as eve once this index was in use: Your account cannot read the top. Nothing was closed for it.' }
      return reply(access)
    })
    card()
    expect(await screen.findByText(/^The library is read once more as ada, to check that it opens to them, when ada next opens the Studio\./)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText(/^Read as eve once this index was in use:/)).toBeInTheDocument()
    expect(posts).toEqual([{ readAgain: true }])
    // Wherever that warning stands, Check again is beside it.
    expect(screen.getByRole('button', { name: 'Check again' })).toBeInTheDocument()
  })
})

describe('who may change files, while the library follows its folders’ permissions', () => {
  it('shows Administrators only, and cannot be changed; the earlier choice is back once it is off', async () => {
    let access: unknown = { on: true, state: 'on', inUse: true, restarts: true, place: '/shared/ix', tree: '/shared/ix/kb', report: { folders: 9, open: 0, closed: 0, narrowed: 0 } }
    stub(() => access)
    const { unmount } = card()
    await screen.findByText(/^On\./)
    const files = screen.getByRole('combobox', { name: 'Who may change files in Notes' })
    expect(files).toHaveTextContent('Administrators only')
    expect(files).toBeDisabled()
    expect(screen.getByText(/^While Notes follows its folders’ permissions, only administrators change files\. The choice here, Everyone adds; administrators change, is back once that is off\.$/)).toBeInTheDocument()
    unmount()
    access = { ...OFF, state: 'notKnown', unknown: 'the record cannot be read' }
    const second = card()
    await screen.findByRole('combobox', { name: 'Who can open Notes' })
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Who may change files in Notes' })).toBeDisabled())
    second.unmount()
    access = OFF
    card()
    await screen.findByRole('combobox', { name: 'Who can open Notes' })
    const back = screen.getByRole('combobox', { name: 'Who may change files in Notes' })
    expect(back).toHaveTextContent('Everyone adds; administrators change')
    expect(back).not.toBeDisabled()
  })
})
