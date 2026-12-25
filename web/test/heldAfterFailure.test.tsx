import { act, cleanup, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type Q = { id: string; content: string; attachments?: unknown[]; retryOf?: string }
type Msg = { id: string; role: string; content: string; error?: string | null }
const chat = {
  id: 'c1' as string | undefined,
  streaming: true,
  queued: [] as Q[],
  messages: [] as Msg[],
  removed: [] as string[],
  loaded: [] as string[],
}
vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({
    currentConversation: chat.id ? { id: chat.id, messages: chat.messages } : null,
    isStreaming: chat.streaming,
    queuedMessages: chat.queued,
    removeQueuedMessage: (id: string) => { chat.removed.push(id); chat.queued = chat.queued.filter(q => q.id !== id) },
    loadConversation: async (id: string) => { chat.loaded.push(id) },
  }),
}))

import { SteerBridge, REREAD_AFTER_MS } from '../src/views/SteerBridge'

// Each post waits until the test answers it.
type Body = { id: string; text?: string; withdraw?: boolean; unsent?: boolean; after?: string; attachmentIds?: string[]; retryOf?: string; conversationId: string }
type Post = { body: Body; answer: (out: Record<string, unknown> | 'fail') => void }
let posts: Post[]

beforeEach(() => {
  posts = []
  chat.id = 'c1'; chat.streaming = true; chat.queued = []; chat.removed = []; chat.loaded = []
  chat.messages = [{ id: 'u1', role: 'user', content: 'alpha one' }]
  vi.stubGlobal('fetch', vi.fn((_url: string, init: RequestInit) => new Promise<Response>(resolve => {
    posts.push({
      body: JSON.parse(String(init.body)),
      answer: out => resolve(out === 'fail' ? new Response('no', { status: 500 }) : new Response(JSON.stringify(out))),
    })
  })))
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.useRealTimers() })

const steers = () => posts.filter(p => !p.body.withdraw && !p.body.unsent)
const keeps = () => posts.filter(p => p.body.unsent)
const flush = () => act(async () => { for (let i = 0; i < 8; i++) await Promise.resolve() })
const later = (ms: number) => act(async () => { await new Promise(r => setTimeout(r, ms)) })

/** The first message's reply fails: its message says so, and the reply ends. */
function fails(view: ReturnType<typeof render>) {
  chat.messages = [{ id: 'u1', role: 'user', content: 'alpha one', error: 'piko did not start' }]
  chat.streaming = false
  view.rerender(<SteerBridge />)
}

describe('messages queued behind a first message that failed', () => {
  it('keeps one whose post the server refused because it came after the reply ended', async () => {
    chat.queued = [{ id: 'q2', content: 'bravo two' }]
    const view = render(<SteerBridge />)
    await flush()
    expect(steers().map(p => p.body.text)).toEqual(['bravo two'])
    fails(view)
    await flush()
    // Nothing is asked of the server until the post on its way is answered.
    expect(keeps()).toHaveLength(0)
    steers()[0].answer({ queued: false }); await flush()
    expect(keeps().map(p => p.body)).toEqual([{ conversationId: 'c1', id: 'q2', text: 'bravo two', unsent: true, after: 'u1', afterText: 'alpha one' }])
    keeps()[0].answer({ kept: true }); await flush()
    expect(chat.queued).toEqual([])
    expect(chat.removed).toEqual(['q2'])
    await later(REREAD_AFTER_MS + 50)
    expect(chat.loaded).toEqual(['c1'])
  })

  it('keeps one the chat\'s queue took while the reply ran, once', async () => {
    chat.queued = [{ id: 'q2', content: 'bravo two' }]
    const view = render(<SteerBridge />)
    await flush()
    steers()[0].answer({ queued: true }); await flush()
    fails(view)
    await flush()
    expect(keeps().map(p => p.body.id)).toEqual(['q2'])
    keeps()[0].answer({ kept: true }); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(keeps()).toHaveLength(1)
    expect(chat.queued).toEqual([])
  })

  it('leaves nothing queued for Retry on the first message to bring along', async () => {
    chat.queued = [{ id: 'q2', content: 'bravo two' }, { id: 'q3', content: 'charlie three' }]
    const view = render(<SteerBridge />)
    await flush()
    fails(view)
    steers()[0].answer({ queued: false }); await flush()
    keeps()[0].answer({ kept: true }); await flush()
    keeps()[1].answer({ kept: true }); await flush()
    expect(chat.queued).toEqual([])
    expect(keeps().map(p => p.body.id)).toEqual(['q2', 'q3'])
  })

  it('keeps several in order, each after the one before, with their files', async () => {
    chat.streaming = false
    chat.messages = [{ id: 'u1', role: 'user', content: 'alpha one', error: 'piko did not start' }]
    chat.queued = [{ id: 'q2', content: 'bravo two' }, { id: 'q3', content: 'charlie three', attachments: [{ id: 'f1', filename: 'a.png' }] }, { id: 'q4', content: 'delta four' }]
    render(<SteerBridge />)
    await flush()
    expect(keeps().map(p => p.body.id)).toEqual(['q2'])
    keeps()[0].answer({ kept: true }); await flush()
    expect(keeps()[1].body).toMatchObject({ id: 'q3', text: 'charlie three', attachmentIds: ['f1'] })
    keeps()[1].answer({ kept: true }); await flush()
    keeps()[2].answer({ kept: true }); await flush()
    expect(chat.removed).toEqual(['q2', 'q3', 'q4'])
  })

  it('sends the failed message whole, with its files, for a chat that does not have it', async () => {
    const long = 'alpha ' + 'y'.repeat(6000)
    chat.streaming = false
    chat.messages = [{ id: 'u1', role: 'user', content: long, error: 'piko did not start', attachments: [{ id: 'f0', filename: 'notes.txt' }] }]
    chat.queued = [{ id: 'q2', content: 'bravo two' }]
    render(<SteerBridge />)
    await flush()
    expect(keeps()[0].body).toEqual({ conversationId: 'c1', id: 'q2', text: 'bravo two', unsent: true, after: 'u1', afterText: long, afterAttachmentIds: ['f0'] })
  })

  it('leaves one the server does not keep queued, with those after it', async () => {
    chat.streaming = false
    chat.messages = [{ id: 'u1', role: 'user', content: 'alpha one', error: 'piko did not start' }]
    chat.queued = [{ id: 'q2', content: 'bravo two' }, { id: 'q3', content: 'charlie three' }]
    const view = render(<SteerBridge />)
    await flush()
    keeps()[0].answer({ kept: false }); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(keeps()).toHaveLength(1)
    expect(chat.queued.map(q => q.id)).toEqual(['q2', 'q3'])
    await later(REREAD_AFTER_MS + 50)
    expect(chat.loaded).toEqual([])
  })

  it('keeps nothing where the reply went: the queue goes after it as now', async () => {
    chat.queued = [{ id: 'q2', content: 'bravo two' }]
    const view = render(<SteerBridge />)
    await flush()
    chat.messages = [{ id: 'u1', role: 'user', content: 'alpha one' }, { id: 'a1', role: 'assistant', content: 'done' }]
    chat.streaming = false
    view.rerender(<SteerBridge />)
    steers()[0].answer({ queued: false }); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(keeps()).toHaveLength(0)
    expect(chat.queued.map(q => q.id)).toEqual(['q2'])
  })

  it('posts no Retry queued while the reply ran to it, and keeps it with what it stands for where the reply failed', async () => {
    chat.queued = [{ id: 'q2', content: 'zulu', retryOf: 'u0' }]
    const view = render(<SteerBridge />)
    await flush()
    expect(steers()).toHaveLength(0)
    fails(view)
    await flush()
    expect(keeps().map(p => p.body)).toEqual([{ conversationId: 'c1', id: 'q2', text: 'zulu', unsent: true, after: 'u1', afterText: 'alpha one', retryOf: 'u0' }])
  })
})
