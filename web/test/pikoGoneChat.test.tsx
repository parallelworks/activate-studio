import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'
import { PikoMissingNotice, setPikoMissing } from '../src/pwcode/pikoMissing'

// A new chat's first message refused as piko is gone from this computer
// (an ACTIVATE chat: no session view yet to say it with Install piko): its
// card's Retry cannot work until piko is back. The chat offers Install
// piko at the top of the chat (pikoMissing.tsx), as the stream says it, and as the
// message reads after the chat is opened again; never for another refusal.

const GONE = 'piko is not on this computer any more.'

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

afterEach(() => { cleanup(); vi.unstubAllGlobals(); for (const c of ['c5', 'c6']) setPikoMissing(c, false) })

/** The Studio: chat reads with `messages`, a stream that answers `sse`. */
function studio(messages: unknown[], sse = '') {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input instanceof Request ? input.url : input)
    if (url.endsWith('/api/chat/stream')) return new Response(sse, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    if (url.startsWith('/api/piko/offer')) return json({ state: 'missing' })
    if (url.startsWith('/api/chat/conversations/c5') && !url.includes('/generating')) return json({ id: 'c5', title: 't', messages })
    return json({})
  }))
}

describe("a new chat's first message refused as piko is gone", () => {
  it("as the chat's stream says it: Install piko at the top of the chat", async () => {
    studio([], `event: error\ndata: ${JSON.stringify({ message: GONE, kind: 'pwcode', pikoGone: true, install: true })}\n\n`)
    await createStudioAdapter().streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'alpha one' }], conversationId: 'c5' } as never, { onContent: () => {} } as never).catch(() => {})
    render(<PikoMissingNotice conversationId="c5" />)
    expect(await screen.findByRole('button', { name: 'Install piko' })).toBeEnabled()
    expect(screen.getByTestId('piko-missing-notice')).toHaveTextContent('Once it is installed, Retry sends your message.')
  })

  it('read back with install, the chat opened again: Install piko at the top of the chat', async () => {
    studio([{ id: 'u1', role: 'user', content: 'alpha one', parentId: null, error: GONE, install: true }])
    await createStudioAdapter().conversations.get('c5')
    render(<PikoMissingNotice conversationId="c5" />)
    expect(await screen.findByTestId('piko-missing-notice')).toHaveTextContent('Once it is installed, Retry sends your message.')
    expect(screen.getByRole('button', { name: 'Install piko' })).toBeEnabled()
  })

  it("where the Studio answered in piko's place, says piko is in the menu once installed", async () => {
    const note = "piko is not available to you here, so the Studio answered. piko is not installed on this computer. Install piko, then try again."
    studio([], `event: engine_fallback\ndata: ${JSON.stringify({ conversationId: 'c5', note, install: true })}\n\nevent: content\ndata: {"content":"Hello"}\n\nevent: done\ndata: {"finishReason":"stop"}\n\n`)
    await createStudioAdapter().streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'alpha one' }], conversationId: 'c5' } as never, { onContent: () => {} } as never).catch(() => {})
    render(<PikoMissingNotice conversationId="c5" />)
    expect(await screen.findByTestId('piko-missing-notice')).toHaveTextContent('Once it is installed, piko is in the menu at the top of the chat.')
  })

  it('another refusal read back offers no Install', async () => {
    studio([{ id: 'u1', role: 'user', content: 'alpha one', parentId: null, error: 'piko did not start on this computer.' }])
    await createStudioAdapter().conversations.get('c5')
    render(<><PikoMissingNotice conversationId="c5" /><PikoMissingNotice conversationId="c6" /></>)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByTestId('piko-missing-notice')).toBeNull()
  })
})
