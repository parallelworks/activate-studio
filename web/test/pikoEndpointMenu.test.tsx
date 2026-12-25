import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({ currentConversation: { id: 'c8' }, isStreaming: false, loadConversation: async () => {} }),
}))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { forgetEngines } from '../src/chatEngine'
import { createStudioAdapter } from '../src/adapter'
import { PikoMissingNotice, setPikoMissing } from '../src/pwcode/pikoMissing'

// A Studio with no ACTIVATE sign-in whose piko answers with an endpoint of
// its own (server-go chat, pikoendpointmenu_test.go): piko is this Studio's
// whether its daemon starts or not, and the chat's menu keeps it.

const NOT_STARTED = 'piko for your endpoint did not start: pw: cannot start the piko daemon'
const NOT_INSTALLED = 'piko is not installed on this computer. Install piko, then try again.'

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => { localStorage.clear(); forgetEngines() })
afterEach(() => { cleanup(); vi.unstubAllGlobals(); setPikoMissing('c8', false); setPikoMissing('c7', false) })

function studio(engine: Record<string, unknown>, offer: Record<string, unknown> = { state: 'ready', signIn: 'endpoint', installed: { path: '/home/me/.local/bin/pw', kind: 'pw', version: 'v8.6.0' } }) {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.startsWith('/api/chat/engine')) return json({ setting: 'auto', default: 'studio', current: 'studio', answered: false, ...engine })
    if (url === '/api/config') return json({ platform: false })
    if (url.startsWith('/api/piko/offer')) return json(offer)
    return json({ id: 'c8', messages: [] })
  }))
}

describe("piko on its endpoint, its daemon not started", () => {
  it('stays in the menu, greyed with the cause', async () => {
    studio({ pwcode: false, reason: NOT_STARTED, stalled: false, onEndpoint: true })
    render(<PWCodeEngine conversationId="c8" />)
    await waitFor(() => expect(document.querySelector('.engine-btn')).not.toBeNull())
    fireEvent.click(document.querySelector('.engine-btn') as HTMLElement)
    const row = (await screen.findByText(NOT_STARTED)).closest('button') as HTMLButtonElement
    expect(row).toBeDisabled()
    expect(row).toHaveTextContent('piko')
  })

  it('had no menu at all where the Studio did not say piko is on its endpoint (before)', async () => {
    studio({ pwcode: false, reason: NOT_STARTED, stalled: false })
    render(<PWCodeEngine conversationId="c8" />)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(document.querySelector('.engine-btn')).toBeNull()
  })
})

describe('piko not installed', () => {
  it('a refused message gets Install piko over the box, while the offer says piko is missing', async () => {
    const adapter = createStudioAdapter()
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input instanceof Request ? input.url : input)
      if (url.endsWith('/api/chat/stream')) {
        return new Response(`event: error\ndata: ${JSON.stringify({ message: NOT_INSTALLED, kind: 'pwcode', install: true })}\n\n`, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      }
      if (url.startsWith('/api/piko/offer')) return json({ state: 'missing' })
      return json({})
    }))
    await adapter.streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hello' }], conversationId: 'c7' } as never, { onContent: () => {} } as never).catch(() => {})
    render(<PikoMissingNotice conversationId="c7" />)
    const notice = await screen.findByTestId('piko-missing-notice')
    expect(notice).toHaveTextContent('piko is not installed on this computer')
    expect(screen.getByRole('button', { name: 'Install piko' })).toBeEnabled()
  })

  it('a reply the Studio gave in piko\'s place for it keeps Install piko over the box after the reply ends', async () => {
    const adapter = createStudioAdapter()
    const note = `piko is not available to you here, so the Studio answered. ${NOT_INSTALLED} [About switching](#view=help:chat?note=engine)`
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input instanceof Request ? input.url : input)
      if (url.endsWith('/api/chat/stream')) {
        return new Response(`event: engine_fallback\ndata: ${JSON.stringify({ conversationId: 'c7', note, install: true })}\n\nevent: content\ndata: {"content":"Hello"}\n\nevent: done\ndata: {"finishReason":"stop"}\n\n`, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      }
      if (url.startsWith('/api/piko/offer')) return json({ state: 'missing' })
      return json({})
    }))
    await adapter.streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hello' }], conversationId: 'c7' } as never, { onContent: () => {} } as never).catch(() => {})
    render(<PikoMissingNotice conversationId="c7" />)
    expect(await screen.findByRole('button', { name: 'Install piko' })).toBeEnabled()
  })

  it('shows nothing once piko is installed, nor in a chat not refused for it', async () => {
    setPikoMissing('c8', true)
    vi.stubGlobal('fetch', vi.fn(async () => json({ state: 'ready', signIn: 'endpoint' })))
    render(<><PikoMissingNotice conversationId="c8" /><PikoMissingNotice conversationId="c9" /></>)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByTestId('piko-missing-notice')).toBeNull()
  })
})
