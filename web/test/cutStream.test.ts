import { afterEach, describe, expect, it, vi } from 'vitest'

// The server ends every turn with done or error. A stream that ends with
// neither was cut, whatever came before it: the app's WebKitGTK reports a
// connection dropped mid-body as a clean end, other browsers as a read
// error. A cut reply is followed where it runs on, and otherwise its
// message gets Retry; it is never taken as a finished reply.
describe('a reply whose stream ends without done or error', () => {
  afterEach(() => { vi.unstubAllGlobals(); vi.resetModules() })

  const block = (event: string, data: unknown) => `event: ${event}\ndata: ${JSON.stringify(data)}\n\n`
  const some = block('content', { text: 'The first half of the ans' })
  /** The stream's blocks, then a clean end (WebKitGTK) or a read error.
   *  running is what /generating answers (null: nothing runs; a function:
   *  asked each time, and it may throw, as for a Studio not reached);
   *  stored, the chat's messages. */
  const serve = (blocks: string, end: 'clean' | 'error', running: unknown, stored: unknown[] = [], date?: string) => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/generating')) {
        const now = typeof running === 'function' ? running() : running
        return now === null ? { ok: false, status: 404, json: async () => null } : { ok: true, status: 200, json: async () => now }
      }
      if (url.endsWith('/api/chat/conversations/c1')) return { ok: true, status: 200, json: async () => ({ id: 'c1', messages: stored }) }
      let sent = false
      const body = new ReadableStream<Uint8Array>({
        pull(c) {
          if (!sent) { sent = true; c.enqueue(new TextEncoder().encode(blocks)); return }
          if (end === 'clean') c.close()
          else c.error(new TypeError('network error'))
        },
      })
      return { ok: true, status: 200, body, headers: new Headers(date ? { Date: date } : {}) }
    }))
  }
  const read = async () => {
    const { createStudioAdapter } = await import('../src/adapter')
    const handlers = { onContent: () => {}, onReasoning: () => {} }
    return createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1', userMessageId: 'u1' } as never, handlers as never)
  }

  for (const end of ['clean', 'error'] as const) {
    it(`after some of the reply, ${end === 'clean' ? 'as a clean end' : 'as a read error'}: Retry, where nothing runs on`, async () => {
      serve(some, end, null)
      await expect(read()).rejects.toThrow('The reply was cut off before it ended')
    }, 30_000)

    it(`after some of the reply, ${end === 'clean' ? 'as a clean end' : 'as a read error'}: says it runs on, where the Studio still writes it`, async () => {
      serve(some, end, { messageId: 'live-1', content: 'The first half of the answer, and more', reasoning: '' })
      await expect(read()).rejects.toThrow('the Studio is still writing it')
    }, 30_000)

    it(`after done, ${end === 'clean' ? 'as a clean end' : 'as a read error'}: the reply`, async () => {
      serve(some + block('done', { finishReason: 'stop', model: 'm' }), end, null)
      await expect(read()).resolves.toMatchObject({ content: 'The first half of the ans', finishReason: 'stop' })
    }, 30_000)

    it(`after an error that follows some of the reply, ${end === 'clean' ? 'as a clean end' : 'as a read error'}: the reply as it came`, async () => {
      serve(some + block('error', { message: 'the model failed' }), end, null)
      await expect(read()).resolves.toMatchObject({ content: 'The first half of the ans' })
    }, 30_000)
  }

  it('where the Studio is not reached, asks again, and says nothing runs only once it answers so', async () => {
    let asked = 0
    serve(some, 'clean', () => { if (++asked < 3) throw new TypeError('Failed to fetch'); return null })
    await expect(read()).rejects.toThrow('The reply was cut off before it ended')
    expect(asked).toBe(3)
  }, 30_000)

  it('where the Studio stays away, says the connection to it was lost, and offers no Retry words', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'Date'] })
    try {
      serve(some, 'clean', () => { throw new TypeError('Failed to fetch') })
      const got = read().then(() => 'resolved', (e: Error) => e.message)
      for (let i = 0; i < 25; i++) await vi.advanceTimersByTimeAsync(1000)
      expect(await got).toBe('The connection to the Studio was lost. Open this chat again to see the reply.')
    } finally { vi.useRealTimers() }
  }, 30_000)

  it('where nothing runs and the chat stores the reply already, is that reply, with no error', async () => {
    serve(some, 'error', null, [
      { id: 'u1', role: 'user', content: 'q' },
      { id: 'srv-1', role: 'assistant', parentId: 'u1', content: 'An older answer.', finishReason: 'stop' },
      { id: 'srv-2', role: 'assistant', parentId: 'u1', content: 'The first half of the answer, and the rest.', finishReason: 'stop', model: 'm' },
    ])
    await expect(read()).resolves.toMatchObject({ content: 'The first half of the answer, and the rest.', messageId: 'srv-2', finishReason: 'stop' })
  }, 30_000)

  it('where nothing runs and the chat stores only another reply to the message (an earlier regenerate), Retry', async () => {
    serve(some, 'clean', null, [
      { id: 'u1', role: 'user', content: 'q' },
      { id: 'srv-1', role: 'assistant', parentId: 'u1', content: 'An older answer.', finishReason: 'stop' },
    ])
    await expect(read()).rejects.toThrow('The reply was cut off before it ended')
  }, 30_000)

  // The second the Studio answered the stream (its Date header) tells this
  // stream's stored reply from an older one to the same message.
  const opened = 'Fri, 25 Dec 2026 14:00:07 GMT'
  const older = { id: 'srv-1', role: 'assistant', parentId: 'u1', content: 'The first half of the answer, as before.', finishReason: 'stop', timestamp: '2026-12-25T13:58:00.000Z' }
  const ours = { id: 'srv-2', role: 'assistant', parentId: 'u1', content: 'The whole answer, written while the page was away.', finishReason: 'stop', model: 'm', timestamp: '2026-12-25T14:00:31.250Z' }

  it('with nothing shown and the reply stored meanwhile, is that reply, with no Retry', async () => {
    serve('', 'clean', null, [{ id: 'u1', role: 'user', content: 'q' }, older, ours], opened)
    await expect(read()).resolves.toMatchObject({ content: ours.content, messageId: 'srv-2', finishReason: 'stop' })
  }, 30_000)

  it('with nothing shown and only an older reply stored, Retry', async () => {
    serve('', 'error', null, [{ id: 'u1', role: 'user', content: 'q' }, older], opened)
    await expect(read()).rejects.toThrow('The reply was cut off before it arrived')
  }, 30_000)

  it('with some shown, takes the reply stored in the same second the stream opened, and not an older one that starts the same', async () => {
    serve(some, 'clean', null, [{ id: 'u1', role: 'user', content: 'q' }, older], opened)
    await expect(read()).rejects.toThrow('The reply was cut off before it ended')
    vi.resetModules()
    const same = { ...ours, content: 'Another start altogether.', timestamp: '2026-12-25T14:00:07.010Z' }
    serve(some, 'error', null, [{ id: 'u1', role: 'user', content: 'q' }, older, same], opened)
    await expect(read()).resolves.toMatchObject({ content: 'Another start altogether.', messageId: 'srv-2' })
  }, 30_000)

  it('stopped from another page: the words so far as the reply, or, with none, as on the page that pressed Stop', async () => {
    serve(some + block('done', { finishReason: 'stopped', content: 'The first half of the ans', model: 'm', messageId: 'srv-3' }), 'clean', null)
    await expect(read()).resolves.toMatchObject({ content: 'The first half of the ans', finishReason: 'stopped', messageId: 'srv-3' })
    vi.resetModules()
    serve(block('done', { finishReason: 'stopped', content: '', model: 'm' }), 'clean', null)
    await expect(read()).rejects.toMatchObject({ name: 'AbortError' })
  }, 30_000)
})
