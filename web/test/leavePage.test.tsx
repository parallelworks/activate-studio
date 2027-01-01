import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useRef, useState } from 'react'
import { api } from '../src/api'
import { TextConflict } from '../src/textFiles'
import { useEditSession } from '../src/components/EditSession'
import { ServerSection } from '../src/components/ServerSection'
import { holdUnsaved, leavePage, unsavedPath, whenSaved } from '../src/unsaved'
import { reloadOntoNewest } from '../src/shellWorker'
import { ReopenApp } from '../src/components/ReopenApp'

/** A file being edited, as the Library's text editor holds it. */
function Editing({ path = 'notes/plan.md' }: { path?: string } = {}) {
  const text = useRef('old')
  const [shown, setShown] = useState('old')
  const root = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(true)
  const s = useEditSession({
    path, name: 'plan.md', version: 'v1', initial: 'old',
    value: () => text.current, toFile: v => v, root,
    onClose: () => setOpen(false), onSaved: () => {}, onCopied: () => {},
  })
  if (!open) return <p>closed</p>
  return (
    <div ref={root}>
      <textarea aria-label="text" value={shown} onChange={e => { text.current = e.target.value; setShown(e.target.value); s.changed() }} />
      {s.dialogs}
    </div>
  )
}

const typeInto = (words: string) => fireEvent.change(screen.getByRole('textbox', { name: 'text' }), { target: { value: words } })
const asked = () => screen.findByRole('alertdialog', { name: 'Save your changes?' })

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

/** The Studio as Settings, General, Server reads it, counting what is posted. */
// over.held: the Studio at the new port answers only once it resolves.
function server(over: { portReply?: Record<string, unknown>; held?: Promise<void> } = {}) {
  const s = { posts: [] as unknown[], noCors: [] as string[] }
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (init?.mode === 'no-cors') {
      s.noCors.push(url)
      await over.held
      return new Response(null, { status: 200 })
    }
    if (url === '/api/setup/status') return reply({ firstRun: false, standalone: true, canRestart: true, launcher: true, port: 4180, portNext: null })
    if (url === '/api/setup/port') { s.posts.push(JSON.parse(String(init?.body))); return reply(over.portReply ?? { saved: true, restarting: true, port: 4190 }) }
    return reply({})
  }))
  return s
}

async function pressSaveAndRestart() {
  const box = await screen.findByRole('textbox', { name: 'Port' })
  fireEvent.change(box, { target: { value: '4190' } })
  fireEvent.blur(box)
  fireEvent.click(screen.getByRole('button', { name: 'Save and restart' }))
}

let saves: ReturnType<typeof vi.spyOn>
beforeEach(() => {
  saves = vi.spyOn(api, 'saveText').mockImplementation(async (_p, text) => ({ version: `v-${text}` }) as never)
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  delete (window as { webkit?: unknown }).webkit
})

describe('leavePage and whenSaved', () => {
  it('go on at once with nothing unsaved, and otherwise only once it is saved or discarded', async () => {
    expect(await leavePage()).toBe(true)
    let ran = 0
    whenSaved(() => ran++)
    expect(ran).toBe(1)

    const asks: { then: () => void; o?: { stay?: () => void; page?: boolean } }[] = []
    const drop = holdUnsaved({ path: 'a.md', ask: (then, o) => asks.push({ then, o }) })
    const kept = leavePage()
    expect(asks[0].o?.page).toBe(true)
    asks[0].o?.stay?.()
    expect(await kept).toBe(false)
    const gone = leavePage()
    asks[1].then()
    expect(await gone).toBe(true)

    whenSaved(() => ran++)
    const off = whenSaved(() => ran++)
    off()
    expect(ran).toBe(1)
    drop()
    // A moment later, once nothing holds the text again.
    await Promise.resolve()
    expect(ran).toBe(2)
    expect(unsavedPath()).toBeNull()
  })
})

describe('whenSaved where the text is let go and held again at once', () => {
  it('waits on, and runs once it is let go for good', async () => {
    let drop = holdUnsaved({ path: 'a.md', ask: () => {} })
    let ran = 0
    whenSaved(() => ran++)
    // Let go and held again in one go, as the editor does when only the path changes.
    drop()
    drop = holdUnsaved({ path: 'b.md', ask: () => {} })
    await Promise.resolve()
    await Promise.resolve()
    expect(ran).toBe(0)
    drop()
    expect(ran).toBe(0)
    await Promise.resolve()
    expect(ran).toBe(1)
    // Called off while it looks again: it does not run.
    drop = holdUnsaved({ path: 'c.md', ask: () => {} })
    const off = whenSaved(() => ran++)
    drop()
    off()
    await Promise.resolve()
    expect(ran).toBe(1)
  })

  it('does not run where the open file only moved, its text still not saved', async () => {
    const page = render(<Editing />)
    typeInto('new words')
    await waitFor(() => expect(unsavedPath()).toBe('notes/plan.md'))
    let ran = 0
    whenSaved(() => ran++)
    page.rerender(<Editing path="notes/moved.md" />)
    await act(async () => { await new Promise(r => setTimeout(r, 20)) })
    expect(unsavedPath()).toBe('notes/moved.md')
    expect(ran).toBe(0)
    page.unmount()
    await act(async () => { await Promise.resolve() })
    expect(ran).toBe(1)
  })
})

describe('the Library asks before the page goes, though it is hidden', () => {
  it('Keep editing keeps the page; Discard and Save let it go; a save that fails or meets a change keeps it', async () => {
    render(<Editing />)
    typeInto('new words')
    // Keep editing.
    let going = leavePage()
    const d = await asked()
    expect(within(d).getByText('plan.md')).toBeInTheDocument()
    fireEvent.click(within(d).getByRole('button', { name: 'Keep editing' }))
    expect(await going).toBe(false)
    expect(screen.getByRole('textbox', { name: 'text' })).toHaveValue('new words')

    // A save that fails says why and keeps the question open; Keep editing then keeps the page.
    saves.mockRejectedValueOnce(new Error('The disk is full.'))
    going = leavePage()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('The disk is full.')).toBeInTheDocument()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    expect(await going).toBe(false)

    // A save that meets a change made elsewhere keeps the page, and asks which to keep.
    saves.mockRejectedValueOnce(new TextConflict('changed', 'changed', 'v2'))
    going = leavePage()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    expect(await going).toBe(false)
    expect(await screen.findByRole('alertdialog', { name: 'This file changed after you opened it' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Keep editing' }))

    // Save.
    going = leavePage()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    expect(await going).toBe(true)
    expect(saves).toHaveBeenLastCalledWith('notes/plan.md', 'new words', 'v1')
    expect(unsavedPath()).toBeNull()
  })

  it('Discard lets the page go, and the browser no longer asks on its own', async () => {
    render(<Editing />)
    typeInto('new words')
    const before = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(before)
    expect(before.defaultPrevented).toBe(true)
    const going = leavePage()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Discard' }))
    expect(await going).toBe(true)
    // At once, before the editor is gone: a reload right after meets no question.
    const after = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(after)
    expect(after.defaultPrevented).toBe(false)
    expect(saves).not.toHaveBeenCalled()
  })
})

describe('Settings, General, Server with text not saved', () => {
  it('Keep editing posts nothing and the old port stays', async () => {
    const s = server()
    render(<><Editing /><ServerSection pollMs={5} stillHereMs={5} navigate={() => {}} /></>)
    typeInto('new words')
    await pressSaveAndRestart()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save and restart' })).not.toBeDisabled())
    expect(s.posts).toEqual([])
    expect(screen.queryByText(/Restarting the Studio/)).toBeNull()
  })

  it('a save that fails posts nothing', async () => {
    const s = server()
    saves.mockRejectedValueOnce(new Error('The disk is full.'))
    render(<><Editing /><ServerSection pollMs={5} stillHereMs={5} navigate={() => {}} /></>)
    typeInto('new words')
    await pressSaveAndRestart()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('The disk is full.')).toBeInTheDocument()
    expect(s.posts).toEqual([])
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    await new Promise(r => setTimeout(r, 20))
    expect(s.posts).toEqual([])
  })

  for (const choice of ['Save', 'Discard'] as const) {
    it(`${choice} posts the port once and the page moves to it`, async () => {
      const s = server()
      const went: string[] = []
      render(<><Editing /><ServerSection pollMs={5} stillHereMs={5} navigate={u => went.push(u)} /></>)
      typeInto('new words')
      await pressSaveAndRestart()
      fireEvent.click(within(await asked()).getByRole('button', { name: choice }))
      await waitFor(() => expect(went).toEqual(['http://localhost:4190/']))
      expect(s.posts).toEqual([{ port: 4190 }])
      expect(saves).toHaveBeenCalledTimes(choice === 'Save' ? 1 : 0)
    })
  }

  it('with text typed during the restart, does not move by itself: it says where the Studio is, and goes there once asked', async () => {
    // The Studio comes up at the new port only once the text is typed.
    let typed = () => {}
    server({ held: new Promise<void>(r => { typed = r }) })
    const went: string[] = []
    render(<><Editing /><ServerSection pollMs={5} stillHereMs={5} navigate={u => went.push(u)} /></>)
    await pressSaveAndRestart()
    await screen.findByText('Restarting the Studio on port 4190…')
    typeInto('typed meanwhile')
    typed()
    const line = await screen.findByText(/The Studio is now at/)
    expect(line).toHaveTextContent('The Studio is now at http://localhost:4190.')
    expect(went).toEqual([])
    expect(screen.queryByText(/Restarting the Studio/)).toBeNull()
    fireEvent.click(within(line).getByRole('link', { name: 'http://localhost:4190' }))
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    await new Promise(r => setTimeout(r, 20))
    expect(went).toEqual([])
    fireEvent.click(within(line).getByRole('link', { name: 'http://localhost:4190' }))
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(went).toEqual(['http://localhost:4190/']))
  })

  it('in the app\'s window, says where the Studio is where the page is still here a moment after the window was told', async () => {
    server()
    const told: unknown[] = []
    ;(window as unknown as { webkit: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async (m: unknown) => { told.push(m); return true } } } }
    render(<ServerSection pollMs={5} stillHereMs={20} navigate={() => { throw new Error('the window moves itself') }} />)
    await pressSaveAndRestart()
    await waitFor(() => expect(told).toEqual([{ action: 'studioMoved', port: 4190, hash: '' }]))
    expect(await screen.findByText(/The Studio is now at/)).toHaveTextContent('http://localhost:4190.')
    fireEvent.click(screen.getByRole('link', { name: 'http://localhost:4190' }))
    await waitFor(() => expect(told).toHaveLength(2))
  })

  it('says that messages typed and not sent start over at the new address', async () => {
    server()
    render(<ServerSection pollMs={5} />)
    expect(await screen.findByText(/such as the theme, open panels and messages typed and not sent, start over there/)).toBeInTheDocument()
  })
})

describe('Reload', () => {
  // jsdom cannot reload, and its location.reload cannot be replaced: the
  // page's location is stood in for, reload alone counted.
  const standIn = () => {
    const real = window.location
    const reload = vi.fn()
    vi.stubGlobal('location', new Proxy({}, { get: (_, k) => k === 'reload' ? reload : Reflect.get(real, k) }))
    return reload
  }

  it('asks first: Keep editing reloads nothing; Discard reloads once', async () => {
    render(<Editing />)
    typeInto('new words')
    const reload = standIn()
    let r = reloadOntoNewest()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    await r
    expect(reload).not.toHaveBeenCalled()
    r = reloadOntoNewest()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Discard' }))
    await act(() => r)
    expect(reload).toHaveBeenCalledTimes(1)
  })
})

describe('Reopen now, which quits the app\'s window', () => {
  it('asks first: Keep editing reopens nothing; Save reopens once', async () => {
    const told: { action?: string }[] = []
    ;(window as unknown as { webkit: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async (m: { action?: string }) => { told.push(m); return true } } } }
    // The window is also told when text is held (unsaved); this is about relaunch.
    const relaunches = () => told.filter(m => m.action === 'relaunch')
    render(<><Editing /><ReopenApp /></>)
    typeInto('new words')
    fireEvent.click(screen.getByRole('button', { name: 'Reopen now' }))
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Keep editing' }))
    await new Promise(r => setTimeout(r, 20))
    expect(relaunches()).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Reopen now' }))
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(relaunches()).toEqual([expect.objectContaining({ action: 'relaunch' })]))
    expect(saves).toHaveBeenCalledTimes(1)
  })

  it('gives the window the place the page has once the question is answered', async () => {
    const told: { action?: string; place?: string }[] = []
    ;(window as unknown as { webkit: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async (m: { action?: string; place?: string }) => { told.push(m); return true } } } }
    history.replaceState(null, '', '#chat=before-the-question')
    render(<><Editing /><ReopenApp /></>)
    typeInto('new words')
    fireEvent.click(screen.getByRole('button', { name: 'Reopen now' }))
    const dialog = await asked()
    history.replaceState(null, '', '#open=file:plan.md')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(told.filter(m => m.action === 'relaunch')).toHaveLength(1))
    expect(told.find(m => m.action === 'relaunch')?.place).toBe('#open=file:plan.md')
    history.replaceState(null, '', '#')
  })
})

describe('the move to sign-in when a sign-in ends, which nobody pressed', () => {
  it('waits, with no question, while text is not saved, says so in the footer, and goes once it is discarded', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url === '/api/whoami') return reply({ authEnabled: true, verified: false, signIn: { required: true, loginUrl: '/auth/login' } })
      if (url.startsWith('/api/kb/stats')) return reply({ files: 3, dirs: 1, totalBytes: 10 })
      if (url === '/api/ai/health') return reply({ ok: false, status: 'off', models: 0, gatewayHost: '', message: null, lastCallFailure: null, checkedAt: new Date().toISOString() })
      return reply({})
    }))
    const real = window.location
    const assign = vi.fn()
    vi.stubGlobal('location', new Proxy({}, { get: (_, k) => k === 'assign' ? assign : Reflect.get(real, k) }))
    render(<Editing />)
    typeInto('new words')
    const { StatusFooter } = await import('../src/components/StatusFooter')
    render(<StatusFooter />)
    const line = await screen.findByTestId('footer-signin-held')
    expect(line).toHaveTextContent('Signed out, plan.md not saved')
    expect(line.getAttribute('title')).toMatch(/sign in again in another tab, then save here/)
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(assign).not.toHaveBeenCalled()
    // Discarded (as the Library's own Close asks): the move goes on, once.
    const going = leavePage()
    fireEvent.click(within(await asked()).getByRole('button', { name: 'Discard' }))
    await going
    await waitFor(() => expect(assign).toHaveBeenCalledTimes(1))
    expect(assign.mock.calls[0][0]).toMatch(/^\/auth\/login\?returnTo=/)
  })
})
