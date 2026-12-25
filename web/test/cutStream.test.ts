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
  /** The stream's blocks, then a clean end (WebKitGTK) or a read error. */
  const serve = (blocks: string, end: 'clean' | 'error', running: unknown) => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/generating')) return running === null ? { ok: false, status: 404, json: async () => null } : { ok: true, status: 200, json: async () => running }
      let sent = false
      const body = new ReadableStream<Uint8Array>({
        pull(c) {
          if (!sent) { sent = true; c.enqueue(new TextEncoder().encode(blocks)); return }
          if (end === 'clean') c.close()
          else c.error(new TypeError('network error'))
        },
      })
      return { ok: true, status: 200, body }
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
})
