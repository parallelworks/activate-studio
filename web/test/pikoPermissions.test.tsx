import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { BYPASS_SAYS, PikoPermissions } from '../src/components/PikoPermissions'
import { LimitNote } from '../src/pwcode/LimitNote'
import { limitsOf, setMachineLimits, STUDIO_MACHINE } from '../src/pwcode/newChatStart'
import { RemoteStartHere } from '../src/code/RemoteStartHere'
import { onPolicyChanged } from '../src/pwcode/pikoLimit'

if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const reply = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code, headers: { 'Content-Type': 'application/json' } })

/** The Studio's policy route over a piko daemon whose policy is policy;
 *  sent records every change, and settings every PUT of the settings. */
function studio(answer: Record<string, unknown>) {
  const sent: Record<string, unknown>[] = []
  const settings: Record<string, unknown>[] = []
  const state = { ...answer, policy: answer.policy ? { ...(answer.policy as object) } : undefined }
  vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url === '/api/chat/pwcode/policy' && init?.method === 'PATCH') {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>
      sent.push(body)
      if (body.maxPermissionMode === 'bypass-permissions' && body.confirm !== true) return reply({ error: 'confirm' }, 409)
      const { confirm: _, ...change } = body
      state.policy = { ...(state.policy as object), ...change }
      return reply(state)
    }
    if (url === '/api/chat/pwcode/policy') return reply(state)
    if (url === '/api/settings' && init?.method === 'PUT') { settings.push(JSON.parse(String(init.body))); return reply({ ok: true }) }
    return reply({}, 404)
  }))
  return { sent, settings }
}

const policy = (maxPermissionMode: string, more: Record<string, unknown> = {}) =>
  ({ daemon: 'account', policy: { newSessions: false, start: false, shell: false, maxPermissionMode, ...more } })

async function pick(label: string, option: string) {
  fireEvent.click(screen.getByRole('combobox', { name: label }))
  const o = await screen.findByRole('option', { name: option })
  fireEvent.pointerDown(o)
  fireEvent.click(o)
}

const LIMIT = "piko's limit on this computer"

describe('Settings, piko: Permissions', () => {
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

  it('shows piko\'s limit and changes it with one pick', async () => {
    const s = studio(policy('accept-edits'))
    render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    await waitFor(() => expect(screen.getByRole('combobox', { name: LIMIT })).toHaveTextContent('Accept edits'))
    await pick(LIMIT, 'Auto')
    await waitFor(() => expect(s.sent).toEqual([{ maxPermissionMode: 'auto' }]))
    expect(await screen.findByText('Saved in piko on this computer.')).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: LIMIT })).toHaveTextContent('Auto')
  })

  it('allows Bypass permissions only after the confirm, which says what it means', async () => {
    const s = studio(policy('auto'))
    render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    await waitFor(() => expect(screen.getByRole('combobox', { name: LIMIT })).toHaveTextContent('Auto'))
    await pick(LIMIT, 'Bypass permissions')
    expect(await screen.findByText(BYPASS_SAYS)).toBeInTheDocument()
    expect(s.sent).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByText(BYPASS_SAYS)).toBeNull())
    expect(s.sent).toEqual([])
    await pick(LIMIT, 'Bypass permissions')
    fireEvent.click(await screen.findByRole('button', { name: 'Allow Bypass permissions' }))
    await waitFor(() => expect(s.sent).toEqual([{ maxPermissionMode: 'bypass-permissions', confirm: true }]))
  })

  it('never offers Bypass permissions as what new chats start in, and saves the pick as the Studio\'s setting', async () => {
    const s = studio(policy('auto'))
    const kept: string[] = []
    render(<PikoPermissions installed startMode="" onStartMode={m => kept.push(m)} />)
    fireEvent.click(screen.getByRole('combobox', { name: 'New chats start in' }))
    expect(await screen.findByRole('option', { name: 'Read only' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: /Bypass/ })).toBeNull()
    const o = screen.getByRole('option', { name: 'Accept edits' })
    fireEvent.pointerDown(o)
    fireEvent.click(o)
    await waitFor(() => expect(s.settings).toEqual([{ pwcodePermissionMode: 'accept-edits' }]))
    expect(kept).toEqual(['accept-edits'])
  })

  it('says who sets a managed limit and changes nothing; says what to do with an older pw; offers Try again where piko is silent', async () => {
    studio(policy('read-only', { managed: true }))
    const { unmount } = render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    expect(await screen.findByText(/Set by this computer's administrator/)).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('combobox', { name: LIMIT })).toHaveAttribute('data-disabled'))
    unmount()

    vi.unstubAllGlobals()
    studio({ missing: 'This pw is older than the Studio\'s piko settings. Update piko above, or in piko run /settings.' })
    const second = render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    expect(await screen.findByText(/older than the Studio's piko settings/)).toBeInTheDocument()
    second.unmount()

    vi.unstubAllGlobals()
    studio({ unread: 'piko daemon unreachable' })
    render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    expect(await screen.findByText(/piko is not answering/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('where no piko runs yet, says so and starts the one the chats would use, then shows its limit', async () => {
    let started = 0
    const state: Record<string, unknown> = { daemon: 'account', stopped: 'piko is not running yet, so its limit is not shown.' }
    vi.stubGlobal('fetch', vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/chat/pwcode/policy/start' && init?.method === 'POST') { started++; return reply(policy('accept-edits')) }
      if (url === '/api/chat/pwcode/policy') return reply(state)
      return reply({}, 404)
    }))
    render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    expect(await screen.findByText('piko is not running yet, so its limit is not shown.')).toBeInTheDocument()
    expect(screen.queryByText(/not answering/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Start piko' }))
    await waitFor(() => expect(screen.getByRole('combobox', { name: LIMIT })).toHaveTextContent('Accept edits'))
    expect(started).toBe(1)
  })

  it('on a Studio several people use, says where each person sets it', async () => {
    studio({ shared: 'On a Studio several people use, each person\'s piko sets its own limit: in piko, run /settings.' })
    render(<PikoPermissions installed startMode="" onStartMode={() => {}} />)
    expect(await screen.findByTestId('piko-limit-shared')).toHaveTextContent('in piko, run /settings')
  })
})

describe('the mode list\'s note where the limit leaves Auto out', () => {
  beforeEach(() => setMachineLimits([{ id: STUDIO_MACHINE, remoteMaxPermissionMode: 'accept-edits', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'] }]))
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

  it('on this computer allows Auto with one press, and the list follows at once', async () => {
    const s = studio(policy('accept-edits'))
    render(<LimitNote machine={STUDIO_MACHINE} ceiling="accept-edits" accepted={['read-only', 'accept-edits', 'auto']} />)
    expect(screen.getByText('Up to Accept edits here.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Allow up to Auto/ }))
    await waitFor(() => expect(s.sent).toEqual([{ maxPermissionMode: 'auto' }]))
    await waitFor(() => expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('auto'))
  })

  it('on another machine says where it is set, and changes nothing', () => {
    const s = studio(policy('accept-edits'))
    render(<LimitNote machine="m-2" machineName="lab box" ceiling="accept-edits" />)
    expect(screen.getByTestId('pwcode-limit-note')).toHaveTextContent('Up to Accept edits on lab box')
    expect(screen.getByTestId('pwcode-limit-note').getAttribute('title')).toContain('run /settings in piko there')
    expect(screen.queryByRole('button')).toBeNull()
    expect(s.sent).toEqual([])
  })

  it('says nothing where Auto is offered, the limit is unknown, or the machine does not know Auto', () => {
    const { container, rerender } = render(<LimitNote machine={STUDIO_MACHINE} ceiling="auto" />)
    expect(container).toBeEmptyDOMElement()
    rerender(<LimitNote machine={STUDIO_MACHINE} ceiling={undefined} />)
    expect(container).toBeEmptyDOMElement()
    rerender(<LimitNote machine={STUDIO_MACHINE} ceiling="accept-edits" accepted={['read-only', 'accept-edits']} />)
    expect(container).toBeEmptyDOMElement()
  })
})

describe('the Code page with no machine that allows remote start', () => {
  afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

  it('turns it on for this computer with a press', async () => {
    const s = studio(policy('auto'))
    render(<RemoteStartHere />)
    fireEvent.click(await screen.findByRole('button', { name: 'Allow remote start on this computer' }))
    await waitFor(() => expect(s.sent).toEqual([{ start: true }]))
    expect(await screen.findByText(/listed here once ACTIVATE sees it/)).toBeInTheDocument()
  })

  it('offers nothing where an administrator sets it, or on a Studio several people use', async () => {
    studio(policy('auto', { managed: true }))
    const { container, unmount } = render(<RemoteStartHere />)
    await new Promise(r => setTimeout(r, 20))
    expect(container).toBeEmptyDOMElement()
    unmount()
    vi.unstubAllGlobals()
    studio({ shared: 'x' })
    const second = render(<RemoteStartHere />)
    await new Promise(r => setTimeout(r, 20))
    expect(second.container).toBeEmptyDOMElement()
  })
})

describe('a change made in another tab of this Studio', () => {
  it('reaches this page: its listeners hear it, and a new chat\'s list for this computer follows', async () => {
    setMachineLimits([{ id: STUDIO_MACHINE, remoteMaxPermissionMode: 'accept-edits', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions'] }])
    const heard: unknown[] = []
    const stop = onPolicyChanged(a => heard.push(a.policy?.maxPermissionMode))
    const otherTab = new BroadcastChannel('studio-piko-policy')
    otherTab.postMessage({ daemon: 'account', policy: { maxPermissionMode: 'bypass-permissions' } })
    await waitFor(() => expect(heard).toEqual(['bypass-permissions']))
    expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('bypass-permissions')
    stop()
    otherTab.close()
  })
})
