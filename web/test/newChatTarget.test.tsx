import { useRef } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const chat: { isStreaming: boolean; models?: unknown[] } = { isStreaming: false }
vi.mock('@parallelworks/ui/ai', async original => ({ ...(await original<object>()), useChat: () => chat }))

import { createStudioAdapter } from '../src/adapter'
import { HELD_LET_GO_MS, holdForSignIn, letHeldSendGo } from '../src/pwcode/signIn'
import { NewChatTargetSlot, QUIET_AGAIN_MS, SEND_ASK_MS, SEND_FRESH_MS, STALLED_SAY, STUDIO_GOES_ON } from '../src/pwcode/NewChatTarget'
import { pickModel, pickedModel } from '../src/pwcode/newChatPick'
import { bindLibraryStart, firstMessageStart, forgetStarts, lastStart, modeOf, setMode, setStart, setStartViewer, startOf } from '../src/pwcode/newChatStart'

// A checkbox forwards its press to its hidden input as a PointerEvent, which
// jsdom does not define.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const base = { status: 'connected', remoteStart: true, directories: true, claudeCodeAllowed: false, claudeInstalled: false }
const own = { ...base, id: 'studio', name: 'box', kind: 'existing', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'], remoteMaxPermissionMode: 'bypass-permissions' }
const gpu = { ...base, id: 'm2', name: 'gpu', kind: 'existing', permissionModes: ['read-only', 'accept-edits', 'auto'], remoteMaxPermissionMode: 'accept-edits' }
const recent = (machineId: string, workspace: string) => ({ machineId, id: workspace, workspace, updatedAt: '2026-11-01T00:00:00Z' })

/** The Studio's routes, answered as it would. */
function studio(over: { machines?: unknown[]; sessions?: unknown[]; available?: boolean; tools?: unknown[]; now?: () => unknown; check?: () => unknown; listing?: Promise<unknown> } = {}) {
  const asked: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const url = new URL(req.url, 'http://studio.example')
    asked.push(`${req.method} ${url.pathname}${url.search}`)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    switch (url.pathname) {
      case '/api/chat/pwcode/signin/now': return json(over.now?.() ?? { signIn: null, device: null })
      case '/api/chat/pwcode/signin/check': return json(over.check?.() ?? {})
      case '/api/chat/pwcode/signin/device': return json({ state: 'none' })
      case '/api/chat/pwcode/start':
        await over.listing
        return json({ available: over.available ?? true, machine: 'studio', machines: over.machines ?? [own, gpu], sessions: over.sessions ?? [recent('studio', '/home/me/solver'), recent('m2', '/data/runs')],
          folder: '/home/me/kb' + (url.searchParams.get('persona') ? `/agents/${url.searchParams.get('persona')}` : '') })
      case '/api/chat/pwcode/start/machines/studio/directories': return json({ path: '/home/me/kb', home: '/home/me', entries: [{ name: 'notes' }, { name: 'reports' }] })
      case '/api/chat/pwcode/start/machines/m2/directories': return json({ path: '/home/them', home: '/home/them', entries: [] })
      case '/api/mcp/bridge/machines': return json({ available: true, machines: over.tools ?? [{ state: 'offer', machine: 'gpu', machineId: 'm2', available: true }] })
      case '/api/mcp/bridge/setup': return json({ done: true, worked: true, changed: true, tools: 40, live: 'next' })
      default: return json({})
    }
  }))
  return asked
}

/** The chat as the package draws it: a composer, with or without the row it
 *  keeps over it. */
function Chat({ engine = 'pwcode', kept = false, ...p }: { engine?: string; kept?: boolean; id?: string | null; hasSession?: boolean; persona?: string | null }) {
  const canvas = useRef<HTMLDivElement>(null)
  return (
    <div ref={canvas} className="chat-canvas" data-engine={engine}>
      <div className="chat-composer-dock"><div>{kept && <div className="min-h-7" data-testid="kept" />}<div className="relative"><div className="chat-composer"><textarea /></div></div></div></div>
      <NewChatTargetSlot conversationId={p.id ?? null} hasSession={!!p.hasSession} persona={p.persona ?? null} canvas={canvas} />
    </div>
  )
}
/** The open menu's rows, in order. */
const menuRows = () => waitFor(() => {
  const rows = [...document.querySelectorAll<HTMLElement>('[role^="menuitem"]')]
  expect(rows.length).toBeGreaterThan(0)
  return rows
})
const machineChip = () => screen.findByTestId('agents-machine-chip', {}, { timeout: 5000 })
const folderChip = () => screen.findByTestId('agents-directory-chip', {}, { timeout: 5000 })
/** The folder picker's own field; the mode's picker is a combobox too. */
const folderFieldNow = () => screen.getAllByRole('combobox').find(e => e.tagName === 'INPUT')!
const folderField = () => waitFor(() => { const f = folderFieldNow(); expect(f).toBeTruthy(); return f })
async function chooseMachine(name: RegExp) {
  fireEvent.click(await machineChip())
  fireEvent.click(await screen.findByRole('menuitemcheckbox', { name }).catch(() => screen.findByRole('menuitemradio', { name })).catch(() => screen.findByRole('menuitem', { name })))
}

// How many answers the page waits for. A test that looks at a set time, or
// moves the clock on, sees an answer only where it is quicker than that.
let out = 0
// Which test runs: one that ran out of time waits no further behind the next.
let run = 0
const realTimeout = globalThis.setTimeout
/** Counts the answers the page waits for from here on: called once the
 *  Studio's stand-in is in place. */
function watchAnswers() {
  const answer = globalThis.fetch
  const mine = run
  globalThis.fetch = async (...a: Parameters<typeof fetch>) => { out++; try { return await answer(...a) } finally { if (mine === run) out-- } }
}
/** Until the page waits for no answer, and has taken the last one in. */
async function answersIn() {
  const mine = run
  await act(async () => { do { await new Promise(r => realTimeout(r, 1)) } while (out > 0 && mine === run) })
  if (mine !== run) throw new Error('the test is over')
}
/** Moves a fake clock on by `ms`, which stands while an answer is out, or
 *  until `so`; says how far it went. */
async function clock(ms: number, so: () => boolean = () => false): Promise<number> {
  let gone = 0
  await answersIn()
  for (; gone < ms && !so(); gone += 100) {
    await act(async () => { await vi.advanceTimersByTimeAsync(100) })
    await answersIn()
  }
  return gone
}

beforeEach(() => { forgetStarts(); localStorage.clear(); chat.isStreaming = false; out = 0 })
afterEach(() => { run++; vi.unstubAllGlobals() })

describe('where a new piko chat starts', () => {
  it('shows the machine and folder the Studio starts it in, and sends nothing for them but auto', async () => {
    const asked = studio()
    render(<Chat kept />)
    expect(await machineChip()).toHaveTextContent('this computer')
    expect(await folderChip()).toHaveTextContent('kb')
    // On the line under the composer, which reads as a sentence.
    expect(document.querySelector('.chat-composer')!.compareDocumentPosition(screen.getByTestId('pwcode-start')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(document.querySelector('.chat-line-where')).toHaveTextContent('kbonthis computer')
    expect(screen.queryByTestId('machine-tools-choice')).toBeNull()
    expect(screen.queryByRole('button', { name: /permission/i })).toBeNull()
    // Auto, though the machine takes bypass-permissions: only a pick
    // starts there.
    await waitFor(() => expect(firstMessageStart(null)).toEqual({ pwcodeMode: 'auto' }))
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    // Read once whole, and once for the Studio's own machine alone, which
    // the Studio answers without the platform.
    const reads = asked.filter(a => /\/api\/chat\/pwcode\/start(\?|$)/.test(a))
    expect(reads.filter(a => a.includes('machines=own'))).toHaveLength(1)
    expect(reads.filter(a => !a.includes('machines=own'))).toHaveLength(1)
  })

  it('names the Studio\'s own machine as this Studio\'s, first and chosen ahead of the workspace, and says it runs as the person', async () => {
    const workspace = { ...base, id: 'workspace', name: 'workspace', kind: 'workspace' }
    studio({ machines: [{ ...own, owner: 'alex', runsAs: 'alex' }, workspace, gpu] })
    render(<Chat />)
    const chip = await machineChip()
    expect(chip).toHaveTextContent('this computer')
    expect(chip.getAttribute('title')).toMatch(/runs as you \(alex\)/)
    fireEvent.click(chip)
    const rows = await menuRows()
    expect(rows[0]).toHaveTextContent(/^box \(this Studio\)/)
    expect(rows[0]).toHaveAttribute('aria-checked', 'true')
    expect(rows[1]).toHaveTextContent(/^workspace/)
    expect(firstMessageStart(null)).toEqual({ pwcodeMode: 'auto' })
  })

  it('shows a command that wraps, with Copy beside it, for a machine the Studio does not reach', async () => {
    const lap = { ...base, id: 'm3', name: 'lap', kind: 'local' }
    const command = 'sh -c "$(pw auth token --print | tail -n 1 | sed \'s/^/Authorization: Bearer /\' | curl -fsS -H @- \'https://platform.example/me/session/ada/studio/api/mcp/bridge/setup.sh?machine=m3\')"'
    studio({ machines: [own, lap], tools: [{ state: 'command', machine: 'lap', machineId: 'm3', command, uncommand: 'pw code mcp remove --scope user studio' }] })
    render(<Chat />)
    await chooseMachine(/^lap/)
    fireEvent.click(await screen.findByTestId('machine-tools-button'))
    const shown = await screen.findByTestId('machine-tools-command')
    expect(shown.textContent).toBe(command)
    expect(within(screen.getByTestId('machine-tools-popover')).getByRole('button', { name: 'Copy command' })).toBeInTheDocument()
  })

  it('says the tools come over the Studio\'s own connection, and why where there is none', async () => {
    const lap = { ...base, id: 'm3', name: 'lap', kind: 'local' }
    studio({ machines: [own, gpu, lap], tools: [
      { state: 'set', machine: gpu.name, machineId: gpu.id, relay: true, available: true },
      { state: 'unavailable', machine: 'lap', machineId: 'm3', relay: true, why: 'lap is a computer that connected itself to ACTIVATE.' },
    ] })
    render(<Chat />)
    await chooseMachine(new RegExp(`^${gpu.name}`))
    fireEvent.click(await screen.findByTestId('machine-tools-button'))
    expect(await screen.findByTestId('machine-tools-relay')).toHaveTextContent('They come over a connection the Studio opens to it, while the Studio is open.')
    cleanup()
    render(<Chat />)
    await chooseMachine(/^lap/)
    fireEvent.click(await screen.findByTestId('machine-tools-button'))
    expect(await screen.findByTestId('machine-tools-popover')).toHaveTextContent('lap is a computer that connected itself to ACTIVATE.')
    expect(screen.queryByTestId('machine-tools-command')).toBeNull()
  })

  it('is there only while piko answers a chat with no session, on the line under the composer', async () => {
    studio()
    const { rerender, container } = render(<Chat id="c1" />)
    await machineChip()
    expect(container.querySelector('.chat-line-host')!.previousElementSibling).toHaveClass('relative')
    rerender(<Chat id="c1" hasSession />)
    await waitFor(() => expect(screen.queryByTestId('pwcode-start')).toBeNull())
    expect(container.querySelector('.chat-line-host')).toBeNull()
    rerender(<Chat id="c1" engine="studio" />)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByTestId('pwcode-start')).toBeNull()
  })

  it('is not there where the Studio has no piko for the person', async () => {
    studio({ available: false, machines: [] })
    watchAnswers()
    render(<Chat />)
    await answersIn()
    await act(async () => { await new Promise(r => setTimeout(r, 200)) })
    expect(screen.queryByTestId('pwcode-start')).toBeNull()
  })

  it('sends a folder chosen on the Studio\'s machine, and nothing once it is the default again', async () => {
    const asked = studio()
    render(<Chat />)
    fireEvent.click(await folderChip())
    const field = await folderField()
    await waitFor(() => expect(asked.some(a => a.startsWith('GET /api/chat/pwcode/start/machines/studio/directories'))).toBe(true))
    fireEvent.change(field, { target: { value: '/home/me/solver' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(async () => expect(await folderChip()).toHaveTextContent('solver'))
    // With the first message, for the conversation it makes.
    expect(firstMessageStart('c9')).toEqual({ pwcodeMode: 'auto', pwcodeFolder: '/home/me/solver' })
    expect(startOf(null)).toEqual({})
  })

  it('starts on another machine in the folder used there last, within its ceiling, and drops a model it does not run', async () => {
    studio()
    setMode(null, 'bypass-permissions')
    pickModel(null, { model: 'claude-code/opus' })
    render(<Chat />)
    await chooseMachine(/gpu/)
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('gpu'))
    expect(await folderChip()).toHaveTextContent('runs')
    expect(pickedModel(null)).toBeUndefined()
    await waitFor(() => expect(startOf(null)).toMatchObject({ machine: { id: 'm2' }, folder: '/data/runs' }))
    // The mode picked is wider than the machine takes: held to that.
    expect(modeOf(null)).toBe('accept-edits')
    let sent: Record<string, unknown> = {}
    const answer = fetch
    vi.stubGlobal('fetch', vi.fn(async (u: RequestInfo, init?: RequestInit) => {
      if (String(u).includes('/api/chat/stream')) { sent = JSON.parse(String(init?.body)); return new Response('', { status: 500 }) }
      return answer(u, init)
    }))
    await createStudioAdapter().streamCompletion!({ conversationId: 'c5', model: 'm', messages: [{ role: 'user', content: 'Hi' }] } as never, { onToken: () => {}, onDone: () => {}, onError: () => {} } as never, new AbortController().signal).catch(() => {})
    expect(sent).toMatchObject({ conversationId: 'c5', pwcodeMachine: 'm2', pwcodeFolder: '/data/runs', pwcodeMode: 'accept-edits' })
    expect(sent.pwcodeModel).toBeUndefined()
    // And back. Until the listing describes the machine again, the server
    // chooses the mode.
    localStorage.clear()
    forgetStarts()
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('this computer'))
    expect(modeOf(null)).toBe('auto')
    expect(firstMessageStart(null)).toEqual({})
  })

  it('starts in the home folder of a machine no session has worked on', async () => {
    studio({ sessions: [] })
    render(<Chat />)
    await chooseMachine(/gpu/)
    await waitFor(() => expect(startOf(null).folder).toBe('/home/them'))
  })

  it('asks, ticked, to add the Studio\'s tools to a machine that lacks them, and sends the choice', async () => {
    const asked = studio()
    render(<Chat />)
    await machineChip()
    expect(screen.queryByTestId('machine-tools-choice')).toBeNull()
    await chooseMachine(/gpu/)
    const choice = await screen.findByTestId('machine-tools-choice')
    expect(choice).toHaveTextContent("Add the Studio's tools to gpu")
    await waitFor(() => expect(startOf(null)).toMatchObject({ machine: { id: 'm2' }, tools: true }))
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMachine: 'm2', pwcodeTools: true })
    fireEvent.click(within(choice).getByRole('checkbox'))
    await waitFor(() => expect(firstMessageStart(null)).toMatchObject({ pwcodeMachine: 'm2', pwcodeTools: false }))
    // The Studio adds them as the chat's session starts, not the page.
    expect(asked).not.toContain('POST /api/mcp/bridge/setup')
  })

  it('marks whether the machine has them, with no sentence in the chat', async () => {
    for (const [tools, on] of [[{ state: 'unavailable', why: 'pw ssh does not reach gpu.' }, 'false'], [{ state: 'set' }, 'true']] as const) {
      forgetStarts()
      studio({ tools: [{ machine: 'gpu', machineId: 'm2', ...tools }] })
      const { unmount } = render(<Chat />)
      await chooseMachine(/gpu/)
      await waitFor(() => expect(startOf(null).machine?.id).toBe('m2'))
      await waitFor(() => expect(within(screen.getByTestId('pwcode-start')).getByTestId('tools-mark')).toHaveAttribute('data-on', on))
      expect(screen.getByTestId('pwcode-start').textContent).not.toMatch(/Studio's tools|pw ssh/)
      expect(firstMessageStart(null)).not.toHaveProperty('pwcodeTools')
      unmount()
    }
  })

  it('shows a persona\'s own folder, and says a persona does not go to another machine', async () => {
    studio()
    const { rerender } = render(<Chat persona="reviewer" />)
    expect(await folderChip()).toHaveTextContent('reviewer')
    expect(screen.queryByTestId('pwcode-start-persona')).toBeNull()
    await chooseMachine(/gpu/)
    expect(await screen.findByTestId('pwcode-start-persona')).toHaveTextContent("The reviewer persona works only on this Studio's own piko machine")
    rerender(<Chat />)
    await waitFor(() => expect(screen.queryByTestId('pwcode-start-persona')).toBeNull())
  })

  it('goes back to the default when the machine chosen no longer takes sessions', async () => {
    studio()
    render(<Chat id="c2" />)
    await chooseMachine(/gpu/)
    await waitFor(() => expect(startOf('c2').machine?.id).toBe('m2'))
    studio({ machines: [own, { ...gpu, status: 'unreachable' }] })
    act(() => { window.dispatchEvent(new Event('ade:viewer-caches-cleared')) })
    await waitFor(() => expect(startOf('c2')).toEqual({}))
    expect(await machineChip()).toHaveTextContent('this computer')
  })

  it('holds while a message is on its way', async () => {
    studio()
    chat.isStreaming = true
    render(<Chat />)
    await machineChip()
    expect(screen.getByTestId('pwcode-start')).toBeDisabled()
  })

  it('is forgotten when someone else is the viewer', async () => {
    const { clearViewerCaches } = await import('../src/viewerCache')
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    await waitFor(() => expect(startOf(null).machine?.id).toBe('m2'))
    act(() => { setStartViewer('someone-else'); clearViewerCaches() })
    expect(startOf(null)).toEqual({})
    setStartViewer('')
  })
})

describe('the Studio\'s own machine before piko answers', () => {
  it('sends no mode while its record names no limits, reads it again, and takes them once piko answers', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      let answered = false
      const unread = { ...own, permissionModes: undefined, remoteMaxPermissionMode: undefined }
      const asked = studio({ machines: [unread, gpu] })
      // The listing gives the record piko answers with, once it does.
      const fetchNow = globalThis.fetch as unknown as (i: RequestInfo | URL, init?: RequestInit) => Promise<Response>
      vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const res = await fetchNow(input, init)
        const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
        if (url.pathname !== '/api/chat/pwcode/start') return res
        const d = await res.json() as { machines: { id: string }[] }
        return new Response(JSON.stringify({ ...d, machines: d.machines.map(m => (m.id === 'studio' && answered ? own : m)) }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }))
      watchAnswers()
      render(<Chat />)
      expect(await machineChip()).toHaveTextContent('this computer')
      await clock(100)
      // No limits: none is guessed, and the server starts it by its own rule.
      expect(firstMessageStart(null)).toEqual({})
      const own1 = () => asked.filter(a => a.includes('machines=own')).length
      const before = own1()
      await clock(3_100)
      expect(own1()).toBe(before + 1)
      answered = true
      await clock(3_100)
      await waitFor(() => expect(firstMessageStart(null)).toEqual({ pwcodeMode: 'auto' }))
      // Read no more for them once it names them; asked afresh every 10 s
      // all the same, whether piko still answers.
      const fresh = () => asked.filter(a => a.includes('machines=own') && a.includes('check=1')).length
      const after = own1() - fresh()
      const first = fresh()
      await clock(11_000, () => fresh() > first)
      const freshBefore = fresh()
      await clock(20_500)
      expect(own1() - fresh()).toBe(after)
      expect(fresh()).toBe(freshBefore + 2)
    } finally { vi.useRealTimers() }
  })

  it('reads it again a few times only, while piko does not answer', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const asked = studio({ machines: [{ ...own, permissionModes: undefined, remoteMaxPermissionMode: undefined }, gpu] })
      watchAnswers()
      render(<Chat />)
      expect(await machineChip()).toHaveTextContent('this computer')
      await clock(60_000)
      // The first read, and six more; then only the fresh ask of whether
      // piko still answers, every 10 s.
      expect(asked.filter(a => a.includes('machines=own') && !a.includes('check=1'))).toHaveLength(7)
      expect(firstMessageStart(null)).toEqual({})
    } finally { vi.useRealTimers() }
  })

  it('says piko on this computer is not answering, and that chats on the endpoint go on where its daemon answers, reading it every 10 s, not every 3', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      let quiet = true
      const unread = { ...own, permissionModes: undefined, remoteMaxPermissionMode: undefined }
      const asked = studio({ machines: [unread, gpu] })
      const fetchNow = globalThis.fetch as unknown as (i: RequestInfo | URL, init?: RequestInit) => Promise<Response>
      vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const res = await fetchNow(input, init)
        const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
        if (url.pathname !== '/api/chat/pwcode/start') return res
        const d = await res.json() as { machines: { id: string }[] }
        return new Response(JSON.stringify({ ...d, machines: d.machines.map(m => (m.id === 'studio' ? (quiet ? { ...m, notAnswering: true, endpointAnswers: true } : own) : m)) }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }))
      watchAnswers()
      render(<Chat />)
      expect(await screen.findByTestId('pwcode-start-quiet')).toHaveTextContent(/^piko on this computer is not answering\. Chats on your endpoint go on\.$/)
      const ownReads = () => asked.filter(a => a.includes('machines=own')).length
      const before = ownReads()
      await clock(30_500)
      // Three in thirty seconds, where a record with no limits alone is read
      // every three.
      expect(ownReads()).toBe(before + 3)
      quiet = false
      await clock(10_100)
      await waitFor(() => expect(screen.queryByTestId('pwcode-start-quiet')).toBeNull())
      await waitFor(() => expect(firstMessageStart(null)).toEqual({ pwcodeMode: 'auto' }))
      // Then only the fresh ask of whether piko still answers, every 10 s.
      const after = ownReads()
      await clock(30_500)
      expect(ownReads()).toBe(after + 3)
      expect(asked.slice(-3).every(a => a.includes('machines=own') && a.includes('check=1'))).toBe(true)
    } finally { vi.useRealTimers() }
  })

  it('says only that piko is not answering where the endpoint daemon does not answer either', async () => {
    studio({ machines: [{ ...own, notAnswering: true, endpointAnswers: false }, gpu] })
    render(<Chat />)
    expect(await screen.findByTestId('pwcode-start-quiet')).toHaveTextContent(/^piko on this computer is not answering\.$/)
  })

  it('says nothing of it while piko answers, or on another machine', async () => {
    studio({ machines: [own, { ...gpu, notAnswering: true }] })
    render(<Chat />)
    expect(await machineChip()).toHaveTextContent('this computer')
    expect(screen.queryByTestId('pwcode-start-quiet')).toBeNull()
  })
})

describe('the machine chosen last', () => {
  const reloaded = () => { cleanup(); forgetStarts() }
  it('is where the next new chat starts, after a reload too, with the folder used there', async () => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    await waitFor(() => expect(lastStart()).toMatchObject({ machine: { id: 'm2' }, folder: '/data/runs' }))
    reloaded()
    // Before the platform has listed the machines, the chip looks for it
    // rather than naming another, and a message sent then goes there.
    let list = () => {}
    studio({ listing: new Promise<void>(r => { list = r }) })
    render(<Chat />)
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMachine: 'm2', pwcodeFolder: '/data/runs' })
    expect(await screen.findByTestId('agents-finding-machines')).toBeInTheDocument()
    expect(screen.queryByTestId('agents-machine-chip')).toBeNull()
    act(() => list())
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('gpu'))
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMachine: 'm2', pwcodeFolder: '/data/runs' })
  })
  it('has what it is listed with now, such as Claude Code it runs since', async () => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    await waitFor(() => expect(lastStart()?.machine).toMatchObject({ id: 'm2', name: 'gpu', claudeCodeAllowed: false }))
    reloaded()
    studio({ machines: [own, { ...gpu, claudeCodeAllowed: true, claudeInstalled: true }] })
    render(<Chat />)
    await waitFor(() => expect(startOf(null).machine).toMatchObject({ id: 'm2', claudeCodeAllowed: true, claudeInstalled: true }))
    expect(lastStart()?.machine).toMatchObject({ claudeCodeAllowed: true, claudeInstalled: true })
  })
  it('is the Studio\'s own again once that is chosen', async () => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    await chooseMachine(/box/)
    reloaded()
    render(<Chat />)
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('this computer'))
    expect(startOf(null)).toEqual({})
  })
  it.each([['is gone', { machines: [own] }], ['takes no sessions now', { machines: [own, { ...gpu, status: 'disconnected' }] }]])('gives way to the default where it %s', async (_, over) => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    reloaded()
    studio(over)
    render(<Chat />)
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('this computer'))
    await waitFor(() => expect(startOf(null)).toEqual({}))
  })
  it('gives way to it where the platform could not list the machines, as the chip shows', async () => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    reloaded()
    studio()
    const answer = fetch
    vi.stubGlobal('fetch', vi.fn(async (u: RequestInfo, init?: RequestInit) => {
      const s = String(u)
      if (!/\/pwcode\/start(\?|$)/.test(s)) return answer(u, init)
      return new Response(JSON.stringify({ available: true, machine: 'studio', machines: [own], sessions: [], folder: '/home/me/kb', ...(s.includes('machines=own') ? { partial: true } : { remoteError: 'The platform did not answer.' }) }), { status: 200 })
    }))
    render(<Chat />)
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('this computer'))
    await waitFor(() => expect(startOf(null)).toEqual({}))
  })
  it('is not taken with a persona, which only the Studio\'s own machine has', async () => {
    studio()
    render(<Chat />)
    await chooseMachine(/gpu/)
    reloaded()
    render(<Chat persona="reviewer" />)
    await waitFor(async () => expect(await machineChip()).toHaveTextContent('this computer'))
    expect(startOf(null)).toEqual({})
  })
  it('keeps a model picked that it runs too', async () => {
    studio()
    pickModel(null, { model: 'me:openai/gpt-5' })
    render(<Chat />)
    await chooseMachine(/gpu/)
    expect(pickedModel(null)?.model).toBe('me:openai/gpt-5')
  })
})

// New pw code chat here, in the Library (pwcode/chatHere.ts).
describe('where a chat started from the Library starts', () => {
  const start = { machine: { id: 'm2' }, folder: '/data/runs', library: { id: 'u-work', path: 'runs', machineName: 'gpu' } }

  it('is the machine and folder found for it, until the person chooses others', async () => {
    studio()
    setStart(null, start)
    render(<Chat />)
    expect(await machineChip()).toHaveTextContent('gpu')
    expect(await folderChip()).toHaveTextContent('runs')
    await waitFor(() => expect(startOf(null)).toMatchObject(start))
    await chooseMachine(/box/)
    await waitFor(() => expect(startOf(null)).toEqual({}))
    // Another folder is no longer the Library's.
    act(() => setStart(null, { folder: '/home/me/kb/plans', library: { id: 'kb', path: 'plans', machineName: 'box' } }))
    await waitFor(async () => expect(await folderChip()).toHaveTextContent('plans'))
    fireEvent.click(await folderChip())
    const field = await folderField()
    fireEvent.change(field, { target: { value: '/home/me/other' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(startOf(null)).toEqual({ folder: '/home/me/other' }))
  })

  it('takes no other machine when that one is not there, and says so', async () => {
    studio({ machines: [own] })
    setStart(null, start)
    render(<Chat />)
    expect(await screen.findByTestId('pwcode-start-lost', {}, { timeout: 5000 })).toHaveTextContent('/data/runs is on gpu, which takes no new sessions now.')
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(startOf(null)).toEqual(start)
    expect(await machineChip()).not.toHaveTextContent('this computer')
    expect(screen.queryByTestId('agents-directory-chip')).toBeNull()
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMachine: 'm2', pwcodeFolder: '/data/runs', pwcodeLibrary: 'u-work', pwcodePath: 'runs' })
  })

  it('is the new chat\'s alone', () => {
    setStart(null, start)
    expect(startOf('c-old')).toEqual({})
    expect(firstMessageStart('c-old')).toEqual({})
    expect(bindLibraryStart('c-new')).toBe(true)
    expect(startOf('c-new')).toEqual(start)
    expect(startOf(null)).toEqual({})
    expect(bindLibraryStart('c-next')).toBe(false)
  })
})

describe('the machines while the platform lists them', () => {
  /** The Studio with its whole listing held until released: the own-only
   *  read answers at once, as the Studio does without the platform. */
  function slowStudio() {
    const asked: string[] = []
    let release: ((r: Response) => void) | undefined
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const ownOnly = { available: true, machine: 'studio', machines: [own], sessions: [], folder: '/home/me/kb', remote: false, partial: true }
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
      const url = new URL(req.url, 'http://studio.example')
      asked.push(`${req.method} ${url.pathname}${url.search}`)
      if (url.pathname === '/api/chat/pwcode/start') {
        if (url.searchParams.get('machines') === 'own') return json(ownOnly)
        return new Promise<Response>(r => { release = r })
      }
      if (url.pathname === '/api/chat/pwcode/start/machines/studio/directories') return json({ path: '/home/me/kb', home: '/home/me', entries: [] })
      return json({})
    }))
    return {
      asked,
      answer: (v: Record<string, unknown>, status = 200) => waitFor(() => expect(release).toBeTruthy())
        .then(() => act(async () => { release!(json({ ...ownOnly, partial: undefined, remote: true, ...v }, status)); await new Promise(r => setTimeout(r, 0)) })),
    }
  }
  const rowNames = async () => (await menuRows()).map(r => r.textContent ?? '')
  /** The open menu, once one of its rows says all of this. */
  const rowSays = (...words: string[]) => waitFor(async () => expect((await rowNames()).some(r => words.every(w => r.includes(w)))).toBe(true))

  it('offers the Studio\'s own machine at once, and says the clusters are loading', async () => {
    const s = slowStudio()
    render(<Chat />)
    expect(await machineChip()).toHaveTextContent('this computer')
    expect(await folderChip()).toHaveTextContent('kb')
    fireEvent.click(await machineChip())
    const rows = await rowNames()
    expect(rows[0]).toContain('box')
    expect(rows.some(r => r.includes('Loading clusters…'))).toBe(true)
    expect(rows.some(r => r.includes('No clusters'))).toBe(false)
    // The others arrive in the same menu.
    await s.answer({ machines: [own, gpu] })
    await waitFor(() => expect(document.body.textContent).toContain('gpu'))
    expect(document.body.textContent).not.toContain('Loading clusters…')
  })

  it('says why they could not be listed, with Retry, which asks again', async () => {
    const s = slowStudio()
    render(<Chat />)
    expect(await machineChip()).toHaveTextContent('this computer')
    await s.answer({ remoteError: 'ACTIVATE did not list your clusters just now.' })
    fireEvent.click(await machineChip())
    await rowSays('Could not list your clusters', 'ACTIVATE did not list your clusters just now.')
    const whole = () => s.asked.filter(a => a === 'GET /api/chat/pwcode/start').length
    expect(whole()).toBe(1)
    fireEvent.click(await screen.findByRole('menuitem', { name: /Retry/ }))
    await waitFor(() => expect(whole()).toBe(2))
    // The Studio's own machine stays chosen and usable meanwhile.
    expect(await machineChip()).toHaveTextContent('this computer')
  })

  it('says so when the Studio cannot answer at all', async () => {
    const s = slowStudio()
    render(<Chat />)
    expect(await machineChip()).toHaveTextContent('this computer')
    await s.answer({}, 502)
    fireEvent.click(await machineChip())
    await rowSays('Could not list your clusters', '502')
  })

  it('says No clusters only once the listing has come back with none', async () => {
    const s = slowStudio()
    render(<Chat />)
    fireEvent.click(await machineChip())
    expect((await rowNames()).some(r => r.includes('No clusters'))).toBe(false)
    await s.answer({ machines: [own] })
    await waitFor(() => expect(document.body.textContent).toContain('No clusters'))
  })

  it('keeps a machine chosen from the Library until the listing brings it', async () => {
    const s = slowStudio()
    setStart(null, { machine: { id: 'm2' }, folder: '/data/runs' })
    render(<Chat />)
    await screen.findByTestId('agents-finding-machines', {}, { timeout: 5000 }).catch(() => null)
    expect(startOf(null).machine?.id).toBe('m2')
    await s.answer({ machines: [own, gpu] })
    await waitFor(() => expect(screen.getByTestId('agents-machine-chip')).toHaveTextContent('gpu'))
    expect(startOf(null).machine?.id).toBe('m2')
  })
})

describe('shortcuts to the person\'s libraries in the folder picker', () => {
  type Shortcut = { library: string; label: string; path: string }
  /** The Studio, with each machine's shortcuts held until released. */
  function shortcutStudio(answers: Record<string, Shortcut[]>, libraries: unknown[] = [], signIn = true) {
    const asked: string[] = []
    const held = new Map<string, (r: Response) => void>()
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
      const url = new URL(req.url, 'http://studio.example')
      asked.push(`${req.method} ${url.pathname}`)
      const short = url.pathname.match(/^\/api\/chat\/pwcode\/start\/machines\/([^/]+)\/shortcuts$/)
      if (short) return new Promise<Response>(r => held.set(short[1], r))
      switch (url.pathname) {
        case '/api/config': return json({ signIn, libraries })
        case '/api/chat/pwcode/start': return json({ available: true, machine: 'studio', machines: [own, gpu], sessions: [], folder: '/home/me/kb' })
        case '/api/chat/pwcode/start/machines/studio/directories': return json({ path: '/home/me/kb', home: '/home/me', entries: [{ name: 'notes' }, { name: 'reports' }] })
        case '/api/chat/pwcode/start/machines/m2/directories': return json({ path: '/home/me', home: '/home/me', entries: [{ name: 'runs' }] })
        default: return json({})
      }
    }))
    return {
      asked,
      release: async (machine: string, more: Record<string, unknown> = {}) => {
        await waitFor(() => expect(held.has(machine)).toBe(true), { timeout: 5000 })
        await act(async () => {
          held.get(machine)!(json({ shortcuts: answers[machine] ?? [], ...more }))
          await new Promise(r => setTimeout(r, 0))
        })
      },
    }
  }
  /** The chat, with the configuration read again: it is kept between
   *  tests, and these name libraries from it. */
  const renderChat = () => {
    const out = render(<Chat />)
    act(() => { window.dispatchEvent(new Event('ade:config-changed')) })
    return out
  }
  const openPicker = async () => {
    fireEvent.click(await folderChip())
    return screen.findByRole('listbox', {}, { timeout: 5000 })
  }
  const libs = [
    { id: 'kb', label: 'Team notes', primary: true, writable: false, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false } },
    { id: 'u-space', label: 'Scratch', primary: false, writable: true, pinned: false, source: true, caps: { index: true, fullText: true, vectors: false }, space: true, site: 'pw://ops/box' },
  ]

  it('lists the folders while the shortcuts are found, then shows each library by its name and path, first', async () => {
    const s = shortcutStudio({ studio: [
      { library: 'kb', label: 'Knowledge Base', path: '/home/me/kb' },
      { library: 'u-space', label: 'My library', path: '/home/me/space' },
    ] }, libs)
    renderChat()
    await openPicker()
    expect(screen.getByTestId('directory-shortcuts-finding')).toHaveTextContent('Finding your libraries')
    expect(screen.queryByTestId('directory-shortcuts')).toBeNull()
    // The folder field works before the shortcuts come: a path typed is used.
    const field = folderFieldNow()
    fireEvent.change(field, { target: { value: '/home/me/kb/reports' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(firstMessageStart(null).pwcodeFolder).toBe('/home/me/kb/reports'))
    await openPicker()
    await s.release('studio')
    const group = await screen.findByTestId('directory-shortcuts')
    const shown = within(group).getAllByTestId('directory-shortcut').map(e => e.textContent)
    // By the names the person sees, the renamed one by its new name, and
    // the shared main library marked as such.
    expect(shown).toEqual(['Team notes (shared)/home/me/kb', 'Scratch/home/me/space'])
    expect(screen.queryByTestId('directory-shortcuts-finding')).toBeNull()
    // Before the folders, in the one list the keys move through.
    const options = within(screen.getByRole('listbox')).getAllByRole('option')
    expect(options[0]).toHaveTextContent('Team notes')
    expect(options[1]).toHaveTextContent('Scratch')
  })

  it('leaves Enter on the folder shown, with the shortcuts a key above it', async () => {
    const s = shortcutStudio({ studio: [{ library: 'u-space', label: 'My library', path: '/home/me/space' }] }, libs)
    renderChat()
    await openPicker()
    await s.release('studio')
    await screen.findByTestId('directory-shortcuts')
    const field = folderFieldNow()
    const active = () => document.getElementById(field.getAttribute('aria-activedescendant') ?? '')?.textContent ?? ''
    await waitFor(() => expect(active()).toContain('/home/me/kb'))
    expect(active()).not.toContain('Scratch')
    fireEvent.keyDown(field, { key: 'ArrowUp' })
    await waitFor(() => expect(active()).toContain('Scratch'))
    fireEvent.keyDown(field, { key: 'Enter' })
    await waitFor(() => expect(firstMessageStart(null).pwcodeFolder).toBe('/home/me/space'))
  })

  it('sets the folder to the one picked', async () => {
    const s = shortcutStudio({ studio: [{ library: 'u-space', label: 'My library', path: '/home/me/space' }] }, libs)
    renderChat()
    await openPicker()
    await s.release('studio')
    fireEvent.click(await screen.findByText('Scratch'))
    await waitFor(() => expect(firstMessageStart(null)).toEqual({ pwcodeMode: 'auto', pwcodeFolder: '/home/me/space' }))
    expect(await folderChip()).toHaveTextContent('space')
  })

  it('narrows them to what is typed', async () => {
    const s = shortcutStudio({ studio: [
      { library: 'kb', label: 'Knowledge Base', path: '/home/me/kb' },
      { library: 'u-space', label: 'My library', path: '/home/me/space' },
    ] }, libs)
    renderChat()
    await openPicker()
    await s.release('studio')
    await screen.findByTestId('directory-shortcuts')
    fireEvent.change(folderFieldNow(), { target: { value: 'scr' } })
    await waitFor(() => expect(within(screen.getByTestId('directory-shortcuts')).getAllByTestId('directory-shortcut').map(e => e.textContent)).toEqual(['Scratch/home/me/space']))
    fireEvent.change(folderFieldNow(), { target: { value: '~/k' } })
    await waitFor(() => expect(within(screen.getByTestId('directory-shortcuts')).getAllByTestId('directory-shortcut').map(e => e.textContent)).toEqual(['Team notes (shared)/home/me/kb']))
  })

  it('says the libraries over ssh show once piko on this computer answers, where the Studio left them out for it', async () => {
    const s = shortcutStudio({ studio: [{ library: 'kb', label: 'Knowledge Base', path: '/home/me/kb' }] }, libs)
    renderChat()
    await openPicker()
    await s.release('studio', { notAnswering: true })
    expect(await screen.findByTestId('directory-shortcuts-note')).toHaveTextContent('Your libraries reached over ssh show once piko on this computer answers.')
    expect(await screen.findByTestId('directory-shortcuts')).toHaveTextContent('/home/me/kb')
  })

  it('has none where no library is on the machine, and asks for each machine\'s own', async () => {
    const s = shortcutStudio({ studio: [{ library: 'kb', label: 'Knowledge Base', path: '/home/me/kb' }], m2: [] }, libs)
    renderChat()
    await s.release('studio')
    await chooseMachine(/^gpu/)
    await openPicker()
    expect(screen.getByTestId('directory-shortcuts-finding')).toBeInTheDocument()
    await s.release('m2')
    await waitFor(() => expect(screen.queryByTestId('directory-shortcuts-finding')).toBeNull())
    expect(screen.queryByTestId('directory-shortcuts')).toBeNull()
    expect(s.asked).toContain('GET /api/chat/pwcode/start/machines/m2/shortcuts')
  })
})

describe('a machine whose piko is not signed in to ACTIVATE', () => {
  const message = 'piko on gpu is not signed in to ACTIVATE, so it cannot reach a model.\n\nPress Sign piko in on gpu and approve the code it shows in your browser, as yourself. The sign-in is saved in your home folder on gpu.\n\nOr sign it in by hand:\n\n1. Open a terminal on gpu.\n2. Run `pw auth platform.example` and enter the code it shows in a browser.\n3. Press Check again.'
  const unsignedGpu = { ...gpu, signIn: { state: 'signed_out', machine: 'gpu', machineId: 'm2', label: 'piko not signed in to ACTIVATE', message } }

  it('is marked in the machine menu, and chosen, says so with the steps before a first message', async () => {
    studio({ machines: [own, unsignedGpu] })
    render(<Chat />)
    fireEvent.click(await machineChip())
    const rows = await menuRows()
    const row = rows.find(r => /^gpu/.test(r.textContent ?? ''))
    expect(row).toHaveTextContent('piko not signed in to ACTIVATE')
    expect(row?.querySelector('[data-testid="pwcode-signin-mark"]')).not.toBeNull()
    expect(rows[0].querySelector('[data-testid="pwcode-signin-mark"]')).toBeNull()
    fireEvent.click(row as HTMLElement)
    const note = await screen.findByTestId('pwcode-start-signin')
    expect(note).toHaveTextContent('Open a terminal on gpu.')
    expect(note.querySelector('code')?.textContent).toBe('pw auth platform.example')
    // Signing it in from the Studio is offered first, after the line that says why.
    const offer = within(note).getByTestId('pwcode-device-start')
    expect(offer).toHaveTextContent('Sign piko in on gpu')
    expect(offer.compareDocumentPosition(within(note).getByText('Open a terminal on gpu.')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('goes once Check again finds it signed in', async () => {
    const asked = studio({ machines: [own, unsignedGpu] })
    const stub = vi.mocked(fetch)
    const answer = stub.getMockImplementation()!
    stub.mockImplementation(async (input, init) => {
      const url = new URL(String(input instanceof Request ? input.url : input), 'http://studio.example')
      if (url.pathname === '/api/chat/pwcode/signin/check') {
        asked.push(`POST ${url.pathname} ${String(init?.body)}`)
        return new Response(JSON.stringify({ state: 'signed_in', machine: 'gpu', machineId: 'm2', user: 'alex' }), { status: 200 })
      }
      return answer(input, init)
    })
    render(<Chat />)
    await chooseMachine(/^gpu/)
    fireEvent.click(within(await screen.findByTestId('pwcode-start-signin')).getByTestId('pwcode-signin-check'))
    await waitFor(() => expect(screen.queryByTestId('pwcode-start-signin')).toBeNull())
    expect(asked).toContain('POST /api/chat/pwcode/signin/check {"machine":"m2"}')
  })
})

describe('how piko on the machine stands, as the page opens', () => {
  const message = 'piko on box is not signed in to ACTIVATE, so it cannot reach a model.\n\nPress Sign piko in on box and approve the code it shows in your browser, as yourself.\n\nOr sign it in by hand:\n\n1. Open a terminal on box.'
  const unsigned = { state: 'signed_out', machine: 'box', machineId: 'studio', message }
  const signedIn = { state: 'signed_in', machine: 'box', machineId: 'studio', user: 'alex' }

  it('says it is checking before the machines are listed, then what it found, and holds a send until it is signed in', async () => {
    let signIn: object = { state: 'checking', machine: 'box', machineId: 'studio' }
    const asked = studio({ now: () => ({ signIn, device: null }), check: () => signedIn, listing: new Promise(() => {}) })
    render(<Chat id="c1" />)
    expect(await screen.findByTestId('pwcode-start-checking')).toHaveTextContent('Checking whether piko on box is signed in')
    expect(holdForSignIn(document)).toBe(false)
    signIn = unsigned
    const note = await screen.findByTestId('pwcode-start-signin', {}, { timeout: 3000 })
    expect(note).toHaveTextContent('piko on box is not signed in to ACTIVATE')
    expect(screen.queryByTestId('pwcode-start-checking')).toBeNull()
    // A send is held, and looks for a sign-in made at the machine meanwhile.
    expect(holdForSignIn(document)).toBe(true)
    expect(screen.getByTestId('pwcode-device-start')).toHaveFocus()
    await waitFor(() => expect(screen.queryByTestId('pwcode-start-signin')).toBeNull())
    expect(asked).toContain('POST /api/chat/pwcode/signin/check')
    expect(holdForSignIn(document)).toBe(false)
  })

  it('lets a send it held go, where piko turns out not to be offered a moment later, so the chat says why', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const asked = studio({ now: () => ({ signIn: unsigned, device: null }), check: () => unsigned })
      // The Studio finds piko there not offered once it has asked afresh.
      const answer = vi.mocked(fetch).getMockImplementation()!
      vi.mocked(fetch).mockImplementation(async (input, init) => {
        const url = new URL(String(input instanceof Request ? input.url : input), 'http://studio.example')
        if (url.pathname === '/api/chat/pwcode/start' && url.searchParams.get('check') === '1') {
          asked.push(`GET ${url.pathname}${url.search}`)
          return new Response(JSON.stringify({ available: false, reason: 'piko on box does not say which ACTIVATE platform it runs on.', machines: [], sessions: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
        }
        return answer(input, init)
      })
      const sent: string[] = []
      // The chat's composer, whose sends the row holds as ChatView does.
      function Held() {
        const canvas = useRef<HTMLDivElement>(null)
        const box = useRef<HTMLTextAreaElement>(null)
        const send = () => { if (box.current?.value) { sent.push(box.current.value); box.current.value = '' } }
        return (
          <div ref={canvas} className="chat-canvas" data-engine="pwcode"
            onKeyDownCapture={e => { if (e.key === 'Enter' && holdForSignIn(canvas.current, e.target)) { e.preventDefault(); e.stopPropagation() } }}
            onClickCapture={e => { if ((e.target as Element).closest('button')?.getAttribute('aria-label')?.startsWith('Send') && holdForSignIn(canvas.current, e.target)) { e.preventDefault(); e.stopPropagation() } }}>
            <div className="chat-composer-dock"><div><div className="relative"><div className="chat-composer">
              <textarea ref={box} aria-label="Ask" onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); send() } }} />
              <button type="button" aria-label="Send message (Enter)" onClick={send}>Send</button>
            </div></div></div></div>
            <NewChatTargetSlot conversationId={null} hasSession={false} persona={null} canvas={canvas} />
          </div>
        )
      }
      render(<Held />)
      await screen.findByTestId('pwcode-start-signin', {}, { timeout: 3000 })
      // Pressed a couple of seconds before the row reads again.
      await act(async () => { await vi.advanceTimersByTimeAsync(QUIET_AGAIN_MS - 2000) })
      const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
      fireEvent.change(box, { target: { value: 'first words' } })
      fireEvent.keyDown(box, { key: 'Enter' })
      expect(sent).toEqual([])
      expect(box.value).toBe('first words')
      expect(screen.getByTestId('pwcode-start-signin')).toBeTruthy()
      await act(async () => { await vi.advanceTimersByTimeAsync(2500) })
      await waitFor(() => expect(screen.queryByTestId('pwcode-start-signin')).toBeNull())
      await waitFor(() => expect(sent).toEqual(['first words']))
    } finally { vi.useRealTimers() }
  })

  it('keeps a send it held where the row goes later than a moment after', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      studio({ now: () => ({ signIn: unsigned, device: null }) })
      render(<Chat id="c1" />)
      await screen.findByTestId('pwcode-start-signin', {}, { timeout: 3000 })
      const composer = document.querySelector('.chat-composer')!
      const textarea = composer.querySelector('textarea')!
      textarea.value = 'first words'
      const button = document.createElement('button')
      button.setAttribute('aria-label', 'Send message')
      let pressed = 0
      button.addEventListener('click', () => { pressed++ })
      composer.append(button)
      expect(holdForSignIn(document, textarea)).toBe(true)
      await act(async () => { await vi.advanceTimersByTimeAsync(HELD_LET_GO_MS + 100) })
      letHeldSendGo()
      expect(pressed).toBe(0)
    } finally { vi.useRealTimers() }
  })

  it('shows a code that waits for approval after a reload, and nothing else to do', async () => {
    const device = { state: 'waiting', machine: 'box', url: 'https://platform.example/device', code: 'WXYZ-1234' }
    studio({ now: () => ({ signIn: unsigned, device }) })
    render(<Chat id="c1" />)
    // At once, from what /now said: the code is not asked for again first.
    expect(await screen.findByTestId('pwcode-device-code')).toHaveTextContent('WXYZ-1234')
    const note = screen.getByTestId('pwcode-start-signin')
    expect(note).not.toHaveTextContent('Press Sign piko in on')
    expect(screen.queryByText('Or sign it in by hand')).toBeNull()
    expect(screen.queryByTestId('pwcode-signin-check')).toBeNull()
  })

  it('says a machine that cannot be reached is just that, with what ssh said folded', async () => {
    studio({ now: () => ({ signIn: { state: 'unknown', unreached: true, machine: 'box', machineId: 'studio', message: 'The Studio cannot reach box now.', detail: 'cluster is not running' } }) })
    render(<Chat id="c1" />)
    const note = await screen.findByTestId('pwcode-start-unreached')
    expect(note).toHaveTextContent('The Studio cannot reach box now.')
    expect(note).not.toHaveTextContent('not signed in')
    expect(note.querySelector('details')).not.toHaveAttribute('open')
    expect(screen.queryByTestId('pwcode-device-start')).toBeNull()
  })
})

describe('a new chat while piko on this computer is not answering yet (both its daemons silent)', () => {
  const REASON = 'piko on this computer is not answering now. It may be busy, or the computer may have just woken up. Try again in a moment.'
  let stalled = true
  let sent: string[] = []
  /** A fresh ask (check=1) waits for this, where set. */
  let askGate: Promise<void> | null = null
  let held = 0
  /** Only a fresh ask finds piko silent: the Studio still holds it as
   *  answering, as it does for a while after it last asked. */
  let freshOnly = false
  function stalledStudio(o: { freshOnly?: boolean; stalled?: boolean } = {}) {
    stalled = o.stalled ?? true
    freshOnly = !!o.freshOnly
    sent = []
    askGate = null
    held = 0
    const asked = studio()
    const fetchNow = globalThis.fetch as unknown as (i: RequestInfo | URL, init?: RequestInit) => Promise<Response>
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
      if (url.pathname === '/api/chat/pwcode/start' && url.searchParams.get('check') === '1' && askGate) { held++; await askGate }
      if (url.pathname === '/api/chat/pwcode/start' && stalled && (!freshOnly || url.searchParams.get('check') === '1')) {
        asked.push(`GET ${url.pathname}${url.search}`)
        return new Response(JSON.stringify({ available: false, stalled: true, reason: REASON, machines: [], sessions: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      return fetchNow(input, init)
    }))
    return asked
  }
  /** The chat with a composer that sends what its box holds. */
  function ChatSends({ composer = 1, words }: { composer?: number; words?: string } = {}) {
    const canvas = useRef<HTMLDivElement>(null)
    const box = useRef<HTMLTextAreaElement>(null)
    // Sends what its box holds, and empties it, as the composer does.
    const send = () => { if (box.current?.value) { sent.push(box.current.value); box.current.value = '' } }
    return (
      <div ref={canvas} className="chat-canvas" data-engine="pwcode">
        <div className="chat-composer-dock"><div><div className="relative"><div className="chat-composer" key={composer}>
          <textarea ref={box} aria-label="Ask" defaultValue={words} onKeyDown={e => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); send() } }} />
          <button type="button" aria-label="Send message (Enter)" onClick={send}>Send</button>
        </div></div></div></div>
        <NewChatTargetSlot conversationId={null} hasSession={false} persona={null} canvas={canvas} />
      </div>
    )
  }
  const checks = (asked: string[]) => asked.filter(a => a.includes('machines=own') && a.includes('check=1')).length
  afterEach(() => { delete chat.models })

  it('says so where the row was, and that the Studio can go on now where it has a model', async () => {
    chat.models = [{ id: 'gw-1m' }]
    stalledStudio()
    render(<ChatSends />)
    expect(await screen.findByTestId('pwcode-start-stalled')).toHaveTextContent(`${STALLED_SAY} ${STUDIO_GOES_ON}`)
    expect(screen.getByTestId('pwcode-start-stalled').textContent).not.toMatch(/restart/i)
  })

  it('says nothing of the Studio where it has no model of its own', async () => {
    stalledStudio()
    render(<ChatSends />)
    expect(await screen.findByTestId('pwcode-start-stalled')).toHaveTextContent(new RegExp(`^${STALLED_SAY.replace(/[.;]/g, '\\$&')}$`))
  })

  it('keeps a first message in the box: Send asks piko afresh first, and goes on once piko answers', async () => {
    const asked = stalledStudio()
    watchAnswers()
    render(<ChatSends />)
    await screen.findByTestId('pwcode-start-stalled')
    const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
    fireEvent.change(box, { target: { value: 'first words' } })
    const before = checks(asked)
    fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    await waitFor(() => expect(checks(asked)).toBe(before + 1))
    // A Send while its ask is out is the same one: this is the next.
    await answersIn()
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(checks(asked)).toBe(before + 2))
    await answersIn()
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(sent).toEqual([])
    expect(box.value).toBe('first words')
    expect(screen.getByTestId('pwcode-start-stalled')).toBeTruthy()
    // piko answers: the next Send asks, finds it, and goes on, once.
    stalled = false
    fireEvent.keyDown(box, { key: 'Enter' })
    await waitFor(() => expect(sent).toEqual(['first words']))
    expect(checks(asked)).toBe(before + 3)
    await waitFor(() => expect(screen.queryByTestId('pwcode-start-stalled')).toBeNull())
    expect(await machineChip()).toHaveTextContent(/computer$/)
  })

  /** A Send pressed while piko is not answering, whose fresh ask waits until `answer`, when piko answers. */
  async function sendWhileAsking() {
    await screen.findByTestId('pwcode-start-stalled')
    const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
    fireEvent.change(box, { target: { value: 'first words' } })
    let open = () => {}
    askGate = new Promise<void>(r => { open = r })
    fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    await waitFor(() => expect(held).toBe(1))
    return { box, answer: async () => { stalled = false; askGate = null; await act(async () => { open(); await new Promise(r => setTimeout(r, 100)) }) } }
  }

  it('takes a Send pressed the moment the row that says so is drawn', async () => {
    const asked = stalledStudio()
    render(<ChatSends words="first words" />)
    // Pressed as the row is committed, before React's later effects run.
    let pressed = false
    const mo = new MutationObserver(() => {
      if (pressed || !document.querySelector('[data-testid="pwcode-start-stalled"]')) return
      pressed = true
      fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    })
    mo.observe(document.body, { childList: true, subtree: true })
    try {
      await waitFor(() => expect(pressed).toBe(true))
    } finally { mo.disconnect() }
    await waitFor(() => expect(checks(asked)).toBe(1))
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(sent).toEqual([])
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' }).value).toBe('first words')
  })

  it('sends what was pressed once, where piko answers the ask it waits on', async () => {
    stalledStudio()
    render(<ChatSends />)
    const { answer } = await sendWhileAsking()
    await answer()
    await waitFor(() => expect(sent).toEqual(['first words']))
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(sent).toEqual(['first words'])
  })

  it('sends nothing where Studio was chosen while the ask was out, and the words stay', async () => {
    stalledStudio()
    render(<ChatSends />)
    const { box, answer } = await sendWhileAsking()
    await act(async () => { document.querySelector('.chat-canvas')!.setAttribute('data-engine', 'studio'); await new Promise(r => setTimeout(r, 50)) })
    await waitFor(() => expect(screen.queryByTestId('pwcode-start-stalled')).toBeNull())
    await answer()
    expect(sent).toEqual([])
    expect(box.value).toBe('first words')
  })

  it('sends nothing where the composer it was pressed in went while the ask was out', async () => {
    stalledStudio()
    const page = render(<ChatSends />)
    const { answer } = await sendWhileAsking()
    page.rerender(<ChatSends composer={2} words="first words" />)
    await answer()
    expect(sent).toEqual([])
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' }).value).toBe('first words')
  })

  it('sends nothing where the words changed while the ask was out, and the new words stay', async () => {
    stalledStudio()
    render(<ChatSends />)
    const { box, answer } = await sendWhileAsking()
    fireEvent.change(box, { target: { value: 'other words' } })
    await answer()
    expect(sent).toEqual([])
    expect(box.value).toBe('other words')
  })

  it('sends the words pressed where more was typed after them while the ask was out, and keeps that as text of its own', async () => {
    stalledStudio()
    render(<ChatSends />)
    const { box, answer } = await sendWhileAsking()
    fireEvent.change(box, { target: { value: 'first wordsmore words' } })
    await answer()
    await waitFor(() => expect(sent).toEqual(['first words']))
    await waitFor(() => expect(box.value).toBe('more words'))
  })

  it('keeps the words where piko still does not answer, and what was typed after them goes on a line of its own', async () => {
    stalledStudio()
    render(<ChatSends />)
    await screen.findByTestId('pwcode-start-stalled')
    const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
    fireEvent.change(box, { target: { value: 'first words' } })
    let open = () => {}
    askGate = new Promise<void>(r => { open = r })
    fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
    await waitFor(() => expect(held).toBe(1))
    fireEvent.change(box, { target: { value: 'first wordsmore words' } })
    askGate = null
    await act(async () => { open(); await new Promise(r => setTimeout(r, 100)) })
    await waitFor(() => expect(box.value).toBe('first words\nmore words'))
    expect(sent).toEqual([])
  })

  it('learns by itself, within 10 s, that piko stopped answering after the row was drawn', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      stalledStudio({ stalled: false })
      render(<ChatSends />)
      expect(await machineChip()).toHaveTextContent(/computer$/)
      // piko stops answering; the Studio still says it answers to all but a fresh ask.
      stalled = true; freshOnly = true
      await act(async () => { await vi.advanceTimersByTimeAsync(QUIET_AGAIN_MS + 100) })
      await waitFor(() => expect(screen.getByTestId('pwcode-start-stalled')).toBeTruthy())
      expect(screen.queryByTestId('agents-machine-chip')).toBeNull()
    } finally { vi.useRealTimers() }
  })

  /** Nothing heard of piko for longer than lets a Send go at once: the page
   *  hidden meanwhile, so the row asked nothing. Needs fake timers. */
  async function heardLongAgo() {
    Object.defineProperty(document, 'hidden', { value: true, configurable: true })
    try { await act(async () => { await vi.advanceTimersByTimeAsync(SEND_FRESH_MS + 1000) }) }
    finally { Object.defineProperty(document, 'hidden', { value: false, configurable: true }) }
  }

  it('keeps the words of a Send in the box, with the line, where nothing was heard lately and piko turns out not to answer, and sends them once after it answers', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      stalledStudio({ stalled: false })
      render(<ChatSends />)
      expect(await machineChip()).toHaveTextContent(/computer$/)
      await heardLongAgo()
      stalled = true; freshOnly = true
      const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
      fireEvent.change(box, { target: { value: 'first words' } })
      fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
      expect(await screen.findByTestId('pwcode-start-stalled')).toBeTruthy()
      await act(async () => { await vi.advanceTimersByTimeAsync(50) })
      expect(sent).toEqual([])
      expect(box.value).toBe('first words')
      stalled = false
      fireEvent.keyDown(box, { key: 'Enter' })
      await waitFor(() => expect(sent).toEqual(['first words']))
      await act(async () => { await vi.advanceTimersByTimeAsync(100) })
      expect(sent).toEqual(['first words'])
    } finally { vi.useRealTimers() }
  })

  it('sends at once, asking nothing, where piko was said to answer a moment ago, and what is typed next is text of its own', async () => {
    stalledStudio({ stalled: false })
    render(<ChatSends />)
    expect(await machineChip()).toHaveTextContent(/computer$/)
    const freshAsks = () => vi.mocked(fetch).mock.calls.filter(([u]) => String(u instanceof Request ? u.url : u).includes('check=1')).length
    const before = freshAsks()
    const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
    fireEvent.change(box, { target: { value: 'first words' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(sent).toEqual(['first words'])
    fireEvent.change(box, { target: { value: 'more words' } })
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(sent).toEqual(['first words'])
    expect(box.value).toBe('more words')
    expect(freshAsks()).toBe(before)
  })

  it('goes on where nothing was heard lately and the Studio gives another reason than piko not answering, which the chat then says', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const asked = stalledStudio({ stalled: false })
      render(<ChatSends />)
      expect(await machineChip()).toHaveTextContent(/computer$/)
      await heardLongAgo()
      const fetchNow = globalThis.fetch as unknown as (i: RequestInfo | URL, init?: RequestInit) => Promise<Response>
      vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input instanceof Request ? input.url : input)
        if (url.includes('/api/chat/pwcode/start') && url.includes('check=1')) {
          asked.push(url)
          return new Response(JSON.stringify({ available: false, reason: 'pw on this computer is not signed in to ACTIVATE.', machines: [], sessions: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })
        }
        return fetchNow(input, init)
      }))
      const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
      fireEvent.change(box, { target: { value: 'first words' } })
      fireEvent.keyDown(box, { key: 'Enter' })
      await waitFor(() => expect(sent).toEqual(['first words']))
      expect(asked.some(u => u.includes('check=1'))).toBe(true)
    } finally { vi.useRealTimers() }
  })

  it('sends after a few seconds where nothing was heard lately, piko was said to answer, and the ask a Send makes does not come back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let open = () => {}
    try {
      stalledStudio({ stalled: false })
      render(<ChatSends />)
      expect(await machineChip()).toHaveTextContent(/computer$/)
      await heardLongAgo()
      askGate = new Promise<void>(r => { open = r })
      const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
      fireEvent.change(box, { target: { value: 'first words' } })
      fireEvent.keyDown(box, { key: 'Enter' })
      await waitFor(() => expect(held).toBe(1))
      await act(async () => { await vi.advanceTimersByTimeAsync(SEND_ASK_MS - 1000) })
      expect(sent).toEqual([])
      await act(async () => { await vi.advanceTimersByTimeAsync(1100) })
      await waitFor(() => expect(sent).toEqual(['first words']))
      // The ask that comes back late sends nothing more.
      askGate = null
      await act(async () => { open(); await vi.advanceTimersByTimeAsync(100) })
      expect(sent).toEqual(['first words'])
    } finally { askGate = null; open(); vi.useRealTimers() }
  })

  it('keeps the words where piko was said not to answer and the ask a Send makes does not come back', async () => {
    stalledStudio()
    render(<ChatSends />)
    let open = () => {}
    try {
      await screen.findByTestId('pwcode-start-stalled')
      const box = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Ask' })
      fireEvent.change(box, { target: { value: 'first words' } })
      askGate = new Promise<void>(r => { open = r })
      fireEvent.click(screen.getByRole('button', { name: /^Send/ }))
      await waitFor(() => expect(held).toBe(1))
      await act(async () => { await new Promise(r => setTimeout(r, SEND_ASK_MS + 300)) })
      expect(sent).toEqual([])
      expect(box.value).toBe('first words')
    } finally { askGate = null; open() }
  }, SEND_ASK_MS + 8000)

  it('goes by itself once piko answers, asking afresh every 10 s meanwhile', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const asked = stalledStudio()
      watchAnswers()
      render(<ChatSends />)
      await screen.findByTestId('pwcode-start-stalled')
      const before = checks(asked)
      await clock(QUIET_AGAIN_MS * 2 + 500)
      expect(checks(asked)).toBe(before + 2)
      stalled = false
      await clock(QUIET_AGAIN_MS + 100)
      await waitFor(() => expect(screen.queryByTestId('pwcode-start-stalled')).toBeNull())
      expect(await machineChip()).toHaveTextContent(/computer$/)
      expect(sent).toEqual([])
    } finally { vi.useRealTimers() }
  })
})
