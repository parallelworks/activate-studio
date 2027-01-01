import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { loadPwCodeMessages, type PwCodeMessages } from '@parallelworks/piko'
import type { ComponentProps } from 'react'
import { IntlProvider } from 'use-intl'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AppConfig } from '../src/config'
import { reloadPanelState, setPanelView, setSideShown } from '../src/panelState'
import { StatusPanel, resetStatusPanelForTests } from '../src/components/StatusPanel'
import { ContextFull as Full } from '../src/pwcode/session/SessionTokens'
import {
  hideSessionTokens, parseContextLine, resetShownSessionTokens, sessionTokens, showSessionTokens,
} from '../src/pwcode/session/tokenCounts'

// A session as pw code reports it: the totals count the subagent's tokens.
const live = {
  inputTokens: 28690,
  outputTokens: 1856,
  usageStatusLine: '30.5K/200.0K ctx · ~$0.0421',
  subagentUsage: { 'task-1': { inputTokens: 4000, outputTokens: 500, latestInputTokens: 3500 } },
}
const listed = [{ id: 'task-1', agentType: 'explore', description: 'Read the library notes', usage: { inputTokens: 3000, outputTokens: 400, latestInputTokens: 3000 } }]

describe("a piko session's tokens", () => {
  it('splits the totals into the main conversation and each subagent, from the latest frame', () => {
    const t = sessionTokens({ live, stored: [{ inputTokens: 24690, outputTokens: 1356 }], subagents: listed })
    expect(t.total).toEqual({ input: 28690, output: 1856 })
    // The feed's count for the subagent, which the listing trails.
    expect(t.subagents).toEqual([{ id: 'task-1', name: 'Read the library notes', input: 4000, output: 500, context: 3500 }])
    expect(t.main).toEqual({ input: 24690, output: 1356 })
    expect(t.context).toEqual({ used: 30500, limit: 200000, usedText: '30.5K', limitText: '200.0K' })
  })

  it('shows a session that ran before the Studio opened from its stored totals, not zero', () => {
    // No state frame comes on a feed opened after the last one.
    const t = sessionTokens({ live: null, stored: [{ inputTokens: 28690, outputTokens: 1856 }, undefined], subagents: listed })
    expect(t.total).toEqual({ input: 28690, output: 1856 })
    expect(t.subagents[0]).toMatchObject({ input: 3000, output: 400 })
    expect(t.main).toEqual({ input: 25690, output: 1456 })
    expect(t.context).toBeNull()
    // A frame from before the stored totals were read does not take them back.
    const older = sessionTokens({ live: { inputTokens: 100, outputTokens: 10 }, stored: [{ inputTokens: 28690, outputTokens: 1856 }] })
    expect(older.total).toEqual({ input: 28690, output: 1856 })
  })

  // piko 0.14.0 puts the context in use in the session's record, so an idle
  // session says it before its next reply; an older piko's record has none.
  it('takes the context in use from the record where no status line has said it', () => {
    const idle = sessionTokens({ live: null, stored: [{ inputTokens: 28690, outputTokens: 1856 }], context: { tokens: 30500, limit: 200000, compactAt: 160000 } })
    expect(idle.context).toEqual({ used: 30500, limit: 200000, usedText: '30.5K', limitText: '200.0K' })
    const guessed = sessionTokens({ live: null, context: { tokens: 1200, tokensEstimated: true, limit: 1_000_000, limitEstimated: true, compactAt: 0 } })
    expect(guessed.context).toEqual({ used: 1200, limit: 1_000_000, usedText: '~1.2K', limitText: '~1.0M' })
    expect(sessionTokens({ live: null, context: { tokens: 812, limit: 0, compactAt: 0 } }).context).toEqual({ used: 812, limit: null, usedText: '812', limitText: null })
    // The status line, when a frame brings one, is the latest.
    expect(sessionTokens({ live, context: { tokens: 100, limit: 200000, compactAt: 0 } }).context).toMatchObject({ used: 30500 })
    expect(sessionTokens({ live: null, stored: [{ inputTokens: 1 }] }).context).toBeNull()
  })

  it('counts a subagent the listing does not have yet, and never puts the main conversation below zero', () => {
    const t = sessionTokens({ live: { subagentUsage: { 'task-9': { inputTokens: 900, outputTokens: 90 } } }, stored: [{ inputTokens: 500, outputTokens: 50 }] })
    expect(t.subagents).toEqual([{ id: 'task-9', name: 'task-9', input: 900, output: 90, context: 0 }])
    expect(t.total).toEqual({ input: 900, output: 90 })
    expect(t.main).toEqual({ input: 0, output: 0 })
  })

  it("reads the context from piko's status line as the terminal writes it", () => {
    expect(parseContextLine('15.2K/200.0K ctx · ~$0.0421')).toEqual({ used: 15200, limit: 200000, usedText: '15.2K', limitText: '200.0K' })
    expect(parseContextLine('~1.2K/~1.0M ctx')).toMatchObject({ used: 1200, limit: 1_000_000, usedText: '~1.2K', limitText: '~1.0M' })
    expect(parseContextLine('812 ctx')).toEqual({ used: 812, limit: null, usedText: '812', limitText: null })
    expect(parseContextLine('0 tokens')).toBeNull()
    expect(parseContextLine(undefined)).toBeNull()
  })
})

const cfg = (): AppConfig => ({
  appName: 'Studio', iconUrl: null, iconUrlDark: null, faviconUrl: null, faviconUrlDark: null, theme: 'light', accent: 'navy', surface: 'neutral',
  kbLabel: 'Knowledge base', suggestedPrompts: [], bannerText: '', bannerColor: '#000', bannerWhenEmbedded: false,
  user: { id: 'u1', username: 'me' }, loaded: true, platform: false, aiEnabled: false, libraries: [],
})

/** A session view's pane, on screen or not (jsdom lays nothing out). */
function pane(visible: { on: boolean }): HTMLElement {
  const el = document.createElement('div')
  document.body.append(el)
  Object.defineProperty(el, 'checkVisibility', { value: () => visible.on })
  return el
}

describe("the status panel's Tokens card", () => {
  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('ade-status-panel', '1')
    resetStatusPanelForTests()
    resetShownSessionTokens()
    reloadPanelState()
    setPanelView('chat')
    setSideShown('chat', false)
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404 })))
  })
  afterEach(() => { vi.unstubAllGlobals(); document.body.innerHTML = '' })

  it("shows the open session's counts with thousands separated, live as frames arrive", () => {
    const shown = { on: true }
    const el = pane(shown)
    showSessionTokens('m/s1', sessionTokens({ stored: [{ inputTokens: 28690, outputTokens: 1856 }], subagents: listed }), () => el)
    render(<StatusPanel view="chat" cfg={cfg()} />)
    const card = screen.getByRole('button', { name: /^Tokens/ }).closest('section')!
    expect(within(card).getByText('30,546 tokens')).toBeInTheDocument()
    expect(within(card).getByText("The context in use shows after the session's next reply.")).toBeInTheDocument()
    const row = (name: string) => within(card).getByRole('rowheader', { name }).closest('tr')!
    expect(within(row('Session')).getAllByRole('cell').map(c => c.textContent)).toEqual(['28,690', '1,856'])
    expect(within(row('Main conversation')).getAllByRole('cell').map(c => c.textContent)).toEqual(['25,690', '1,456'])
    expect(within(row('Read the library notes')).getAllByRole('cell').map(c => c.textContent)).toEqual(['3,000', '400'])

    // A state frame arrives while the reply streams.
    act(() => showSessionTokens('m/s1', sessionTokens({ live, stored: [{ inputTokens: 28690, outputTokens: 1856 }], subagents: listed }), () => el))
    expect(within(card).getByText('15% of context')).toBeInTheDocument()
    expect(within(card).getByRole('meter', { name: 'Context' })).toBeInTheDocument()
    expect(within(card).getByText('30.5K of 200.0K (15%)')).toBeInTheDocument()
    expect(within(row('Read the library notes')).getAllByRole('cell').map(c => c.textContent)).toEqual(['4,000', '500'])
  })

  it('shows nothing for a session off screen, or once its view is gone', () => {
    const shown = { on: false }
    const el = pane(shown)
    showSessionTokens('m/s1', sessionTokens({ live }), () => el)
    const { rerender } = render(<StatusPanel view="library" cfg={cfg()} />)
    expect(screen.queryByRole('button', { name: /^Tokens/ })).toBeNull()
    shown.on = true
    rerender(<StatusPanel view="chat" cfg={cfg()} />)
    expect(screen.getByRole('button', { name: /^Tokens/ })).toBeInTheDocument()
    act(() => hideSessionTokens('m/s1'))
    expect(screen.queryByRole('button', { name: /^Tokens/ })).toBeNull()
  })

  it('shows nothing on another page while the chat page is kept drawn but invisible', () => {
    // styles.css keeps a hidden chat page laid out, with visibility: hidden.
    const page = document.createElement('div')
    page.style.visibility = 'hidden'
    document.body.append(page)
    const el = pane({ on: true })
    page.append(el)
    showSessionTokens('m/s1', sessionTokens({ live }), () => el)
    render(<StatusPanel view="library" cfg={cfg()} />)
    expect(screen.queryByRole('button', { name: /^Tokens/ })).toBeNull()
  })
})

describe('how full the conversation is, under the box', () => {
  let messages: PwCodeMessages
  beforeAll(async () => { messages = await loadPwCodeMessages('en') })
  const ContextFull = (props: ComponentProps<typeof Full>) => <IntlProvider locale="en" messages={messages} timeZone="UTC"><Full {...props} /></IntlProvider>
  const at = (used: string) => sessionTokens({ live: { ...live, usageStatusLine: `${used}/200.0K ctx` }, subagents: listed })

  it('says nothing until it matters, then the share, which opens the counts', async () => {
    const { rerender } = render(<ContextFull usage={undefined} tokens={at('130.0K')} />)
    expect(screen.queryByTestId('pwcode-context-full')).toBeNull()
    rerender(<ContextFull usage={undefined} tokens={at('164.0K')} />)
    const said = screen.getByTestId('pwcode-context-full')
    expect(said).toHaveTextContent('82% full')
    fireEvent.click(said)
    await waitFor(() => expect(screen.getByTestId('pwcode-tokens')).toBeInTheDocument())
    expect(screen.getByText('28,690')).toBeInTheDocument()
  })

  // piko warns by where it compacts the conversation, which can come well
  // before 70% of the model's window. The share said is the window's, as
  // the Tokens card has it.
  it("takes piko's own warning over the window's share", () => {
    render(<ContextFull usage={{ tokens: 100_000, limit: 200_000, compactAt: 110_000 }} tokens={at('100.0K')} />)
    expect(screen.getByTestId('pwcode-context-full')).toHaveTextContent('50% full')
  })

  it('says nothing before the context is known', () => {
    render(<ContextFull usage={undefined} tokens={sessionTokens({ stored: [{ inputTokens: 1_234_567, outputTokens: 45_678 }] })} />)
    expect(screen.queryByTestId('pwcode-context-full')).toBeNull()
  })
})
