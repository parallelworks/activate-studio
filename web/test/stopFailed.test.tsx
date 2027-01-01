import { act, cleanup, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const toasts = vi.hoisted(() => ({ error: vi.fn(), warning: vi.fn() }))
vi.mock('@parallelworks/ui', async original => {
  const real = await original<typeof import('@parallelworks/ui')>()
  return { ...real, toast: Object.assign((...a: unknown[]) => (real.toast as unknown as (...b: unknown[]) => unknown)(...a), real.toast, toasts) }
})
vi.hoisted(() => {
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

import { ChatProvider, useChat } from '@parallelworks/ui/ai'
import { createStudioAdapter, STOP_FAILED } from '../src/adapter'

const chat = { id: 'c1', title: 'One', messages: [{ id: 'u1', role: 'user', content: 'Write the long report.' }] }
const running = { messageId: 'live-1', content: 'Part one.', reasoning: '' }

/** The Studio, with the Stop's answer as stop gives it: a Response, or a
 *  throw for one that did not come. */
function serve(stop: () => Response) {
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/stop') && init?.method === 'POST') return stop()
    const body = url.endsWith('/generating') ? running : url.includes('/api/chat/conversations/c1') ? chat : url.includes('/api/chat/conversations') ? [chat] : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
}

const said = (body: unknown, status: number) => () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

beforeEach(() => { toasts.error.mockReset() })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe('a Stop that fails, in the Studio assistant and an outside harness', () => {
  it('says the reply was not stopped, to press Stop again, and what the Studio said', async () => {
    serve(said({ error: 'only the person who asked for this reply can stop it' }, 403))
    await expect(createStudioAdapter().conversations.stop!('c1')).rejects.toThrow()
    expect(toasts.error).toHaveBeenCalledWith(`${STOP_FAILED} The Studio said: only the person who asked for this reply can stop it`)
  })

  it('shows the harness’s refusal as the Studio words it', async () => {
    const words = `${STOP_FAILED} URSA said: turn is busy.`
    serve(said({ error: words }, 502))
    await expect(createStudioAdapter().conversations.stop!('c1')).rejects.toThrow()
    expect(toasts.error).toHaveBeenCalledWith(words)
  })

  it('says plainly that the Studio did not answer', async () => {
    serve(() => { throw new TypeError('Failed to fetch') })
    await expect(createStudioAdapter().conversations.stop!('c1')).rejects.toThrow()
    expect(toasts.error).toHaveBeenCalledWith(`${STOP_FAILED} The Studio did not answer.`)
  })

  it('is no error when the reply had just ended', async () => {
    serve(said({ stopped: false }, 200))
    await createStudioAdapter().conversations.stop!('c1')
    expect(toasts.error).not.toHaveBeenCalled()
  })

  it('leaves the reply running with its Stop', async () => {
    serve(said({ error: `${STOP_FAILED} URSA said: turn is busy.` }, 502))
    let now: ReturnType<typeof useChat> | null = null
    function Probe() { now = useChat(); return <p data-testid="streaming">{String(now.isStreaming)}</p> }
    const { getByTestId } = render(
      <ChatProvider adapter={createStudioAdapter()} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}>
        <Probe />
      </ChatProvider>,
    )
    await act(async () => { await now!.loadConversation('c1') })
    await waitFor(() => expect(getByTestId('streaming')).toHaveTextContent('true'))
    await act(async () => { now!.stopStreaming(); await new Promise(r => setTimeout(r, 100)) })
    await waitFor(() => expect(toasts.error).toHaveBeenCalled())
    await waitFor(() => expect(getByTestId('streaming')).toHaveTextContent('true'))
  })
})
