import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads, and the chat
// page asks the window's size.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
  Element.prototype.scrollTo ??= (() => {}) as never
})

import { forgetModels, setLibrary } from '../src/api'
import { forgetEngines } from '../src/chatEngine'
import { clearChatRecords } from '../src/chatRecord'
import { reloadAppConfig, useAppConfig } from '../src/config'
import { forgetEndpointModels } from '../src/pwcode/endpoints'
import { clearModelPick, pickedModel } from '../src/pwcode/newChatPick'
import { forgetModelSource } from '../src/pwcode/session/usePlatformModels'
import { HELD_NONE_SAY, HELD_SAY } from '../src/pwcode/ownModel'
import { ChatView } from '../src/views/ChatView'
import { accessOf } from './accessFixtures'

// A Studio of one whose own assistant has no model, where piko answers with
// an endpoint of the person's own, added to piko's list before the Studio
// (in a terminal): piko's models are that list's.
const NO_CREDENTIAL = 'No model credential. Sign in with ACTIVATE, or add an OpenAI-compatible endpoint, under Settings, Accounts.'
const endpoint = { source: 'none' as const, host: null, context: null }
let pikoModels: { id: string; model: string; endpoint: string; host: string }[] = []

beforeEach(() => {
  localStorage.clear(); sessionStorage.clear(); forgetEngines(); clearChatRecords(); forgetModels(); setLibrary('kb')
  forgetEndpointModels(); forgetModelSource(); clearModelPick(null)
  location.hash = ''
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
    void init
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    switch (url.pathname) {
      case '/api/config': return json({
        appName: 'Studio', kbLabel: 'My library', aiEnabled: true, accounts: true, signIn: false, user: { id: 'me', username: 'me' }, suggestedPrompts: [],
        libraries: [{ id: 'kb', label: 'My library', primary: true, writable: true, pinned: true, source: true, caps: { index: true, fullText: true, vectors: false } }],
      })
      case '/api/chat/models': return json({ models: [], unreachableSessions: [], error: NO_CREDENTIAL, kind: 'credential' })
      case '/api/chat/engine': return json({ setting: 'auto', default: 'pwcode', current: 'pwcode', answered: false, pwcode: true, reason: null, onEndpoint: true, model: '', lastModel: '', lastAllocation: '', harnesses: [] })
      case '/api/chat/pwcode/model': return json({ needed: true })
      case '/api/piko/models': return json({ models: pikoModels, failed: null, entries: [{ endpoint: 'mine', read: true }] })
      case '/api/chat/conversations': return json([])
      case '/api/code/sessions': return json({ machines: [{ id: 'studio', name: 'this computer' }], sessions: [] })
      case '/api/access': return json(accessOf({ single: true, authEnabled: false, models: endpoint, platform: endpoint, deployment: endpoint, cli: null, signInOffered: false }))
      case '/api/me/model-key': return json({ authEnabled: false, single: true, verified: true, mode: 'none' })
      case '/api/notices': return json({ notices: [], unread: 0 })
      case '/api/tags': return json({ tags: [] })
      case '/api/kb/tags': return json({ own: [], inherited: [], stored: 'files' })
      case '/api/kb/stats': return json({ available: true, files: 1, dirs: 1, totalBytes: 10 })
      case '/healthz': return json({ ok: true, gufi: true })
      case '/api/extensions': return json({ personas: [] })
      default: return json({})
    }
  }))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); setLibrary('kb'); location.hash = '' })

function Config() { useAppConfig(); return null }
const draw = async () => {
  Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true })
  render(<Config />)
  await act(async () => { reloadAppConfig(); await new Promise(r => setTimeout(r, 20)) })
  render(<ChatView active />)
  // The engine, piko's list and whether a model is needed are all read.
  await act(async () => { await new Promise(r => setTimeout(r, 400)) })
}
const canvas = () => document.querySelector('.chat-canvas')?.textContent ?? ''
const model = (id: string) => ({ id: `inference-server/mine/${id}`, model: id, endpoint: 'mine', host: 'models.example:8101' })

describe("a new piko chat goes by piko's own models, not the Studio assistant's", () => {
  it('picks the one model piko lists, with no empty state and no banner of the assistant', async () => {
    pikoModels = [model('coder')]
    await draw()
    await waitFor(() => expect(pickedModel(null)?.model).toBe('inference-server/mine/coder'))
    await waitFor(() => expect(canvas()).not.toContain('Choose a model to start'))
    expect(canvas()).not.toContain(HELD_NONE_SAY)
    expect(screen.queryByText(NO_CREDENTIAL)).toBeNull()
  })

  it('asks to choose among several, and does not say piko lists none', async () => {
    pikoModels = [model('coder'), model('big')]
    await draw()
    await waitFor(() => expect(canvas()).toContain(HELD_SAY))
    expect(canvas()).not.toContain(HELD_NONE_SAY)
    expect(pickedModel(null)).toBeUndefined()
    expect(screen.queryByText(NO_CREDENTIAL)).toBeNull()
  })

  it('says piko lists none only where it lists none', async () => {
    pikoModels = []
    await draw()
    await waitFor(() => expect(canvas()).toContain(HELD_NONE_SAY))
    expect(screen.queryByText(NO_CREDENTIAL)).toBeNull()
  })
})
