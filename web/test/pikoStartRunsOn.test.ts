import { afterEach, describe, expect, it, vi } from 'vitest'

// A new piko chat's first message is the Studio's to send once it has it:
// when the page's connection drops as it starts, the chat waits for the
// session and shows it with piko at work, as when the stream stays, with no
// card saying the reply was cut off (and no Retry to send it twice).
describe("a piko chat's first message whose stream drops", () => {
  afterEach(() => { vi.unstubAllGlobals(); vi.resetModules() })

  // How the stream ends: closed with nothing said, or the connection failing.
  const bodies = {
    closed: () => new ReadableStream({ start(c) { c.close() } }),
    dropped: () => new ReadableStream({ pull(c) { c.error(new Error('network')) } }),
  }

  const serve = (how: keyof typeof bodies, pikoAtWork: () => unknown, session: () => string) => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url === '/api/chat/stream') return { ok: true, status: 200, body: bodies[how]() }
      const body = url.endsWith('/generating') ? pikoAtWork() : { id: 'c1', messages: [], pwcode: session() ? { session: session(), url: 'https://platform.example/code?session=s1', model: 'm1' } : null }
      return { ok: true, status: 200, json: async () => body, text: async () => JSON.stringify(body) }
    }))
  }

  for (const how of ['closed', 'dropped'] as const) {
    it(`shows the session once it is there (stream ${how})`, async () => {
      let reads = 0
      serve(how, () => ({ messageId: 'piko-u1', content: '', reasoning: '', piko: true }), () => (++reads > 2 ? 's1' : ''))
      const seen: string[] = []
      for (const name of ['ade-pwcode-session', 'ade:chat-answered']) window.addEventListener(name, e => seen.push(`${name} ${JSON.stringify((e as CustomEvent).detail)}`))
      const { createStudioAdapter } = await import('../src/adapter')
      const handlers = { onContent: () => {}, onReasoning: () => {} }
      const err = await createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1' } as never, handlers as never).catch(e => e)
      expect(err).toBeInstanceOf(DOMException)
      expect((err as DOMException).name).toBe('AbortError')
      expect(seen).toContain('ade-pwcode-session {"conversationId":"c1","session":"s1","url":"https://platform.example/code?session=s1","model":"m1"}')
      expect(seen).toContain('ade:chat-answered {"conversationId":"c1"}')
    }, 30_000)
  }

  it('gives Retry where the start ended with no session', async () => {
    let asks = 0
    serve('closed', () => (++asks > 1 ? null : { messageId: 'piko-u1', content: '', reasoning: '', piko: true }), () => '')
    const { createStudioAdapter } = await import('../src/adapter')
    const handlers = { onContent: () => {}, onReasoning: () => {} }
    await expect(createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1' } as never, handlers as never))
      .rejects.toThrow('piko did not take the message. Retry sends it again.')
  }, 30_000)

  it('is cut off, with Retry, where nothing runs on', async () => {
    serve('closed', () => null, () => '')
    const { createStudioAdapter } = await import('../src/adapter')
    const handlers = { onContent: () => {}, onReasoning: () => {} }
    await expect(createStudioAdapter().streamCompletion({ model: 'm', messages: [], conversationId: 'c1' } as never, handlers as never))
      .rejects.toThrow('The reply was cut off before it arrived')
  }, 30_000)
})
