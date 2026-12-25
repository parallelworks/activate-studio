import { act, render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type Q = { id: string; content: string; attachments?: unknown[] }
const chat = {
  id: 'c1' as string | undefined,
  streaming: true,
  queued: [] as Q[],
  removed: [] as string[],
}
vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({
    currentConversation: chat.id ? { id: chat.id } : null,
    isStreaming: chat.streaming,
    queuedMessages: chat.queued,
    removeQueuedMessage: (id: string) => { chat.removed.push(id); chat.queued = chat.queued.filter(q => q.id !== id) },
  }),
}))

const said = vi.hoisted(() => [] as string[])
vi.mock('@parallelworks/ui', () => ({ toast: { info: (s: string) => { said.push(s) } } }))

import { SteerBridge, STEER_REFUSED, STEER_WITHIN_MS } from '../src/views/SteerBridge'

// Each post waits until the test answers it.
type Post = { body: { id: string; text?: string; withdraw?: boolean; conversationId: string }; answer: (queued: boolean | 'fail') => void; signal?: AbortSignal }
let posts: Post[]

beforeEach(() => {
  posts = []
  chat.id = 'c1'; chat.streaming = true; chat.queued = []; chat.removed = []; said.length = 0
  vi.stubGlobal('fetch', vi.fn((_url: string, init: RequestInit) => new Promise<Response>((resolve, reject) => {
    const signal = init.signal ?? undefined
    signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
    posts.push({
      body: JSON.parse(String(init.body)), signal,
      answer: q => q === 'fail' ? resolve(new Response('no', { status: 500 })) : resolve(new Response(JSON.stringify({ queued: q }))),
    })
  })))
})
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

const queue = (...texts: string[]) => texts.map((t, i) => ({ id: `q${i + 2}`, content: t }))
const steers = () => posts.filter(p => !p.body.withdraw).map(p => p.body.text)
const flush = () => act(async () => { for (let i = 0; i < 5; i++) await Promise.resolve() })

describe('messages queued while a reply runs go to it in the order sent', () => {
  it('posts four one at a time, each after the one before is answered', async () => {
    chat.queued = queue('message 2', 'message 3', 'message 4', 'message 5')
    const view = render(<SteerBridge />)
    await flush()
    expect(steers()).toEqual(['message 2'])
    posts[0].answer(true); await flush()
    expect(steers()).toEqual(['message 2', 'message 3'])
    posts[1].answer(true); await flush()
    posts[2].answer(true); await flush()
    expect(steers()).toEqual(['message 2', 'message 3', 'message 4', 'message 5'])
    posts[3].answer(true); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(steers()).toHaveLength(4)
  })

  it('keeps the rest queued behind a post that fails, for the turn after the reply', async () => {
    chat.queued = queue('message 2', 'message 3', 'message 4')
    const view = render(<SteerBridge />)
    await flush()
    posts[0].answer('fail'); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(steers()).toEqual(['message 2'])
    expect(chat.queued.map(q => q.content)).toEqual(['message 2', 'message 3', 'message 4'])
  })

  it('keeps one the server would not take for the reply queued, with those after it, for the turn after the reply', async () => {
    chat.queued = queue('message 2', 'message 3')
    const view = render(<SteerBridge />)
    await flush()
    posts[0].answer(false); await flush()
    view.rerender(<SteerBridge />); await flush()
    expect(steers()).toEqual(['message 2'])
    expect(chat.removed).toEqual([])
    expect(chat.queued.map(q => q.content)).toEqual(['message 2', 'message 3'])
  })

  it('keeps the rest queued behind a post that does not answer in time', async () => {
    vi.useFakeTimers()
    chat.queued = queue('message 2', 'message 3', 'message 4')
    render(<SteerBridge />)
    await flush()
    await act(async () => { vi.advanceTimersByTime(STEER_WITHIN_MS + 1) })
    await flush()
    expect(posts[0].signal?.aborted).toBe(true)
    expect(steers()).toEqual(['message 2'])
    // Its answer was lost, but the reply took it: it leaves the queue then,
    // so it does not go again in the turn after.
    act(() => { window.dispatchEvent(new CustomEvent('ade-steer-applied', { detail: 'q2' })) })
    expect(chat.queued.map(q => q.content)).toEqual(['message 3', 'message 4'])
    expect(posts.filter(p => p.body.withdraw)).toHaveLength(0)
  })

  it('posts none after the reply ends while the second of three is on its way', async () => {
    chat.queued = queue('message 2', 'message 3', 'message 4')
    const view = render(<SteerBridge />)
    await flush()
    posts[0].answer(true); await flush()
    chat.streaming = false
    view.rerender(<SteerBridge />)
    posts[1].answer(false); await flush()
    expect(steers()).toEqual(['message 2', 'message 3'])
  })

  it('posts none of a chat the person left, and to no other chat', async () => {
    chat.queued = queue('message 2', 'message 3')
    const view = render(<SteerBridge />)
    await flush()
    chat.id = 'c2'; chat.queued = []
    view.rerender(<SteerBridge />)
    posts[0].answer(true); await flush()
    expect(steers()).toEqual(['message 2'])
    expect(posts.every(p => p.body.conversationId === 'c1')).toBe(true)
  })

  it('skips one taken back before it goes, and takes back one the server holds', async () => {
    chat.queued = queue('message 2', 'message 3', 'message 4')
    const view = render(<SteerBridge />)
    await flush()
    chat.queued = chat.queued.filter(q => q.id !== 'q3')
    view.rerender(<SteerBridge />)
    posts[0].answer(true); await flush()
    expect(steers()).toEqual(['message 2', 'message 4'])
    chat.queued = chat.queued.filter(q => q.id !== 'q2')
    view.rerender(<SteerBridge />); await flush()
    expect(posts.filter(p => p.body.withdraw).map(p => p.body.id)).toEqual(['q2'])
  })

  it('lets none pass one with attachments, which goes as a turn', async () => {
    chat.queued = [{ id: 'q2', content: 'message 2' }, { id: 'q3', content: 'message 3', attachments: [{ id: 'a' }] }, { id: 'q4', content: 'message 4' }]
    render(<SteerBridge />)
    await flush()
    posts[0].answer(true); await flush()
    expect(steers()).toEqual(['message 2'])
  })

  it('keeps one the reply refused as too long queued, with those after it, for the turn after the reply, and says so once', async () => {
    chat.queued = queue('message 2', 'message 3', 'message 4')
    const view = render(<SteerBridge />)
    await flush()
    posts[0].answer(true); await flush()
    expect(steers()).toEqual(['message 2', 'message 3'])
    const refused = (id: string, why: string) => act(() => { window.dispatchEvent(new CustomEvent('ade-steer-refused', { detail: { id, why } })) })
    refused('q2', 'Too long for the reply.')
    posts[1].answer(true); await flush()
    refused('q3', 'Too long for the reply.')
    view.rerender(<SteerBridge />); await flush()
    // message 4 is posted too, so that the server holds it with them; the
    // reply refuses it as well, and none leaves the queue.
    expect(steers()).toEqual(['message 2', 'message 3', 'message 4'])
    posts[2].answer(true); await flush()
    refused('q4', 'Too long for the reply.')
    expect(chat.removed).toEqual([])
    expect(chat.queued.map(q => q.content)).toEqual(['message 2', 'message 3', 'message 4'])
    expect(said).toEqual(['Too long for the reply.'])
    // Taken out of the queue while the reply runs, it is taken back from
    // the server, which would otherwise keep it.
    chat.queued = chat.queued.filter(q => q.id !== 'q2')
    view.rerender(<SteerBridge />); await flush()
    expect(posts.filter(p => p.body.withdraw).map(p => p.body.id)).toEqual(['q2'])
  })

  it('says the Studio\'s own words where the server gave none', async () => {
    chat.queued = queue('message 2')
    render(<SteerBridge />)
    await flush()
    posts[0].answer(true); await flush()
    act(() => { window.dispatchEvent(new CustomEvent('ade-steer-refused', { detail: { id: 'q2' } })) })
    expect(said).toEqual([STEER_REFUSED])
  })
})
