import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { forgetEngines } from '../src/chatEngine'
import { endpointDaemonFor, type EndpointModel } from '../src/pwcode/endpoints'
import type { PikoOffer } from '../src/pwcode/pikoOffer'

vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c9' }, isStreaming: false, loadConversation: vi.fn(async () => {}) }),
}))

/** lab is the entry the Studio made; mine, one the person made. */
const LISTED: EndpointModel[] = [
  { id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org', ours: true },
  { id: 'inference-server/mine/tiny', model: 'tiny', endpoint: 'mine', host: 'mine.example.net' },
]
const signedIn: PikoOffer = { state: 'ready', signIn: 'pw' }
const endpointOnly: PikoOffer = { state: 'ready', signIn: 'endpoint' }

// The page says which piko a new chat starts in as the Studio decides it
// (server-go chat, endpointDaemonFor): the Studio's piko for endpoints only
// on an entry the Studio made, or where no sign-in lets the account's piko
// answer.
describe('which piko a new chat on an endpoint starts in', () => {
  it.each([
    ['inference-server/lab/coder', signedIn, true],
    ['inference-server/lab/coder', endpointOnly, true],
    ['inference-server/mine/tiny', signedIn, false],
    ['inference-server/mine/tiny', endpointOnly, true],
    ['inference-server/mine/tiny', { state: 'hidden' } as PikoOffer, false],
    ['inference-server/mine/tiny', null, false],
    ['org:openai/gpt-5', endpointOnly, false],
    ['', endpointOnly, false],
  ])('%s with %j: %s', (model, offer, want) => {
    expect(endpointDaemonFor(model, LISTED, offer)).toBe(want)
  })
})

function serve(conversation: Record<string, unknown>) {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const body = url.startsWith('/api/chat/engine') ? { setting: 'auto', default: 'pwcode', current: 'pwcode', pwcode: true, reason: null }
      : url.startsWith('/api/chat/conversations/') ? conversation
      : url.startsWith('/api/chat/pwcode/') ? { session: 's1', status: 'idle' }
      : url === '/api/config' ? { platform: true }
      : { ok: true }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
}

beforeEach(() => { localStorage.clear(); forgetEngines() })
afterEach(() => { vi.unstubAllGlobals() })

// A chat in the account's piko on the person's own entry links to piko on
// the web as v1.236 did; one in the Studio's piko for endpoints does not,
// as it sends its text nowhere else.
describe('the link to piko on the web', () => {
  it('stays for a chat in the account\'s piko on the person\'s entry', async () => {
    serve({ pwcode: { session: 's1', url: 'https://platform.example/code?session=s1', model: 'inference-server/mine/tiny' } })
    render(<PWCodeEngine conversationId="c1" />)
    fireEvent.click(await screen.findByRole('button', { name: /piko/ }))
    expect(await screen.findByRole('link', { name: /Open this chat in piko on the web/ })).toHaveAttribute('href', 'https://platform.example/code?session=s1')
  })

  it('is not there for a chat in the Studio\'s piko for endpoints', async () => {
    serve({ pwcode: { session: 's1', url: 'https://platform.example/code?session=s1', model: 'inference-server/mine/tiny', endpoint: 'mine' } })
    render(<PWCodeEngine conversationId="c2" />)
    fireEvent.click(await screen.findByRole('button', { name: /piko/ }))
    await screen.findByText(/This chat runs on/)
    expect(screen.queryByRole('link', { name: /Open this chat in piko on the web/ })).toBeNull()
  })
})
