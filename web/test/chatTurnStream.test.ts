import { afterEach, describe, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'
import { CHAT_TURN_EVENT } from '../src/chatTurn'

// A reply the Studio writes: the server keeps the person's message before
// the stream's first word, so the chat list may read its last turn then.

afterEach(() => { vi.unstubAllGlobals() })

const stream = (status: number) => vi.fn(async (url: string) => String(url).startsWith('/api/chat/stream')
  ? new Response(status === 200 ? 'event: content\ndata: {"text":"Hi"}\n\nevent: done\ndata: {"content":"Hi","finishReason":"stop","model":"m"}\n\n' : '{"error":"no"}',
    { status, headers: { 'Content-Type': status === 200 ? 'text/event-stream' : 'application/json' } })
  : new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }))

describe('a reply the Studio writes', () => {
  it('says the chat’s turn was kept once its stream begins, and not for a stream refused', async () => {
    const turned: string[] = []
    const on = (e: Event) => turned.push((e as CustomEvent<string>).detail)
    window.addEventListener(CHAT_TURN_EVENT, on)
    try {
      vi.stubGlobal('fetch', stream(200))
      await createStudioAdapter().streamCompletion({ model: 'p/m', messages: [{ role: 'user', content: 'go' }], conversationId: 'c1' } as never, { onContent: () => {} } as never)
      expect(turned).toEqual(['c1'])
      vi.stubGlobal('fetch', stream(400))
      await createStudioAdapter().streamCompletion({ model: 'p/m', messages: [{ role: 'user', content: 'go' }], conversationId: 'c2' } as never, { onContent: () => {} } as never).catch(() => {})
      expect(turned).toEqual(['c1'])
    } finally {
      window.removeEventListener(CHAT_TURN_EVENT, on)
    }
  })
})
