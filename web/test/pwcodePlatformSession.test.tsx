import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { SWRConfig } from 'swr'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe("a session whose machine's pw code is on another ACTIVATE platform", () => {
  it('offers the restart beside Try again, then reads the session again', async () => {
    const unsaid = 'pw code on cluster-a does not say which ACTIVATE platform it runs on; this Studio uses studio.example.'
    const sent: unknown[] = []
    let up = false
    let read = 0
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
      const path = new URL(req.url).pathname
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': status < 400 ? 'application/json' : 'application/problem+json' } })
      if (path === '/api/chat/pwcode/restart') { sent.push(await req.json()); up = true; return json({ restarted: true }) }
      if (path === '/api/code/sessions') return json({ machines: [], sessions: [] })
      if (!/\/sessions\/s9/.test(path)) return json({ title: 'Bad Gateway', status: 502, detail: 'Down.' }, 502)
      if (up) { read++; return json({ title: 'Bad Gateway', status: 502, detail: 'Something else.' }, 502) }
      return json({ title: 'Conflict', status: 409, detail: unsaid, platform: { site: 'pw://me/cluster-a', daemon: null, studio: 'studio.example', elsewhere: false } }, 409)
    }))
    const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
    render(
      <SWRConfig value={{ provider: () => new Map() }}>
        <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ push: () => {}, replace: () => {} } as never}>
          <PWCodeSession conversationId="c1" machine="m2" sessionId="s9" username="alex" />
        </ChatProvider>
      </SWRConfig>,
    )
    const failed = within((await screen.findByRole('button', { name: 'Try again' }, { timeout: 5000 })).parentElement!)
    expect(failed.getByRole('alert')).toHaveTextContent(unsaid)
    fireEvent.click(failed.getByRole('button', { name: 'Restart pw code on studio.example' }))
    await waitFor(() => expect(read).toBeGreaterThan(0), { timeout: 5000 })
    await waitFor(() => expect(screen.queryByRole('button', { name: /Restart pw code/ })).toBeNull())
    expect(sent).toEqual([{ sessions: 0, conversation: 'c1', machine: 'm2' }])
  }, 20_000)
})
