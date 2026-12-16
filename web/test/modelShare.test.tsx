import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const chat = vi.hoisted(() => ({
  selectedProvider: 'org:up/studio-model' as string | null,
  models: [{ id: 'org:up/studio-model', name: 'Studio model', provider: 'Provider A' }, { id: 'org:up/other', name: 'Other model', provider: 'Provider B' }],
  currentConversation: null, isStreaming: false, loadConversation: async () => {},
}))
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => chat,
}))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { ModelShare } from '../src/components/ModelShare'
import { StatusPanel } from '../src/components/StatusPanel'
import { forgetEngines, switchEngine } from '../src/chatEngine'
import { reloadAppConfig, type AppConfig } from '../src/config'
import { announceModel } from '../src/pwcode/liveModel'
import { clearModelPick, pickModel } from '../src/pwcode/newChatPick'
import { useChatLink } from '../src/pwcode/useChatLink'
import { reloadPanelState, setPanelView } from '../src/panelState'
import { share } from '../src/statusShare'

/** What the server says of each chat. The ids differ in every test: the
 *  kept records and the models said last outlive one. */
let engines: Record<string, Record<string, unknown>> = {}
let chats: Record<string, Record<string, unknown>> = {}
let held: Promise<void> | null = null

/** The chat page's parts that say what answers and on which model, as
 *  ChatView.tsx puts them together, beside the status panel. */
function Page({ id, onScreen = true }: { id: string | null; onScreen?: boolean }) {
  const pw = useChatLink(id)
  return <>
    <PWCodeEngine conversationId={id} />
    <ModelShare key={id ?? ''} conversationId={id} onScreen={onScreen} known={pw.known} sessionShown={pw.shown} />
    <StatusPanel view="chat" cfg={{ loaded: true, aiEnabled: true, sections: [], libraries: [], user: {} } as unknown as AppConfig} />
  </>
}
const card = () => document.querySelector('[data-card="model"]')
const row = () => document.querySelector('[data-card="model"] .status-row')
const seen: string[] = []

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('ade-status-panel', '1')
  localStorage.setItem('ade-status-cards', JSON.stringify({ model: true }))
  reloadPanelState(); setPanelView('chat'); forgetEngines(); clearModelPick(null)
  chat.selectedProvider = 'org:up/studio-model'
  engines = {}; chats = {}; held = null; seen.length = 0
  share({ ai: { ok: true, status: 'ok', models: 2, gatewayHost: '', message: null, lastCallFailure: null, checkedAt: '' }, model: null, modelProvider: null, modelTitle: null, modelSub: null })
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const key = new URLSearchParams(url.split('?')[1]).get('conversation') ?? ''
    if (url.startsWith('/api/chat/conversations/') && held) await held
    const body = url.startsWith('/api/chat/engine') ? { setting: 'auto', default: 'pwcode', pwcode: true, reason: null, ...engines[key] }
      : init?.method === 'PUT' ? {}
      : url.startsWith('/api/chat/conversations/') ? chats[url.split('/')[4]] ?? {}
      : url === '/api/config' ? { platform: true } : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  reloadAppConfig()
})
afterEach(() => { vi.unstubAllGlobals() })

const pwChat = (id: string, link: Record<string, unknown> = {}) => {
  engines[id] = { current: 'pwcode', answered: true }
  chats[id] = { id, engine: 'pwcode', pwcode: { session: `s-${id}`, model: 'org:up/haiku', ...link }, messages: [] }
}
const studioChat = (id: string) => {
  engines[id] = { current: 'studio', answered: true }
  chats[id] = { id, engine: 'studio', messages: [] }
}

describe("the status panel's Model card", () => {
  it("shows a pw code chat's session model, as the chat bar does, and follows it as it changes", async () => {
    pwChat('a1')
    render(<Page id="a1" />)
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    expect(row()).toHaveTextContent('pw code')
    expect(row()).not.toHaveTextContent('selected')
    expect(row()).toHaveAttribute('title', 'org:up/haiku')
    expect(screen.getByRole('button', { name: 'pw code · haiku' })).toBeInTheDocument()
    expect(card()).not.toHaveTextContent('Studio model')
    // Picked in the session's composer, on the Code page or with /model.
    act(() => announceModel('a1', 'org:up/sonnet'))
    expect(row()).toHaveTextContent('sonnet')
    // Another chat's says nothing of this one.
    act(() => announceModel('zz', 'org:up/opus'))
    expect(row()).toHaveTextContent('sonnet')
  })

  it('follows a session the Studio moved to another model, over the model said before', async () => {
    pwChat('a2')
    render(<Page id="a2" />)
    act(() => announceModel('a2', 'org:up/haiku'))
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'a2', session: 's-a2', model: 'org:up/gpt', modelFrom: 'org:up/haiku', modelNote: 'Moved to gpt.', modelMoved: true } })) })
    await waitFor(() => expect(row()).toHaveTextContent('gpt'))
    expect(row()).toHaveAttribute('title', 'org:up/gpt\nMoved to gpt.')
    expect(screen.getByRole('button', { name: 'pw code · gpt' })).toBeInTheDocument()
  })

  it("keeps the session's live model over the one a later reply's stream names from the link", async () => {
    pwChat('a3')
    render(<Page id="a3" />)
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    act(() => announceModel('a3', 'org:up/sonnet'))
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'a3', session: 's-a3', model: 'org:up/haiku' } })) })
    expect(row()).toHaveTextContent('sonnet')
    // A new session of the chat's runs on its own.
    act(() => { window.dispatchEvent(new CustomEvent('ade-pwcode-session', { detail: { conversationId: 'a3', session: 's-new', model: 'org:up/gpt' } })) })
    await waitFor(() => expect(row()).toHaveTextContent('gpt'))
  })

  it("is the composer's pick again when the chat is left or another is opened, and not before", async () => {
    pwChat('b1'); studioChat('b2')
    const view = render(<Page id="b1" />)
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    // The composer's pick changing under a pw code chat is not its model.
    chat.selectedProvider = 'org:up/other'
    view.rerender(<Page id="b1" />)
    expect(row()).toHaveTextContent('haiku')
    // Another page, and back.
    view.rerender(<Page id="b1" onScreen={false} />)
    expect(row()).toHaveTextContent('Other model')
    expect(row()).toHaveTextContent('Provider B')
    expect(row()).toHaveAttribute('title', 'Other model')
    view.rerender(<Page id="b1" />)
    expect(row()).toHaveTextContent('haiku')
    // A chat the Studio answers, and back.
    view.rerender(<Page id="b2" />)
    await waitFor(() => expect(row()).toHaveTextContent('Other model'))
    chat.selectedProvider = 'org:up/studio-model'
    view.rerender(<Page id="b2" />)
    expect(row()).toHaveTextContent('Studio model')
    view.rerender(<Page id="b1" />)
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
  })

  it('changes hands when what answers the chat is switched', async () => {
    pwChat('c1')
    render(<Page id="c1" />)
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    await act(async () => { await switchEngine('studio', 'c1') })
    expect(row()).toHaveTextContent('Studio model')
    // Its session's model, said late, is not what answers now.
    act(() => announceModel('c1', 'org:up/sonnet'))
    expect(row()).toHaveTextContent('Studio model')
    await act(async () => { await switchEngine('pwcode', 'c1') })
    expect(row()).toHaveTextContent('sonnet')
    // An outside harness answers with the composer's pick.
    await act(async () => { await switchEngine('ursa', 'c1') })
    expect(row()).toHaveTextContent('Studio model')
  })

  it("never names the composer's pick while a pw code chat's record is read", async () => {
    pwChat('d1')
    let open = () => {}
    held = new Promise(r => { open = r })
    const watch = new MutationObserver(() => seen.push(card()?.textContent ?? ''))
    share({ model: 'before', modelProvider: 'Provider A' })
    render(<Page id="d1" />)
    watch.observe(document.body, { subtree: true, childList: true, characterData: true })
    await screen.findByRole('button', { name: 'pw code' })
    expect(row()).toHaveTextContent('before')
    await act(async () => { open(); await held })
    await waitFor(() => expect(row()).toHaveTextContent('haiku'))
    watch.disconnect()
    expect(seen.filter(s => s.includes('Studio model') || s.includes('own model'))).toEqual([])
  })

  it("says what the engine's own note says where no model is known", async () => {
    pwChat('e1', { model: undefined })
    render(<Page id="e1" />)
    await waitFor(() => expect(row()).toHaveTextContent("pw code's own model"))
    expect(row()).toHaveTextContent('or the one Settings names')
    expect(card()).not.toHaveTextContent('Studio model')
    fireEvent.click(screen.getByRole('button', { name: 'pw code' }))
    expect(await screen.findByText(/It runs on pw code's own model, or the one Settings names\./)).toBeInTheDocument()
  })

  it('shows the model a new pw code chat is to start on', async () => {
    engines[''] = { model: 'org:up/sonnet' }
    render(<Page id={null} />)
    await waitFor(() => expect(row()).toHaveTextContent('sonnet'))
    act(() => pickModel(null, { model: 'org:up/gpt' }))
    expect(row()).toHaveTextContent('gpt')
    await act(async () => { await switchEngine('studio', null) })
  })
})
