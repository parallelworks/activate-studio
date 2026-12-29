import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// A reload, a restart of the app and an update come back to the chat that
// was open. Each render below is a page load: what a load starts from is
// put back as a new page has it, and what the tab or the window kept stays.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})
const { page } = vi.hoisted(() => ({ page: (name: string) => ({ [name]: () => `${name} page` }) }))
vi.mock('../src/views/LibraryView', () => page('LibraryView'))
vi.mock('../src/views/SearchView', () => page('SearchView'))
vi.mock('../src/views/QueryView', () => page('QueryView'))
vi.mock('../src/views/OverviewView', () => page('OverviewView'))
vi.mock('../src/views/HistoryView', () => page('HistoryView'))
vi.mock('../src/views/AgentsView', () => page('AgentsView'))
vi.mock('../src/views/WorkflowsView', () => page('WorkflowsView'))
vi.mock('../src/views/SettingsView', () => page('SettingsView'))
vi.mock('../src/views/HelpView', () => page('HelpView'))
vi.mock('../src/components/StatusFooter', () => page('StatusFooter'))
vi.mock('../src/components/RunPane', async importOriginal => ({ ...await importOriginal<object>(), ...page('RunPane'), ...page('FullViewHost') }))

import { toast } from '@parallelworks/ui'
import App from '../src/App'
import { ChatView } from '../src/views/ChatView'
import { forgetModels } from '../src/api'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { forgetAppConfigForTests, reloadAppConfig } from '../src/config'
import { forgetStarts } from '../src/pwcode/newChatStart'
import { saveScope } from '../src/scope'
import { forgetKeptChatForTests } from '../src/chat/keptChat'
import { restoreLastHash } from '../src/lastLocation'

const OLD = '44444444-0000-4000-8000-000000000001'
const OTHER = '55555555-0000-4000-8000-000000000002'

let gone: boolean
/** Requests for each chat, by id. */
let asked: Record<string, number>
/** A read of OLD that waits until the test lets it answer. */
let hold: Promise<void> | null

function studio() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : null
    const url = new URL(req ? req.url : String(input), 'http://studio.example')
    const path = url.pathname
    const method = (req?.method ?? init?.method ?? 'GET').toUpperCase()
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
    const now = new Date().toISOString()
    const summary = (id: string, title: string) => ({ id, title, createdAt: now, updatedAt: now, isOwner: true, canCollaborate: true })
    if (path === '/api/config') return json({ appName: 'Studio', loaded: true, aiEnabled: true, platform: false, features: {}, libraries: [], suggestedPrompts: [] })
    if (path.startsWith('/api/setup/status')) return json({ firstRun: false, standalone: true, canRestart: false })
    if (path === '/api/chat/models') return json({ models: [{ id: 'm', object: 'model', name: 'm', provider: 'p', provider_type: 'local', provider_name: 'local' }], unreachableSessions: [] })
    if (path === '/api/chat/engine') return json({ setting: 'studio', default: 'studio', current: 'studio', answered: true, pwcode: false, reason: null, model: '', lastModel: '' })
    if (path === '/api/chat/conversations' && method === 'GET') return json(gone ? [summary(OTHER, 'Other chat')] : [summary(OLD, 'Old chat'), summary(OTHER, 'Other chat')])
    for (const [id, words] of [[OLD, 'OLD-ANSWER'], [OTHER, 'OTHER-ANSWER']] as const) {
      if (path !== `/api/chat/conversations/${id}`) continue
      asked[id] = (asked[id] ?? 0) + 1
      if (id === OLD && hold) await hold
      if (id === OLD && gone) return json({ error: 'conversation not found' }, 404)
      return json({ id, title: words, messages: [{ id: `${id}-q`, role: 'user', content: 'A QUESTION', parentId: null, createdAt: now }, { id: `${id}-a`, role: 'assistant', content: words, parentId: `${id}-q`, createdAt: now }], activeBranchId: `${id}-a`, isOwner: true, canCollaborate: true, createdAt: now, updatedAt: now })
    }
    if (path.endsWith('/generating')) return json(null)
    if (path.startsWith('/api/tags')) return json({ tags: [] })
    if (path === '/api/me/model-key') return json({ authEnabled: false })
    if (path === '/api/extensions') return json({ personas: [] })
    return json({ libraries: [], available: true, usable: false, systems: [] })
  }))
}

/** A page load: the address it opens at, and nothing of the last page's
 *  memory but what the browser keeps. */
const load = async (hash: string, what: 'chat' | 'app' = 'chat') => {
  cleanup()
  clearChatRecords(); forgetModels(); forgetEngines(); forgetStarts(); forgetAppConfigForTests()
  history.replaceState(null, '', location.pathname + hash)
  restoreLastHash()
  render(what === 'app' ? <App /> : <ChatView />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 200)) })
}
const box = () => document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')
/** New chat: its message box asks for a first message. */
const newChat = () => expect(box()?.placeholder ?? '').toMatch(/^Ask anything/)
const shows = (words: string) => waitFor(() => expect(screen.getByText(words)).toBeTruthy(), { timeout: 5000 })
/** The app's own window: its web view offers the shell's handler. */
const appWindow = () => { (window as unknown as { webkit?: unknown }).webkit = { messageHandlers: { studioShell: { postMessage: async () => ({}) } } } }

beforeEach(() => {
  gone = false
  asked = {}
  hold = null
  localStorage.clear(); sessionStorage.clear(); forgetKeptChatForTests()
  saveScope('chat', 'all')
  studio()
})
afterEach(() => {
  cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks()
  delete (window as unknown as { webkit?: unknown }).webkit
  history.replaceState(null, '', location.pathname)
})

vi.setConfig({ testTimeout: 30_000 })

describe('a reload', () => {
  it('after another page and back by the menu, comes back to the chat that was open', async () => {
    await load(`#chat=${OLD}`, 'app')
    await shows('OLD-ANSWER')
    fireEvent.click(screen.getAllByText('Library')[0])
    await waitFor(() => expect(location.hash).toBe('#view=library'))
    fireEvent.click(screen.getAllByText('Assistant')[0])
    await waitFor(() => expect(location.hash).toBe(`#chat=${OLD}`))
    await load(location.hash, 'app')
    await shows('OLD-ANSWER')
  })

  it('on another page comes back to the chat that was open, once the Assistant shows', async () => {
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    await load('#view=library')
    await shows('OLD-ANSWER')
  })

  it('of a chat deleted meanwhile opens New chat, with nothing said', async () => {
    const said = vi.spyOn(toast, 'error')
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    gone = true
    await load(`#chat=${OLD}`)
    await waitFor(newChat)
    expect(location.hash).toBe('')
    expect(said).not.toHaveBeenCalled()
  })

  it('of New chat stays New chat', async () => {
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    await act(async () => { location.hash = ''; await new Promise(r => setTimeout(r, 100)) })
    asked = {}
    await load('#view=library')
    await waitFor(newChat)
    expect(asked[OLD]).toBeUndefined()
  })

  it('shows nothing of New chat while the chat is read, and reads it once more than a link to it does', async () => {
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    await act(async () => { await new Promise(r => setTimeout(r, 500)) })
    const byLink = asked[OLD]
    asked = {}
    let let_go = () => {}
    hold = new Promise(r => { let_go = r })
    await load('#view=library')
    await act(async () => { await new Promise(r => setTimeout(r, 300)) })
    expect(box()).toBeNull()
    expect(screen.queryByText(/Ask anything/)).toBeNull()
    await act(async () => { let_go(); await new Promise(r => setTimeout(r, 50)) })
    await shows('OLD-ANSWER')
    await act(async () => { await new Promise(r => setTimeout(r, 500)) })
    expect(asked[OLD]).toBe(byLink + 1)
    // And nothing more as the page stays.
    await act(async () => { await new Promise(r => setTimeout(r, 1500)) })
    expect(asked[OLD]).toBe(byLink + 1)
  })

  it('keeps what was typed in the box and not sent', async () => {
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    fireEvent.change(box()!, { target: { value: 'half a question' } })
    await act(async () => { await new Promise(r => setTimeout(r, 900)) })
    await load('#view=library')
    await shows('OLD-ANSWER')
    expect(box()!.value).toBe('half a question')
  })
})

describe('the app started again', () => {
  // A new web view: nothing of the tab before.
  const restart = async () => { sessionStorage.clear(); await load('') }

  it('opens on the chat that was open, with its address', async () => {
    appWindow()
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    await restart()
    await shows('OLD-ANSWER')
    expect(location.hash).toBe(`#chat=${OLD}`)
  })

  it('opens New chat where that was open', async () => {
    appWindow()
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    await act(async () => { location.hash = ''; await new Promise(r => setTimeout(r, 100)) })
    await restart()
    await waitFor(newChat)
  })

  it('opens New chat, with nothing said, where the chat was deleted meanwhile', async () => {
    const said = vi.spyOn(toast, 'error')
    appWindow()
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    gone = true
    await restart()
    await waitFor(newChat)
    expect(location.hash).toBe('')
    expect(said).not.toHaveBeenCalled()
  })

  it('does not open a chat kept for someone else, nor ask for it', async () => {
    appWindow()
    localStorage.setItem('studio.chat.open', JSON.stringify({ chat: OLD, by: 'ada' }))
    // Someone else was signed in on this browser since.
    localStorage.setItem('studio.person', 'someone-else')
    await restart()
    await waitFor(newChat)
    // The browser was last Ada's, but the Studio says the page is no one's.
    localStorage.setItem('studio.person', 'ada')
    await restart()
    await act(async () => { await new Promise(r => setTimeout(r, 300)) })
    await waitFor(newChat)
    expect(asked[OLD]).toBeUndefined()
  })
})

describe('a tab opened by hand', () => {
  it('in a browser opens New chat, and leaves the first tab its chat', async () => {
    await load(`#chat=${OLD}`)
    await shows('OLD-ANSWER')
    const first = JSON.stringify(Object.entries(sessionStorage))
    sessionStorage.clear()
    await load('')
    await waitFor(newChat)
    // The first tab, reloaded.
    for (const [k, v] of JSON.parse(first) as [string, string][]) sessionStorage.setItem(k, v)
    await load('#view=library')
    await shows('OLD-ANSWER')
  })
})
