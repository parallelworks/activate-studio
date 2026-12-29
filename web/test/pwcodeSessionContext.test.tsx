import { useState, type ReactNode } from 'react'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { IntlProvider } from 'use-intl'
import { loadPwCodeMessages, type PwCodeMessages } from '@parallelworks/piko'
import type { TodoItem } from '@parallelworks/ui/ai'

const api = vi.hoisted(() => ({
  states: [] as { url: string; state: string | undefined }[],
  listing: undefined as unknown,
  removeSessionDirectory: vi.fn(async () => ({})),
}))
vi.mock('../src/pwcode/api', () => ({
  pwCode: {
    useSessionPullRequestStates: () => api.states,
    useSessions: () => ({ data: api.listing }),
    removeSessionDirectory: api.removeSessionDirectory,
  },
}))
vi.mock('../src/pwcode/PWCodeSession', () => ({ describeError: (e: unknown) => String(e) }))
// The app's window: the terminal program it found ('' in a browser tab),
// and what Open in a terminal asked of it.
const shell = vi.hoisted(() => ({
  program: '',
  open: vi.fn(async (_id: string) => {}),
}))
vi.mock('../src/nativeShell', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../src/nativeShell')>()),
  terminalProgram: () => Promise.resolve(shell.program),
  openPikoTerminal: (id: string) => shell.open(id),
}))

// The server's answer on piko in the Studio's terminal, and the page's ask
// that the panel open it.
const term = vi.hoisted(() => ({
  ready: { ok: false, why: '', standing: true } as { ok: true } | { ok: false; why: string; standing: boolean },
  asked: [] as string[],
  pending: false,
  // Set, each ask waits for its own resolve, in the order asked.
  held: null as null | ((r: { ok: true } | { ok: false; why: string; standing: boolean }) => void)[],
  open: vi.fn(),
}))
vi.mock('../src/terminal/socket', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../src/terminal/socket')>()),
  pikoReady: (session: string) => {
    term.asked.push(session)
    if (term.held) { const held = term.held; return new Promise(res => { held.push(res) }) }
    return term.pending ? new Promise(() => {}) : Promise.resolve(term.ready)
  },
  openPikoInTerminal: (detail: unknown) => term.open(detail),
}))

import { SessionContextRow } from '../src/pwcode/session/ContextRow'
import { SessionTasks } from '../src/pwcode/session/SessionTasks'
import { UsageLimitWait } from '../src/pwcode/session/UsageLimitWait'
import { TerminalHandoff } from '../src/pwcode/session/TerminalHandoff'

let messages: PwCodeMessages
beforeAll(async () => { messages = await loadPwCodeMessages('en') })
beforeEach(() => {
  api.states = []
  api.listing = undefined
  api.removeSessionDirectory.mockClear()
  shell.program = ''
  shell.open.mockReset()
  shell.open.mockImplementation(async () => {})
  term.ready = { ok: false, why: '', standing: true }
  term.asked = []
  term.pending = false
  term.held = null
  term.open.mockClear()
})

function withIntl(node: ReactNode) {
  return render(<IntlProvider locale="en" messages={messages} timeZone="UTC">{node}</IntlProvider>)
}

const pr = (n: number) => `https://github.com/example/repo/pull/${n}`

describe('The session context row', () => {
  it("names the session's machine and folder, and lists and removes an added directory", async () => {
    withIntl(
      <SessionContextRow machine="m1" sessionId="s1" machineName="gpu-box" workspace="/home/user/project"
        added={[{ path: '/data/shared' }]} allowed={[]} pullRequests={null} />,
    )
    const chip = screen.getByTestId('pwcode-workspace')
    expect(chip).toHaveTextContent('gpu-box:project')
    expect(chip).toHaveAttribute('title', 'gpu-box:/home/user/project')
    // Its machine is not one the Studio knows: its own name, and a glyph.
    expect(chip.querySelector('svg.code-machine-icon')).not.toBeNull()
    expect(chip.querySelector('img')).toBeNull()
    expect(screen.getByTestId('pwcode-added-directory')).toHaveTextContent('/data/shared')

    fireEvent.click(screen.getByTestId('pwcode-added-directory'))
    const row = await screen.findByTestId('pwcode-directory-row')
    expect(screen.getByText('Original working directory')).toBeInTheDocument()
    fireEvent.click(within(row).getByRole('button'))
    await waitFor(() => expect(api.removeSessionDirectory).toHaveBeenCalledWith('m1', 's1', '/data/shared'))
  })

  it('folds directories past the first two into a count', () => {
    withIntl(
      <SessionContextRow machine="m1" sessionId="s1" machineName="gpu-box" workspace="/w"
        added={[{ path: '/a' }, { path: '/b' }, { path: '/c' }, { path: '/d' }]} allowed={null} pullRequests={null} />,
    )
    const chips = screen.getAllByTestId('pwcode-added-directory')
    expect(chips).toHaveLength(2)
    expect(chips[1]).toHaveTextContent('+2')
  })

  it('shows open pull requests with their state and folds the done ones into a count', async () => {
    api.states = [
      { url: pr(1), state: 'open' },
      { url: pr(2), state: 'merged' },
      { url: pr(3), state: 'closed' },
    ]
    withIntl(
      <SessionContextRow machine="m1" sessionId="s1" machineName="gpu-box" workspace="/w"
        added={null} allowed={null} pullRequests={[pr(1), pr(2), pr(3)]} />,
    )
    const pills = screen.getAllByTestId('pwcode-pull-request')
    expect(pills).toHaveLength(1)
    expect(pills[0]).toHaveAttribute('href', pr(1))
    expect(within(pills[0]).getByTestId('pwcode-pull-request-open')).toBeInTheDocument()

    const more = screen.getByTestId('pwcode-pull-requests-more')
    expect(more).toHaveAttribute('data-group', 'done')
    fireEvent.click(more)
    await waitFor(() => expect(screen.getAllByTestId('pwcode-pull-request')).toHaveLength(3))
    expect(screen.getByRole('link', { name: /#2/ })).toHaveAttribute('href', pr(2))
  })
})

describe("The session's tasks", () => {
  const todos: TodoItem[] = [
    { content: 'Read the code', status: 'completed' },
    { content: 'Write the fix', activeForm: 'Writing the fix', status: 'in_progress' },
    { content: 'Run the tests', status: 'pending' },
  ]

  it('lists the tasks and, folded, names the running one', () => {
    function Host() {
      const [open, setOpen] = useState(true)
      return <SessionTasks todos={todos} open={open} onOpenChange={setOpen} />
    }
    withIntl(<Host />)
    const head = screen.getByRole('button', { expanded: true })
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
    fireEvent.click(head)
    expect(screen.queryAllByRole('listitem')).toHaveLength(0)
    expect(screen.getByRole('button', { expanded: false })).toHaveTextContent('Writing the fix')
  })
})

describe('The usage limit wait', () => {
  it('is a plain line without accounts, and opens them when it can', () => {
    const { unmount } = withIntl(<UsageLimitWait resumeAt={null} />)
    expect(screen.getByTestId('pwcode-usage-limit-wait').tagName).toBe('DIV')
    unmount()
    const onOpenAccounts = vi.fn()
    withIntl(<UsageLimitWait resumeAt={new Date(Date.now() + 3600_000).toISOString()} onOpenAccounts={onOpenAccounts} />)
    fireEvent.click(screen.getByTestId('pwcode-usage-limit-wait'))
    expect(onOpenAccounts).toHaveBeenCalledOnce()
  })
})

describe('The terminal handoff', () => {
  const listing = {
    machines: [{ id: 'm1', name: 'gpu-box', kind: 'resource', status: 'connected' }],
    sessions: [{ id: 's1', machineId: 'm1' }],
  }

  it('offers the attach command for a session on another computer', async () => {
    api.listing = listing
    withIntl(<TerminalHandoff machine="m1" sessionId="s1" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    expect(await screen.findByText('gpu-box/s1')).toBeInTheDocument()
  })

  it("gives the server's command for a session on this computer, which reaches the daemon it is in", async () => {
    const resume = 'XDG_STATE_HOME=/home/me/.pw-studio/e1 PW_CREDENTIALS_DIR=/home/me/.pw-studio/e1/none /home/me/.local/bin/pw code --resume s9'
    api.listing = {
      machines: [{ id: 'studio', name: 'box', hostname: 'box', kind: 'local', status: 'connected' }],
      sessions: [{ id: 's9', machineId: 'studio', resumeCommand: resume }],
    }
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    expect(await screen.findByText(/XDG_STATE_HOME=/)).toHaveTextContent('/home/me/.local/bin/pw code --resume s9')
    expect(screen.queryByText(/pw code -r/)).toBeNull()
  })

  const STUDIO = "Open in the Studio's terminal"
  const ARROW = 'Continue in a terminal'
  const notYet = { ok: false as const, why: 'piko has not answered in this chat yet, so a terminal has nothing to open.', standing: false }

  // Where the Studio's terminal can open the chat, the terminal button opens
  // it in one press, by the id alone; the arrow beside it has the commands.
  it("opens the chat in the Studio's terminal in one press, and keeps the commands behind the arrow", async () => {
    listed('activate-studio piko -r s9')
    shell.program = 'xterm'
    term.ready = { ok: true }
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" chatLabel="  Fix the build  " />)
    await act(async () => {})
    const studio = screen.getByRole('button', { name: STUDIO })
    const arrow = screen.getByRole('button', { name: ARROW })
    expect(studio.compareDocumentPosition(arrow) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    await act(async () => { fireEvent.click(studio) })
    expect(term.open.mock.calls).toEqual([[{ session: 's9', label: 'Fix the build' }]])
    expect(screen.queryByRole('dialog')).toBeNull()

    fireEvent.click(arrow)
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByRole('button', { name: 'Open in a terminal' })).toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: STUDIO })).toBeNull()
    expect(within(dialog).getByText(/activate-studio piko -r/)).toHaveTextContent('activate-studio piko -r s9')
  })

  // Where it never can here, one button gives the commands, as before.
  it('offers one button, with no arrow, where the Studio\'s terminal never opens a chat here', async () => {
    listed('activate-studio piko -r s9')
    term.ready = { ok: false, why: 'The terminal is switched off in Settings.', standing: true }
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => {})
    expect(screen.queryByRole('button', { name: STUDIO })).toBeNull()
    expect(screen.getAllByRole('button')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: ARROW }))
    expect(await screen.findByText(/activate-studio piko -r/)).toBeInTheDocument()
    expect(screen.queryByText(/switched off/)).toBeNull()
  })

  // The terminal switched on or off in Settings: the chat open now takes
  // the shape at once, with no press and no other chat.
  it('takes its shape again when the Studio\'s settings change', async () => {
    listed('activate-studio piko -r s9')
    term.ready = { ok: false, why: 'The terminal is switched off in Settings.', standing: true }
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => {})
    expect(screen.queryByRole('button', { name: STUDIO })).toBeNull()

    term.ready = { ok: true }
    await act(async () => { window.dispatchEvent(new Event('ade:config-changed')) })
    expect(screen.getByRole('button', { name: STUDIO })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: ARROW })).toBeInTheDocument()

    term.ready = { ok: false, why: 'The terminal is switched off in Settings.', standing: true }
    await act(async () => { window.dispatchEvent(new Event('ade:config-changed')) })
    expect(screen.queryByRole('button', { name: STUDIO })).toBeNull()
    expect(term.open).not.toHaveBeenCalled()
  })

  // Where it cannot for now, a press is not lost: it opens the commands
  // with the server's sentence.
  it("opens the commands with the server's sentence where the Studio's terminal cannot open the chat yet", async () => {
    listed('activate-studio piko -r s9')
    term.ready = notYet
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => {})
    const studio = screen.getByRole('button', { name: STUDIO })
    studio.focus()
    await act(async () => { fireEvent.click(studio) })
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/piko has not answered in this chat yet/)).toBeInTheDocument()
    expect(within(dialog).getByText(/activate-studio piko -r/)).toBeInTheDocument()
    expect(term.open).not.toHaveBeenCalled()
    fireEvent.keyDown(dialog, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: ARROW })))
  })

  // The answer changes while the chat is open (piko's first reply): a press
  // asks again and acts on that, never on the refusal it had.
  it('acts on a fresh answer at each press, not on the one the chat opened with', async () => {
    listed('activate-studio piko -r s9')
    term.ready = notYet
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" chatLabel="Fix" />)
    await act(async () => {})
    expect(term.asked).toEqual(['s9'])
    term.ready = { ok: true }
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: STUDIO })) })
    expect(term.asked).toEqual(['s9', 's9'])
    expect(term.open.mock.calls).toEqual([[{ session: 's9', label: 'Fix' }]])
    expect(screen.queryByRole('dialog')).toBeNull()

    term.ready = notYet
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: STUDIO })) })
    expect(term.open).toHaveBeenCalledTimes(1)
    expect(await screen.findByText(/piko has not answered in this chat yet/)).toBeInTheDocument()
  })

  it('opens one tab for two presses while the answer is out', async () => {
    listed('activate-studio piko -r s9')
    term.held = []
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => { term.held!.shift()!({ ok: true }) })
    const studio = screen.getByRole('button', { name: STUDIO })
    fireEvent.click(studio)
    fireEvent.click(studio)
    expect(term.held).toHaveLength(1)
    await act(async () => { term.held!.shift()!({ ok: true }) })
    expect(term.open).toHaveBeenCalledTimes(1)
  })

  it('opens nothing for a chat left while its answer was out', async () => {
    listed('activate-studio piko -r s9')
    term.held = []
    const { rerender } = withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" chatLabel="Old" />)
    await act(async () => { term.held!.shift()!({ ok: true }) })
    fireEvent.click(screen.getByRole('button', { name: STUDIO }))
    rerender(<IntlProvider locale="en" messages={messages} timeZone="UTC"><TerminalHandoff machine="studio" sessionId="s10" username="user" chatLabel="New" /></IntlProvider>)
    const [press, opening] = [term.held!.shift()!, term.held!.shift()!]
    await act(async () => { press({ ok: true }); opening({ ok: true }) })
    expect(term.open).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: STUDIO })) })
    await act(async () => { term.held!.shift()!({ ok: true }) })
    expect(term.open.mock.calls).toEqual([[{ session: 's10', label: 'New' }]])
  })

  // Opening another chat can unmount the composer instead.
  it('opens nothing for a chat closed while its answer was out', async () => {
    listed('activate-studio piko -r s9')
    term.held = []
    const { unmount } = withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => { term.held!.shift()!({ ok: true }) })
    fireEvent.click(screen.getByRole('button', { name: STUDIO }))
    unmount()
    await act(async () => { term.held!.shift()!({ ok: true }) })
    expect(term.open).not.toHaveBeenCalled()
  })

  it('reaches both by Tab, and Escape gives focus back to the arrow', async () => {
    listed('activate-studio piko -r s9')
    term.ready = { ok: true }
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    await act(async () => {})
    const studio = screen.getByRole('button', { name: STUDIO })
    const arrow = screen.getByRole('button', { name: ARROW })
    expect(studio.tabIndex).toBe(0)
    expect(arrow.tabIndex).toBe(0)
    arrow.focus()
    fireEvent.click(arrow)
    const dialog = await screen.findByRole('dialog')
    fireEvent.keyDown(dialog, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(arrow))
  })

  it("says why the Studio's terminal does not open it yet, behind the arrow too", async () => {
    listed('activate-studio piko -r s9')
    term.ready = notYet
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: ARROW }))
    expect(await screen.findByText(/piko has not answered in this chat yet/)).toBeInTheDocument()
    expect(screen.queryAllByRole('button', { name: STUDIO })).toHaveLength(1)
  })

  const resume = 'XDG_STATE_HOME=/home/me/.pw-studio/e1 PW_CREDENTIALS_DIR=/home/me/.pw-studio/e1/none /home/me/.local/bin/pw code --resume s9'
  const listed = (open?: string) => {
    api.listing = {
      machines: [{ id: 'studio', name: 'box', hostname: 'box', kind: 'local', status: 'connected' }],
      sessions: [{ id: 's9', machineId: 'studio', resumeCommand: resume, ...(open ? { openCommand: open } : {}) }],
    }
  }

  it("gives the launcher's command first, pw's under Details, and opens it in this computer's terminal by the id alone", async () => {
    listed('activate-studio piko -r s9')
    shell.program = 'xterm'
    const writeText = vi.fn(async () => {})
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    expect(await screen.findByText(/activate-studio piko -r/)).toHaveTextContent('activate-studio piko -r s9')
    const details = screen.getByText('Details').closest('details')!
    expect(details).not.toHaveAttribute('open')
    expect(within(details).getByText(/XDG_STATE_HOME=/)).toHaveTextContent('/home/me/.local/bin/pw code --resume s9')
    fireEvent.click(await screen.findByRole('button', { name: 'Open in a terminal' }))
    await waitFor(() => expect(shell.open).toHaveBeenCalledWith('s9'))
    expect(shell.open.mock.calls).toEqual([['s9']])
    fireEvent.click(screen.getByRole('button', { name: 'Copy command' }))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('activate-studio piko -r s9'))
    expect(await screen.findByRole('status')).toHaveTextContent('Copied.')
  })

  it("says why the window could not open the terminal", async () => {
    listed('activate-studio piko -r s9')
    shell.program = 'xterm'
    shell.open.mockRejectedValue(new Error('this computer has no terminal program the Studio knows'))
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Open in a terminal' }))
    expect(await screen.findByRole('status')).toHaveTextContent('no terminal program')
  })

  it('shows a browser tab the command only', async () => {
    listed('activate-studio piko -r s9')
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    expect(await screen.findByText(/activate-studio piko -r/)).toBeInTheDocument()
    await act(async () => {})
    expect(screen.queryByRole('button', { name: 'Open in a terminal' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Copy command' })).toBeNull()
  })

  it("gives pw's command alone, with no button, where the Studio has no launcher", async () => {
    listed()
    shell.program = 'xterm'
    withIntl(<TerminalHandoff machine="studio" sessionId="s9" username="user" />)
    fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' }))
    expect(await screen.findByText(/XDG_STATE_HOME=/)).toBeInTheDocument()
    await act(async () => {})
    expect(screen.queryByText('Details')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Open in a terminal' })).toBeNull()
  })

  it('says so while the machine is not listed', async () => {
    withIntl(<TerminalHandoff machine="m1" sessionId="s1" username="user" />)
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Continue in a terminal' })) })
    expect(await screen.findByText(/Looking up this session/)).toBeInTheDocument()
  })
})
