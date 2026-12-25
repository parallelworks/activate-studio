import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatProvider, type ChatAdapter } from '@parallelworks/ui/ai'
import { SWRConfig } from 'swr'
import { PWCodeSession } from '../src/pwcode/PWCodeSession'
import { pwClient, UNFILLED_PATH } from '../src/pwcode/api'
import { forgetChat } from '../src/chatRecord'

// The session view's client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

const now = new Date().toISOString()
const machine = { id: 'studio', name: 'box', kind: 'existing', status: 'connected', remoteStart: true, hostname: 'box.example', daemonId: 'd1' }
const listed = { machineId: 'studio', id: 's1', name: 'bravo', status: 'running', workspace: '/w', createdAt: now, updatedAt: now, messageCount: 1 }
// A reply being written, as the session's transcript has it: the Studio
// passes a daemon's on as it is, with no machine for a session it reaches
// itself.
const detail = {
  id: 's1', workspace: '/w', model: 'm', status: 'running', turnId: 't1', turnStartedAt: now, permissionMode: 'default', createdAt: now, updatedAt: now, messages: 1, lastSeq: 1,
  history: [{ kind: 'user', text: 'write a long answer' }],
}

/** The Studio; stops is the path of each Stop the view sent. */
function studio(listsTheSession: boolean) {
  const stops: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://studio.example'), init)
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    const path = new URL(req.url, 'http://studio.example').pathname
    if (path.endsWith('/stop') && req.method === 'POST') {
      stops.push(decodeURIComponent(path))
      return json({ id: 's1', status: 'idle' })
    }
    switch (path) {
      case '/api/code/sessions': return json({ machines: [machine], sessions: listsTheSession ? [listed] : [] })
      case '/api/chat/pwcode/here': return json({ available: true, daemonId: 'd1', hostname: 'box.example', chats: [] })
      case '/api/code/machines/studio/sessions/s1': return json(detail)
      case '/api/code/machines/studio/sessions/s1/transcript': return json({ tail: detail, older: [] })
      case '/api/chat/conversations/c1': return json({ id: 'c1', title: 't', pwcode: { session: 's1' }, messages: [] })
      default: return json({})
    }
  }))
  return stops
}

beforeEach(() => { localStorage.clear(); forgetChat('c1') })
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const navigation = { push: () => {}, replace: () => {} } as never
const view = () => render(
  <SWRConfig value={{ provider: () => new Map() }}>
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={navigation}>
      <PWCodeSession conversationId="c1" machine="studio" sessionId="s1" username="alex" />
    </ChatProvider>
  </SWRConfig>,
)

// Stop in a piko chat on the person's own endpoint went to
// /api/code/machines/{machine}/sessions/s1/stop: the session was not in the
// list, and its transcript carried no machine. The Studio said "That piko
// session is not on this machine." and the reply ran on to its end.
describe("Stop in a piko chat names the session's machine", () => {
  for (const [how, listsTheSession] of [['listed', true], ['only in its transcript', false]] as const) {
    it(`for a session ${how}`, async () => {
      const stops = studio(listsTheSession)
      view()
      const stop = await screen.findByRole('button', { name: /^stop/i }, { timeout: 5000 })
      fireEvent.click(stop)
      await waitFor(() => expect(stops).toEqual(['/api/code/machines/studio/sessions/s1/stop']))
    }, 15000)
  }

  it('never sends a path with a part left unfilled, and says why in a sentence', async () => {
    const asked = vi.fn(async () => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }))
    vi.stubGlobal('fetch', asked)
    const { error, response } = await pwClient.POST('/api/code/machines/{machine}/sessions/{id}/stop',
      { params: { path: { machine: undefined as unknown as string, id: 's1' } } })
    expect(asked).not.toHaveBeenCalled()
    expect(response.status).toBe(400)
    expect((error as { detail?: string }).detail).toBe(UNFILLED_PATH)
  })
})
