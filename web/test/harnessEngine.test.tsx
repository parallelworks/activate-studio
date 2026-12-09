import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const chat = vi.hoisted(() => ({ loadConversation: vi.fn(async () => {}), streaming: false, messages: [] as unknown[] }))
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c9', messages: chat.messages }, isStreaming: chat.streaming, loadConversation: chat.loadConversation }),
}))

import { EngineMarks, PWCodeEngine } from '../src/components/PWCodeEngine'
import { askedAgent, forgetEngines, getLastEngine, harnessAgent, knowEngine, knownEngine } from '../src/chatEngine'
import { createStudioAdapter } from '../src/adapter'
import { useChatLink } from '../src/pwcode/useChatLink'

const URSA = {
  id: 'ursa', name: 'URSA', hint: 'A scientific agent harness.', reason: null as string | null, picksModel: true,
  agents: [{ id: 'chat', name: 'Chat', hint: 'Answers.' }, { id: 'execute', name: 'Execute', hint: 'Writes and runs code.' }],
}
const base = { setting: 'auto', default: 'studio', pwcode: false, reason: 'pw code is not here', harnesses: [URSA], harnessAgent: '' }

function serve(engine: Record<string, unknown>, conversation: Record<string, unknown> = {}) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    const body = url.startsWith('/api/chat/engine') ? engine
      : url.endsWith('/engine') ? { engine: JSON.parse(String(init?.body)).engine }
      : url === '/api/config' ? { platform: false }
      : url.startsWith('/api/chat/conversations/') ? conversation : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

beforeEach(() => { localStorage.clear(); forgetEngines(); chat.streaming = false; chat.messages = [] })
afterEach(() => { vi.unstubAllGlobals() })

describe('An outside harness in the chat bar', () => {
  it('is offered beside the Studio where pw code is not, and takes the chat with the way it works', async () => {
    const calls = serve(base)
    render(<PWCodeEngine conversationId="c1" />)
    const button = await screen.findByTitle('What answers this conversation: URSA or the Studio')
    expect(button).toHaveTextContent('Studio')
    fireEvent.click(button)
    expect(screen.queryByRole('button', { name: /^pw code/ })).toBeNull()
    expect(screen.queryByRole('radiogroup')).toBeNull()
    fireEvent.click(await screen.findByRole('button', { name: /^URSA/ }))
    await waitFor(() => expect(calls).toContain('PUT /api/chat/conversations/c1/engine {"engine":"ursa"}'))
    // The menu stays open to choose how it works.
    fireEvent.click(await screen.findByRole('radio', { name: /^Execute/ }))
    await waitFor(() => expect(button).toHaveTextContent('URSA · Execute'))
    expect(knownEngine('c1')).toBe('ursa')
    expect(askedAgent('c1')).toEqual({ harnessAgent: 'execute' })
    // New chats start where this one is.
    expect(getLastEngine()).toBe('ursa')
    expect(harnessAgent('ursa', null)).toBe('execute')
  })

  it('reads the way a chat works from the server, over the one last chosen here', async () => {
    localStorage.setItem('ade-harness-agent', '{"ursa":"chat"}')
    serve({ ...base, current: 'ursa', answered: true, harnessAgent: 'execute' })
    render(<PWCodeEngine conversationId="c1" />)
    expect(await screen.findByText('URSA · Execute')).toBeInTheDocument()
  })

  it('says why one cannot be chosen', async () => {
    serve({ ...base, harnesses: [{ ...URSA, reason: 'URSA is not installed here.' }] })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle(/What answers/))
    const row = await screen.findByRole('button', { name: /^URSA/ })
    expect(row).toBeDisabled()
    expect(row).toHaveTextContent('URSA is not installed here.')
  })

  it('is not changed while a reply is being written', async () => {
    chat.streaming = true
    serve({ ...base, current: 'ursa', answered: true })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByTitle(/What answers/))
    expect(await screen.findByRole('radio', { name: /^Execute/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: /^Studio/ })).toBeDisabled()
  })

  it('shows no menu where there is neither pw code nor a harness', async () => {
    const calls = serve({ ...base, harnesses: [] })
    const { container } = render(<PWCodeEngine conversationId="c1" />)
    await waitFor(() => expect(calls.some(c => c.startsWith('GET /api/chat/engine'))).toBe(true))
    await new Promise(r => setTimeout(r, 30))
    expect(container.querySelector('.engine-btn')).toBeNull()
  })
})

describe("An outside harness's chat", () => {
  it('asks for the way it works, and stays its own when the reply ends', async () => {
    serve(base)
    knowEngine('c1', 'ursa')
    localStorage.setItem('ade-harness-agent', '{"ursa":"execute"}')
    const bodies: Record<string, unknown>[] = []
    vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)))
      return new Response('event: harness\ndata: {"conversationId":"c1","id":"ursa","name":"URSA","agent":"execute"}\n\nevent: content\ndata: {"text":"Hi"}\n\nevent: done\ndata: {"content":"Hi","finishReason":"stop","model":"URSA · m"}\n\n',
        { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }))
    await createStudioAdapter().streamCompletion({ model: 'p/m', messages: [{ role: 'user', content: 'go' }], conversationId: 'c1' } as never, { onContent: () => {} } as never)
    expect(bodies[0]).toMatchObject({ harnessAgent: 'execute' })
    expect(knownEngine('c1')).toBe('ursa')
  })

  it("shows the chat's own thread, not the pw code session it once had", async () => {
    serve({ ...base, current: 'ursa', answered: true }, { id: 'c1', engine: 'ursa', pwcode: { session: 's1' }, messages: [] })
    const Open = () => <p data-testid="view">{useChatLink('c1').shown ? 'session' : 'thread'}</p>
    render(<Open />)
    await new Promise(r => setTimeout(r, 100))
    expect(screen.getByTestId('view')).toHaveTextContent('thread')
  })

  it("marks the Studio's replies in a chat both answered", async () => {
    chat.messages = [{ id: 'hns-1', role: 'assistant', model: 'URSA · m' }, { id: 'a2', role: 'assistant', model: 'm' }]
    render(<div className="chat-canvas"><EngineMarks />
      <div className="chat-meta"><span>now</span><span>URSA · m</span></div>
      <div className="chat-meta"><span>now</span><span>m</span></div>
    </div>)
    await waitFor(() => expect(screen.getByText('m')).toHaveAttribute('data-engine-label', 'Studio'))
    expect(screen.getByText('URSA · m')).toHaveAttribute('data-engine-label', '')
  })
})
