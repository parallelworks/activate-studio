import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { PWCodePlatformNotice } from '../src/pwcode/platform'
import { forgetEngines } from '../src/chatEngine'
import { createStudioAdapter } from '../src/adapter'
import { clearRefused } from '../src/pwcode/refused'

vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c1' }, isStreaming: false, loadConversation: async () => {} }),
}))

const said = 'pw code on this computer runs on other.example; this Studio uses studio.example.'
const off = { setting: 'auto', default: 'studio', current: 'pwcode', answered: true, pwcode: false, reason: said, platform: { site: '', daemon: 'other.example', studio: 'studio.example', elsewhere: false } }
const on = { ...off, default: 'pwcode', pwcode: true, reason: null, platform: null }

/** Serves the Studio: restart answers in turn, the last of them the one
 *  after which pw code can answer. */
function serve(engine: Record<string, unknown>, restarts: Record<string, unknown>[] = []) {
  const sent: unknown[] = []
  let now = engine
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    let body: unknown = { ok: true }
    if (url === '/api/chat/pwcode/restart') {
      sent.push(JSON.parse(String(init?.body)))
      body = restarts.shift()
      if ((body as { restarted?: boolean }).restarted) now = on
    } else if (url.startsWith('/api/chat/engine')) body = now
    else if (url === '/api/config') body = { platform: true }
    else if (url.startsWith('/api/chat/conversations/')) body = {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return sent
}
beforeEach(() => { localStorage.clear(); forgetEngines(); clearRefused() })
afterEach(() => { vi.unstubAllGlobals() })

const page = () => render(<><PWCodePlatformNotice conversationId="c1" /><PWCodeEngine conversationId="c1" /></>)

describe('pw code on another ACTIVATE platform', () => {
  it('greys pw code in the menu and says why in a chat on it', async () => {
    serve(off)
    page()
    const note = await screen.findByTestId('pwcode-platform-notice')
    expect(note).toHaveTextContent(said)
    fireEvent.click(await screen.findByTitle(/What answers this conversation/))
    const row = await screen.findByRole('button', { name: /^pw code.*runs on other\.example/ })
    expect(row).toBeDisabled()
  })

  it('restarts it on this Studio’s platform, and the line goes', async () => {
    const sent = serve(off, [{ restarted: true }])
    page()
    fireEvent.click(await screen.findByRole('button', { name: 'Restart pw code on studio.example' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-platform-notice')).toBeNull())
    expect(sent).toEqual([{ sessions: 0, conversation: 'c1' }])
  })

  it('asks before it ends live sessions, naming how many', async () => {
    const sent = serve(off, [{ restarted: false, sessions: 2 }, { restarted: false, sessions: 2 }, { restarted: true }])
    page()
    const restart = { name: 'Restart pw code on studio.example' }
    fireEvent.click(await screen.findByRole('button', restart))
    expect(await screen.findByText(/pw code has 2 live sessions, which restarting it ends/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    fireEvent.click(await screen.findByRole('button', restart))
    fireEvent.click(await screen.findByRole('button', { name: 'End 2 live sessions and restart' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-platform-notice')).toBeNull())
    expect(sent.map(s => (s as { sessions: number }).sessions)).toEqual([0, 0, 2])
  })

  it('does not offer a restart where pw there is not signed in to this platform', async () => {
    serve({ ...off, platform: { ...off.platform, site: 'pw://me/cluster-a', elsewhere: true } })
    page()
    await screen.findByTestId('pwcode-platform-notice')
    expect(screen.queryByRole('button', { name: /Restart pw code/ })).toBeNull()
  })

  it('says nothing in a chat the Studio answers', async () => {
    serve({ ...off, current: 'studio' })
    page()
    await screen.findByTitle(/What answers this conversation/)
    expect(screen.queryByTestId('pwcode-platform-notice')).toBeNull()
  })

  it('offers the restart after a message was refused, for the machine the message was for', async () => {
    const unsaid = 'pw code on cluster-a does not say which ACTIVATE platform it runs on; this Studio uses studio.example.'
    const refusal = (more: object) => ({ message: unsaid, kind: 'pwcode', platform: { site: 'pw://me/cluster-a', daemon: null, studio: 'studio.example', elsewhere: false, ...more } })
    const ask = (event: string, data: object) => {
      vi.stubGlobal('fetch', vi.fn(async () => new Response(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`, { status: 200 })))
      return createStudioAdapter().streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hi' }], conversationId: 'c1' } as never, { onContent: () => {} } as never)
    }
    await expect(ask('error', refusal({ machine: 'm2' }))).rejects.toThrow(`${unsaid} Restart pw code below, then try again.`)
    // The menu no longer hears of it, and the chat has no session yet.
    const sent = serve({ ...on, current: '' }, [{ restarted: false, sessions: 1 }, { restarted: true }])
    page()
    expect(await screen.findByTestId('pwcode-platform-notice')).toHaveTextContent('pw code may be on another ACTIVATE platform')
    fireEvent.click(screen.getByRole('button', { name: 'Restart pw code on studio.example' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End 1 live session and restart' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-platform-notice')).toBeNull())
    expect(sent).toEqual([{ sessions: 0, conversation: 'c1', machine: 'm2' }, { sessions: 1, conversation: 'c1', machine: 'm2' }])
    // One no restart helps says only what is wrong.
    await expect(ask('error', refusal({ elsewhere: true }))).rejects.toThrow(new RegExp(`${unsaid}$`))
    // It goes once pw code answers.
    await ask('done', { finishReason: 'stop' })
    await waitFor(() => expect(screen.queryByTestId('pwcode-platform-notice')).toBeNull())
  })
})
