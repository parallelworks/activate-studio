import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatHeader } from '../src/components/ChatHeader'
import { forgetEngines } from '../src/chatEngine'
import { endpointDaemonFor, type EndpointModel } from '../src/pwcode/endpoints'
import type { PikoOffer } from '../src/pwcode/pikoOffer'

vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c9' }, conversations: [], isStreaming: false, loadConversation: vi.fn(async () => {}) }),
  useConversationActions: () => ({ menuItems: () => [], overlays: null }),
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
describe('the way to piko on the web, in the chat\'s menu', () => {
  const scope: Parameters<typeof ChatHeader>[0]['scope'] = { labels: new Set(), libraries: [], value: 'all', onChange: () => {}, none: false, vocab: [], onLabel: () => {}, onClearLabels: () => {} }
  const menu = async (id: string) => {
    render(<ChatHeader conversationId={id} session={null} username="alex" persona={null} personas={[]} onPersona={() => {}} scope={scope} />)
    await screen.findByRole('button', { name: 'piko' })
    fireEvent.click(screen.getByRole('button', { name: 'More for this chat' }))
    return screen.findAllByRole('menuitem')
  }
  it('stays for a chat in the account\'s piko on the person\'s entry', async () => {
    serve({ pwcode: { session: 's1', url: 'https://platform.example/code?session=s1', model: 'inference-server/mine/tiny' } })
    await menu('c1')
    expect(await screen.findByRole('menuitem', { name: /Open in piko on the web/ })).toHaveAttribute('href', 'https://platform.example/code?session=s1')
  })

  it('is not there for a chat in the Studio\'s piko for endpoints', async () => {
    serve({ pwcode: { session: 's1', url: 'https://platform.example/code?session=s1', model: 'inference-server/mine/tiny', endpoint: 'mine' } })
    expect((await menu('c2')).map(i => i.textContent)).toContainEqual(expect.stringContaining('Persona'))
    await new Promise(r => setTimeout(r, 50))
    expect(screen.queryByRole('menuitem', { name: /Open in piko on the web/ })).toBeNull()
  })
})
