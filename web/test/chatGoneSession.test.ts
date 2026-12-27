import { afterEach, describe, expect, it, vi } from 'vitest'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

import { pwClient } from '../src/pwcode/api'
import { showSessionOf } from '../src/pwcode/sessionChat'
import { KEPT_IN_EVENT, type KeptIn } from '../src/chatGone'
import { CHAT_TURN_EVENT } from '../src/chatTurn'

const CHAT = '22222222-0000-4000-8000-000000000001'
const NEW = '33333333-0000-4000-8000-000000000002'
const SAID = 'This chat is no longer on the Studio. Your message is kept in a new chat, without the earlier messages.'

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

function studio(answer: () => Response) {
  const seen: Request[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    seen.push(input as Request)
    // As a browser: what was sent has its body read, and gives it once.
    await (input as Request).text()
    return answer()
  }))
  return seen
}

const send = () => pwClient.POST('/api/code/machines/{machine}/sessions/{id}/messages' as never, { params: { path: { machine: 'studio', id: 's1' } }, body: { text: 'hello', sendId: 'snd-1' } } as never)

describe("a chat's piko session", () => {
  it('is sent each request with the chat it is shown for, and none once it is not shown', async () => {
    const seen = studio(() => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }))
    const stop = showSessionOf(CHAT, 'studio', 's1')
    await send()
    expect(seen.at(-1)!.headers.get('X-Studio-Chat')).toBe(CHAT)
    stop()
    await send()
    expect(seen.at(-1)!.headers.get('X-Studio-Chat')).toBeNull()
  })

  it('says a message the Studio kept in the chat, so its list reads its last turn again', async () => {
    let status = 200
    studio(() => new Response(status === 200 ? '{}' : JSON.stringify({ detail: 'busy' }), { status, headers: { 'Content-Type': 'application/json' } }))
    const stop = showSessionOf(CHAT, 'studio', 's1')
    const turned: string[] = []
    const on = (e: Event) => turned.push((e as CustomEvent<string>).detail)
    window.addEventListener(CHAT_TURN_EVENT, on)
    await send()
    status = 409
    await pwClient.POST('/api/code/machines/{machine}/sessions/{id}/messages' as never, { params: { path: { machine: 'studio', id: 's1' } }, body: { text: 'again', sendId: 'snd-2' } } as never)
    status = 200
    await pwClient.GET('/api/code/machines/{machine}/sessions/{id}/palette', { params: { path: { machine: 'studio', id: 's1' } } })
    window.removeEventListener(CHAT_TURN_EVENT, on)
    stop()
    expect(turned).toEqual([CHAT])
  })

  it('opens the new chat a message to it was kept in, once the chat is no longer there', async () => {
    studio(() => new Response(JSON.stringify({ title: 'Not Found', status: 404, detail: SAID, error: SAID, keptIn: NEW }), { status: 404, headers: { 'Content-Type': 'application/problem+json' } }))
    const stop = showSessionOf(CHAT, 'studio', 's1')
    const kept: KeptIn[] = []
    const on = (e: Event) => kept.push((e as CustomEvent<KeptIn>).detail)
    window.addEventListener(KEPT_IN_EVENT, on)
    await send()
    window.removeEventListener(KEPT_IN_EVENT, on)
    stop()
    expect(kept).toEqual([{ from: CHAT, to: NEW, said: SAID, text: 'hello' }])
  })
})
