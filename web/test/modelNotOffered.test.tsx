import { useEffect } from 'react'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, useChat, type ChatAdapter, type ChatMessage } from '@parallelworks/ui/ai'
import { ModelNotOffered } from '../src/components/ModelNotOffered'

// A Studio chat answered by a model of the person's endpoint, opened again
// once that model is not offered (the endpoint's address changed, the model
// taken down): the box shows the first model offered in its place.

vi.hoisted(() => {
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const LINE = 'bed-coder is not offered now. This chat goes on with other-writer.'
const now = new Date().toISOString()
const reply = (model: string): ChatMessage => ({ id: `a-${model}`, role: 'assistant', content: 'Hello from the model.', model, createdAt: now } as ChatMessage)
const asked: ChatMessage = { id: 'u1', role: 'user', content: 'hello', createdAt: now } as ChatMessage

let offered: string[]
let messages: ChatMessage[]
let isOwner: boolean | undefined
const adapter = () => ({
  conversations: {
    list: async () => [{ id: 'c1', title: 'hello', createdAt: now, updatedAt: now }],
    // After the models, as in the Studio, where the list is read as the page opens.
    get: async () => { await new Promise(r => setTimeout(r, 30)); return { id: 'c1', title: 'hello', createdAt: now, updatedAt: now, messages, ...(isOwner === undefined ? {} : { isOwner }) } },
    create: async () => ({ id: 'c2', title: '', createdAt: now, updatedAt: now }),
    rename: async () => {}, remove: async () => {},
  },
  streamCompletion: async () => {},
  models: { list: async () => ({ models: offered.map(id => ({ id, name: id.split('/')[1] })), unreachableSessions: [] }) },
}) as unknown as ChatAdapter

// The box, as the picker sets it.
let pick: (id: string) => void = () => {}
function Box({ id }: { id: string | null }) {
  const { selectedProvider, setSelectedProvider, loadConversation, currentConversation } = useChat()
  pick = setSelectedProvider
  // The chat opened, as the thread opens it.
  useEffect(() => { if (id) void loadConversation(id) }, [id, loadConversation])
  return <><span data-testid="box">{selectedProvider}</span><span data-testid="read">{currentConversation?.messages?.length ?? 0}</span></>
}

const open = (id: string | null = 'c1') => render(
  <ChatProvider adapter={adapter()} currentUser={{ username: 'alex' }} navigation={{ toConversation: () => {}, toNewChat: () => {} }} activeConversationId={id ?? undefined}>
    <Box id={id} /><ModelNotOffered conversationId={id} />
  </ChatProvider>,
)
const settle = () => act(async () => { await new Promise(r => setTimeout(r, 60)) })

beforeEach(() => { localStorage.clear(); offered = ['me/other-writer', 'me/third']; messages = [asked, reply('me/bed-coder')]; isOwner = undefined })
afterEach(() => { cleanup() })

describe("a chat whose last reply's model is not offered now", () => {
  it('says once, quietly, that it goes on with the model in its box', async () => {
    open()
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/other-writer'))
    await waitFor(() => expect(screen.getByText(LINE)).toBeInTheDocument())
    expect(screen.getAllByTestId('model-not-offered')).toHaveLength(1)
  })

  it('says nothing where the model is still offered, or in a chat with no reply yet', async () => {
    offered = ['me/other-writer', 'me/bed-coder']
    open()
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/bed-coder'))
    await settle()
    expect(screen.queryByTestId('model-not-offered')).toBeNull()
    cleanup()
    offered = ['me/other-writer']
    messages = [asked]
    open()
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/other-writer'))
    await settle()
    expect(screen.queryByTestId('model-not-offered')).toBeNull()
  })

  it('goes once the person picks a model in the box', async () => {
    open()
    await waitFor(() => expect(screen.getByText(LINE)).toBeInTheDocument())
    act(() => pick('me/third'))
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/third'))
    expect(screen.queryByTestId('model-not-offered')).toBeNull()
  })

  // A chat moved to the Studio from piko or an outside harness: their
  // replies' models are never in the Studio's list.
  const moved = (id: string, model: string): ChatMessage => ({ id, role: 'assistant', content: 'Done.', model, createdAt: now } as ChatMessage)
  it.each([
    ["piko's", [asked, moved('a-p1', 'piko · glm-5')]],
    ["piko's with no model named", [asked, moved('a-p2', 'piko')]],
    ["piko's from before the rename", [asked, moved('a-p3', 'pw code · glm-5')]],
    ["piko's, read from its session", [asked, moved('pwh-7', 'glm-5')]],
    ["an outside harness's", [asked, moved('hns-1767000000000', 'URSA · gpt-oss')]],
    ["piko's, after one of the Studio's", [asked, reply('me/bed-coder'), { ...asked, id: 'u2' }, moved('a-p4', 'piko · glm-5')]],
  ])('says nothing where the last reply is %s', async (_, said) => {
    messages = said as ChatMessage[]
    open()
    await waitFor(() => expect(screen.getByTestId('read').textContent).toBe(String(messages.length)))
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/other-writer'))
    await settle()
    expect(screen.queryByTestId('model-not-offered')).toBeNull()
  })

  it('says nothing in a chat the viewer can read but not add to', async () => {
    isOwner = false
    open()
    await waitFor(() => expect(screen.getByTestId('read').textContent).toBe('2'))
    await waitFor(() => expect(screen.getByTestId('box').textContent).toBe('me/other-writer'))
    await settle()
    expect(screen.queryByTestId('model-not-offered')).toBeNull()
  })
})
