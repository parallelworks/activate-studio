import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const chat = vi.hoisted(() => ({ loadConversation: vi.fn(async () => {}), streaming: false, messages: [] as unknown[] }))
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c9', messages: chat.messages }, isStreaming: chat.streaming, loadConversation: chat.loadConversation, models: [], providerIssues: [], unreachableSessions: [], selectedProvider: null, setSelectedProvider: () => {} }),
}))

// pw code's own model picker, which its chats have in the composer.
vi.mock('../src/code/AgentModelControls', () => ({ AgentModelControls: () => null }))

import userEvent from '@testing-library/user-event'
import { EngineMarks, PWCodeEngine } from '../src/components/PWCodeEngine'
import { ComposerEngineSlot } from '../src/pwcode/NewChatModel'
import { askedAgent, forgetEngines, getLastEngine, harnessAgent, knowEngine, knownEngine, setHarnessAgent } from '../src/chatEngine'
import { createStudioAdapter } from '../src/adapter'
import { useChatLink } from '../src/pwcode/useChatLink'

const URSA = {
  id: 'ursa', name: 'URSA', hint: 'A scientific agent harness.', reason: null as string | null, picksModel: true,
  agents: [{ id: 'chat', name: 'Chat', hint: 'Answers.' }, { id: 'execute', name: 'Execute', hint: 'Writes and runs code.' }],
}
const base = { setting: 'auto', default: 'studio', pwcode: false, reason: 'piko is not here', harnesses: [URSA], harnessAgent: '' }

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
  it('is offered beside the Studio where piko is not, and takes the chat', async () => {
    const calls = serve(base)
    render(<PWCodeEngine conversationId="c1" />)
    const button = await screen.findByTitle('What answers this conversation: URSA or the Studio')
    expect(button).toHaveTextContent('Studio')
    fireEvent.click(button)
    expect(screen.queryByRole('button', { name: /^piko/ })).toBeNull()
    const row = await screen.findByRole('button', { name: /^URSA/ })
    expect(row).toHaveTextContent('A scientific agent harness.')
    fireEvent.click(row)
    await waitFor(() => expect(calls).toContain('PUT /api/chat/conversations/c1/engine {"engine":"ursa"}'))
    // Its agent is chosen in the composer, so the menu closes on it.
    await waitFor(() => expect(screen.queryByRole('button', { name: /^URSA A/ })).toBeNull())
    await waitFor(() => expect(button).toHaveTextContent(/^URSA$/))
    expect(knownEngine('c1')).toBe('ursa')
    // New chats start where this one is.
    expect(getLastEngine()).toBe('ursa')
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
    expect(await screen.findByRole('button', { name: /^Studio/ })).toBeDisabled()
    expect(screen.getByText('A reply is being written; switch what answers when it ends.')).toBeInTheDocument()
  })

  it('shows no menu where there is neither piko nor a harness', async () => {
    const calls = serve({ ...base, harnesses: [] })
    const { container } = render(<PWCodeEngine conversationId="c1" />)
    await waitFor(() => expect(calls.some(c => c.startsWith('GET /api/chat/engine'))).toBe(true))
    await new Promise(r => setTimeout(r, 30))
    expect(container.querySelector('.engine-btn')).toBeNull()
  })
})

describe("An outside harness's agent in the composer", () => {
  // The chat bar's menu and the composer's slot, in the chat they are of.
  const Chat = ({ id }: { id: string | null }) => (
    <div className="chat-canvas"><PWCodeEngine conversationId={id} /><ComposerEngineSlot conversationId={id} hasSession={false} /></div>
  )
  const chip = () => screen.findByRole('combobox', { name: 'How URSA works in this chat' })

  it('starts as the first, says what each is, and the next message goes out with the one chosen', async () => {
    serve({ ...base, current: 'ursa', answered: true })
    render(<Chat id="c1" />)
    expect(await chip()).toHaveTextContent('Chat')
    expect(askedAgent('c1')).toEqual({})
    await userEvent.click(await chip())
    expect(await screen.findByRole('option', { name: /^Chat/ })).toHaveAccessibleDescription('Answers.')
    const execute = screen.getByRole('option', { name: /^Execute/ })
    expect(execute).toHaveAccessibleDescription('Writes and runs code.')
    await userEvent.click(execute)
    await waitFor(async () => expect(await chip()).toHaveTextContent('Execute'))
    expect(askedAgent('c1')).toEqual({ harnessAgent: 'execute' })
    // New chats start with it too.
    expect(harnessAgent('ursa', null)).toBe('execute')
  })

  it('is chosen with the keyboard', async () => {
    vi.stubGlobal('PointerEvent', window.PointerEvent ?? MouseEvent)
    serve({ ...base, current: 'ursa', answered: true })
    render(<Chat id="c1" />)
    ;(await chip()).focus()
    await userEvent.keyboard('{Enter}')
    await screen.findByRole('option', { name: /^Execute/ })
    await userEvent.keyboard('{ArrowDown}{Enter}')
    await waitFor(() => expect(harnessAgent('ursa', 'c1')).toBe('execute'))
  })

  it("is the chat's own, from the server, over the one last chosen here", async () => {
    localStorage.setItem('ade-harness-agent', '{"ursa":"chat"}')
    serve({ ...base, current: 'ursa', answered: true, harnessAgent: 'execute' })
    render(<Chat id="c1" />)
    await waitFor(async () => expect(await chip()).toHaveTextContent('Execute'))
  })

  it('is the last one chosen in a new chat, wherever that was', () => {
    setHarnessAgent('ursa', 'execute', null)
    setHarnessAgent('ursa', 'chat', 'c1')
    expect(harnessAgent('ursa', null)).toBe('chat')
  })

  it('is not changed while a reply is being written, and says why', async () => {
    chat.streaming = true
    serve({ ...base, current: 'ursa', answered: true })
    render(<Chat id="c1" />)
    expect(await chip()).toHaveAttribute('aria-disabled', 'true')
    expect(await chip()).toHaveAccessibleDescription('A reply is being written; switch what answers when it ends.')
    fireEvent.click(await chip())
    expect(screen.queryByRole('option', { name: /^Execute/ })).toBeNull()
  })

  it('is not there where the Studio or piko answers', async () => {
    for (const current of ['studio', 'pwcode']) {
      forgetEngines()
      serve({ ...base, pwcode: true, reason: null, current, answered: true })
      const { container, unmount } = render(<Chat id="c1" />)
      await waitFor(() => expect(container.querySelector('.chat-canvas')).toHaveAttribute('data-engine', current))
      await new Promise(r => setTimeout(r, 30))
      expect(screen.queryByRole('combobox', { name: /How URSA works/ })).toBeNull()
      unmount()
    }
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

  it("shows the chat's own thread, not the piko session it once had", async () => {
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
