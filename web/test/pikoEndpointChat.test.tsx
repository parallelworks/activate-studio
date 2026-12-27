import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PIKO_OFFER_EVENT } from '../src/pwcode/pikoOffer'
import { REFUSED, REFUSED_OLDER } from '../src/pwcode/turnFailure'
import {
  type EndpointModel, clearEndpointStop, forgetEndpointModels, useEndpointModels, endpointGroups, endpointOf, endpointStopOf, EndpointStopNotice, sessionKey, setEndpointStop, useMovePick,
} from '../src/pwcode/endpoints'

afterEach(() => { vi.unstubAllGlobals(); clearEndpointStop('c1'); clearEndpointStop(sessionKey('s1')) })

const SENTENCE = 'This sends the chat so far to lab.example.org.'

function serve(answer: (url: string, body: Record<string, unknown>) => { status: number; body: unknown }) {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`)
    const a = answer(url, init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : {})
    return new Response(JSON.stringify(a.body), { status: a.status, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

describe('the models of piko\'s list', () => {
  it('are known by their endpoint, and grouped by its host', () => {
    expect(endpointOf('inference-server/lab/coder')).toBe('lab')
    expect(endpointOf('inference-server/lab/org/model-7b')).toBe('lab')
    expect(endpointOf('inference-server/lab')).toBe('')
    expect(endpointOf('gpt-oss-120b')).toBe('')
    expect(endpointOf(null)).toBe('')
    const groups = endpointGroups([
      { id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org' },
      { id: 'inference-server/lab/fast', model: 'fast', endpoint: 'lab', host: 'lab.example.org' },
      { id: 'inference-server/home/big', model: 'big', endpoint: 'home', host: 'gpu.home.example' },
    ])
    expect(groups.map(g => [g.label, g.items.map(i => i.label)])).toEqual([['lab.example.org', ['coder', 'fast']], ['gpu.home.example', ['big']]])
  })
})

describe('the picker\'s list of them', () => {
  it('says an endpoint that did not answer in its own group, and hides no other', () => {
    const groups = endpointGroups(
      [{ id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org' }],
      [{ endpoint: 'box', host: 'box.example', error: 'box.example did not list its models: model discovery request failed' }],
    )
    expect(groups.map(g => [g.label, g.description, g.items.map(i => [i.label, !!i.disabled])])).toEqual([
      ['lab.example.org', 'Your endpoint lab', [['coder', false]]],
      ['box.example', 'box.example did not list its models: model discovery request failed', [['No models listed', true]]],
    ])
  })

  it('does not say endpoint twice for an entry called endpoint', () => {
    const groups = endpointGroups([{ id: 'inference-server/endpoint/coder', model: 'coder', endpoint: 'endpoint', host: '127.0.0.2:7790' }])
    expect(groups.map(g => [g.label, g.description])).toEqual([['127.0.0.2:7790', 'Your endpoint']])
  })

  it('is kept a minute: back in front asks nothing, an endpoint handed over asks again', async () => {
    forgetEndpointModels()
    const calls = serve(() => ({ status: 200, body: { models: [{ id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org' }], failed: [] } }))
    function Shown() { const e = useEndpointModels(); return <span data-testid="n">{e.models.length}</span> }
    render(<Shown />)
    await waitFor(() => expect(screen.getByTestId('n')).toHaveTextContent('1'))
    act(() => { document.dispatchEvent(new Event('visibilitychange')) })
    const listed = () => calls.filter(c => c === 'GET /api/piko/models')
    expect(listed()).toEqual(['GET /api/piko/models'])
    act(() => { window.dispatchEvent(new Event(PIKO_OFFER_EVENT)) })
    await waitFor(() => expect(listed()).toHaveLength(2))
  })

  // A key put right in Settings, Accounts, or through the API, reaches piko
  // in the background; the count of the Studio's changes to piko's list
  // moves then, and the list is read again (piko's offer and the chat's
  // listing too, on the same event), with nothing restarted.
  it('is read again when the Studio has changed piko\'s list, and when a key changes in Settings', async () => {
    forgetEndpointModels()
    let changes = 1
    const calls = serve(url => (url === '/api/piko/changes'
      ? { status: 200, body: { changes } }
      : { status: 200, body: { models: changes > 1 ? [{ id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org' }] : [], failed: [] } }))
    const told = vi.fn()
    window.addEventListener(PIKO_OFFER_EVENT, told)
    function Shown() { const e = useEndpointModels(); return <span data-testid="n">{e.models.length}</span> }
    render(<Shown />)
    const listed = () => calls.filter(c => c === 'GET /api/piko/models').length
    await waitFor(() => expect(calls).toContain('GET /api/piko/changes'))
    await waitFor(() => expect(listed()).toBe(1))
    expect(told).not.toHaveBeenCalled()
    changes = 2
    await waitFor(() => expect(screen.getByTestId('n')).toHaveTextContent('1'), { timeout: 9000 })
    expect(told).toHaveBeenCalledTimes(1)
    const before = listed()
    act(() => { window.dispatchEvent(new Event('ade:model-access-changed')) })
    await waitFor(() => expect(listed()).toBe(before + 1))
    window.removeEventListener(PIKO_OFFER_EVENT, told)
  }, 15_000)
})

describe('a stop on an endpoint', () => {
  it('is read from a stream\'s error and a session route\'s 409', () => {
    expect(endpointStopOf({ message: 'moved', endpoint: { session: 's1', name: 'lab', was: 'a.example', now: 'b.example', to: 'https://b.example/v1' } }))
      .toEqual({ kind: 'moved', session: 's1', name: 'lab', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: 'moved' })
    expect(endpointStopOf({ endpoint: { name: 'home', wasName: 'lab', was: 'a.example', now: 'b.example' } })).toMatchObject({ name: 'home', wasName: 'lab' })
    expect(endpointStopOf({ error: 'gone', endpoint: { name: 'lab' } })).toMatchObject({ kind: 'moved', name: 'lab', now: '' })
    expect(endpointStopOf({ message: 'signed in', endpointDaemon: { signIn: true } })).toEqual({ kind: 'signIn', message: 'signed in' })
    expect(endpointStopOf({ message: 'other' })).toBeUndefined()
  })

  it('names both hosts, and goes on at the new one only when the person says', async () => {
    const calls = serve(() => ({ status: 200, body: { ok: true } }))
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'moved', name: 'lab', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: '' }))
    const notice = await screen.findByTestId('pwcode-endpoint-moved')
    expect(notice).toHaveTextContent('This chat was sent to a.example')
    expect(notice).toHaveTextContent('b.example: nothing was sent there')
    expect(calls).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Continue on b.example' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-moved')).toBeNull())
    expect(calls).toEqual(['POST /api/chat/pwcode/c1/endpoint/continue {"to":"https://b.example/v1"}'])
  })

  it('at another address by the time the person goes on, says that one and asks again', async () => {
    let n = 0
    const calls = serve(() => (n++ === 0
      ? { status: 409, body: { error: 'moved again', endpoint: { name: 'lab', was: 'a.example', now: 'c.example', to: 'https://c.example/v1' } } }
      : { status: 200, body: {} }))
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'moved', name: 'lab', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: '' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Continue on b.example' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Continue on c.example' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-moved')).toBeNull())
    expect(calls).toEqual([
      'POST /api/chat/pwcode/c1/endpoint/continue {"to":"https://b.example/v1"}',
      'POST /api/chat/pwcode/c1/endpoint/continue {"to":"https://c.example/v1"}',
    ])
  })

  it('of a session moved to another endpoint names both', async () => {
    serve(() => ({ status: 200, body: {} }))
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'moved', name: 'home', wasName: 'lab', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: '' }))
    expect(await screen.findByTestId('pwcode-endpoint-moved')).toHaveTextContent('This chat was on your endpoint lab (a.example). Its session is on home at b.example now')
  })

  it('met by a session\'s own view shows in its chat, and Not now sends nothing', async () => {
    const calls = serve(() => ({ status: 200, body: {} }))
    render(<EndpointStopNotice conversationId="c1" sessionId="s1" />)
    act(() => setEndpointStop(sessionKey('s1'), { kind: 'moved', name: 'lab', was: 'a.example', now: '', to: '', message: '' }))
    expect(await screen.findByTestId('pwcode-endpoint-moved')).toHaveTextContent("piko's list has no endpoint lab")
    expect(screen.queryByRole('button', { name: /Continue/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Not now' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-moved')).toBeNull())
    expect(calls).toEqual([])
  })

  it('without its key gives it again where the Studio handed it over, and names piko\'s command where the person added it', async () => {
    const calls = serve(() => ({ status: 201, body: {} }))
    const { unmount } = render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'lab', ours: true, message: '' }))
    const nokey = await screen.findByTestId('pwcode-endpoint-nokey')
    // The title says it once: no line under it saying it again.
    expect(nokey).toHaveTextContent('piko has no key for lab')
    expect(nokey).not.toHaveTextContent('on this computer now')
    fireEvent.click(screen.getByRole('button', { name: 'Give it the key again' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-nokey')).toBeNull())
    expect(calls.filter(c => c.startsWith('POST'))).toEqual(['POST /api/piko/endpoints {"use":"studio","name":"lab","check":true}'])
    unmount()
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'mine', ours: false, message: '' }))
    expect(await screen.findByTestId('pwcode-endpoint-nokey')).toHaveTextContent('Run pw piko inference-servers auth mine')
    expect(screen.queryByRole('button', { name: 'Give it the key again' })).toBeNull()
  })
})

describe('a key the endpoint refused', () => {
  it('where piko has the saved key, gives one way out, the line\'s: Settings, Accounts, with no Give it the key again, which hands piko the same refused key', async () => {
    const calls = serve(() => ({ status: 200, body: {} }))
    const retry = vi.fn(async () => true)
    render(<><p>{REFUSED}</p><EndpointStopNotice conversationId="c1" inComposer onRetry={retry} /></>)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'lab', ours: true, refused: true, message: REFUSED, retry: 'Read fan.txt' }))
    const nokey = await screen.findByTestId('pwcode-endpoint-nokey')
    expect(nokey).toHaveTextContent("lab refused piko's key")
    expect(REFUSED).toBe('The endpoint refused the key. Put the right key in Settings, Accounts.')
    expect(document.body).not.toHaveTextContent(/Give it the key again|Settings, piko|does not help/)
    expect(screen.queryByRole('button', { name: 'Give it the key again' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Open Settings, Accounts' }))
    expect(location.hash).toBe('#view=settings:accounts?open=endpoint')
    expect(calls).toEqual([])
    expect(retry).not.toHaveBeenCalled()
    location.hash = ''
  })

  // piko holds an older key than the one saved in Settings, Accounts (a
  // change that did not reach it): giving it again mends it, and the line
  // names that button.
  it('where piko has an older key, gives it again; taken, it says so, asks the model\'s state afresh, and Retry sends the refused message once', async () => {
    const calls = serve(url => (url.startsWith('/api/ai/health') ? { status: 200, body: { status: 'ok', models: 1 } } : { status: 201, body: { endpoints: [] } }))
    const offerRead = vi.fn()
    window.addEventListener(PIKO_OFFER_EVENT, offerRead)
    let took!: (v: boolean) => void
    const retry = vi.fn(() => new Promise<boolean>(r => { took = r }))
    render(<><p>{REFUSED_OLDER}</p><EndpointStopNotice conversationId="c1" inComposer onRetry={retry} /></>)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'lab', ours: true, refused: true, older: true, message: REFUSED_OLDER, retry: 'Read fan.txt' }))
    expect(REFUSED_OLDER).toBe('The endpoint refused the key piko has, an older one than the key saved in Settings, Accounts. Press Give it the key again in the notice on this chat.')
    expect(screen.queryByRole('button', { name: 'Open Settings, Accounts' })).toBeNull()
    fireEvent.click(await screen.findByRole('button', { name: 'Give it the key again' }))
    expect(await screen.findByText('piko has the key for lab again')).toBeInTheDocument()
    expect(calls.filter(c => c.startsWith('POST'))).toEqual(['POST /api/piko/endpoints {"use":"studio","name":"lab","check":true}'])
    expect(screen.queryByRole('button', { name: 'Give it the key again' })).toBeNull()
    await waitFor(() => expect(calls).toContain('GET /api/ai/health?fresh=1'))
    expect(offerRead).toHaveBeenCalled()
    const again = screen.getByRole('button', { name: 'Retry' })
    fireEvent.click(again)
    fireEvent.click(again)
    expect(retry).toHaveBeenCalledTimes(1)
    expect(retry).toHaveBeenCalledWith('Read fan.txt')
    await act(async () => { took(true) })
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-nokey')).toBeNull())
    window.removeEventListener(PIKO_OFFER_EVENT, offerRead)
  })

  it('offers Retry once the key is put right, and none where the chat cannot send', async () => {
    serve(() => ({ status: 200, body: {} }))
    const retry = vi.fn(async () => true)
    const { unmount } = render(<EndpointStopNotice conversationId="c1" inComposer onRetry={retry} />)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'lab', ours: true, refused: true, message: '', retry: 'Read fan.txt' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-nokey')).toBeNull())
    expect(retry).toHaveBeenCalledTimes(1)
    unmount()
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'lab', ours: true, refused: true, message: '', retry: 'Read fan.txt' }))
    await screen.findByTestId('pwcode-endpoint-nokey')
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })
})

/** lab is the entry the Studio made; mine, one the person made. */
const LISTED: EndpointModel[] = [
  { id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org', ours: true },
  { id: 'inference-server/mine/tiny', model: 'tiny', endpoint: 'mine', host: 'mine.example.net' },
]

/** A session's picker: in the Studio's piko for endpoints where its model
 *  is an endpoint's, unless onEndpoint says otherwise. */
function Picker({ current, pick, onEndpoint = !!endpointOf(current) }: { current: string; pick: (onPick: (m: string) => boolean) => void; onEndpoint?: boolean }) {
  const move = useMovePick('c1', current, onEndpoint, LISTED)
  return <>{move.notice}<button onClick={() => pick(move.onPick)}>pick</button></>
}

describe('a pick that crosses to another model\'s owner', () => {
  it('says what it sends first, and moves the chat only on the person\'s word', async () => {
    const calls = serve((_, b) => (b.confirmed ? { status: 200, body: { moved: true } } : { status: 409, body: { error: SENTENCE, move: { to: 'https://lab.example.org/v1', sentence: SENTENCE } } }))
    const moved = vi.fn()
    window.addEventListener('ade:chat-answered', moved)
    let taken: boolean | undefined
    render(<Picker current="gpt-oss-120b" pick={p => { taken = p('inference-server/lab/coder') }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(taken).toBe(true)
    expect(await screen.findByTestId('pwcode-move')).toHaveTextContent(SENTENCE)
    expect(moved).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Move the chat' }))
    await waitFor(() => expect(moved).toHaveBeenCalled())
    expect(screen.queryByTestId('pwcode-move')).toBeNull()
    expect(calls).toEqual([
      'POST /api/chat/pwcode/c1/move {"model":"inference-server/lab/coder","confirmed":false}',
      'POST /api/chat/pwcode/c1/move {"model":"inference-server/lab/coder","confirmed":true,"to":"https://lab.example.org/v1"}',
    ])
    window.removeEventListener('ade:chat-answered', moved)
  })

  it('to a place that changed after the sentence says the new one, and moves nothing', async () => {
    const OTHER = 'This sends the chat so far to lab2.example.org.'
    let n = 0
    const calls = serve(() => (n++ < 2
      ? { status: 409, body: { error: n === 1 ? SENTENCE : OTHER, move: n === 1 ? { to: 'https://lab.example.org/v1', sentence: SENTENCE } : { to: 'https://lab2.example.org/v1', sentence: OTHER } } }
      : { status: 200, body: { moved: true } }))
    const moved = vi.fn()
    window.addEventListener('ade:chat-answered', moved)
    render(<Picker current="gpt-oss-120b" pick={p => { p('inference-server/lab/coder') }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(await screen.findByTestId('pwcode-move')).toHaveTextContent(SENTENCE)
    fireEvent.click(screen.getByRole('button', { name: 'Move the chat' }))
    await waitFor(() => expect(screen.getByTestId('pwcode-move')).toHaveTextContent(OTHER))
    expect(moved).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Move the chat' }))
    await waitFor(() => expect(moved).toHaveBeenCalled())
    expect(calls.slice(1)).toEqual([
      'POST /api/chat/pwcode/c1/move {"model":"inference-server/lab/coder","confirmed":true,"to":"https://lab.example.org/v1"}',
      'POST /api/chat/pwcode/c1/move {"model":"inference-server/lab/coder","confirmed":true,"to":"https://lab2.example.org/v1"}',
    ])
    window.removeEventListener('ade:chat-answered', moved)
  })

  it('back to ACTIVATE says it too, and Cancel moves nothing', async () => {
    const calls = serve(() => ({ status: 409, body: { error: 'This sends the chat so far to activate.example.org.', move: { sentence: 'This sends the chat so far to activate.example.org.' } } }))
    render(<Picker current="inference-server/lab/coder" pick={p => { p('gpt-oss-120b') }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(await screen.findByTestId('pwcode-move')).toHaveTextContent('This sends the chat so far to activate.example.org.')
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByTestId('pwcode-move')).toBeNull()
    expect(calls).toHaveLength(1)
  })

  it('in the account\'s piko, one of the person\'s own entries or of ACTIVATE is the session\'s own, and asks nothing', () => {
    const calls = serve(() => ({ status: 500, body: {} }))
    const taken: boolean[] = []
    const { unmount } = render(<Picker current="gpt-oss-120b" pick={p => { taken.push(p('inference-server/mine/tiny')) }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    unmount()
    render(<Picker current="inference-server/mine/tiny" onEndpoint={false} pick={p => { taken.push(p('gpt-oss-120b')) }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(taken).toEqual([false, false])
    expect(calls).toEqual([])
  })

  it('on the same endpoint is the session\'s own, and asks nothing', () => {
    const calls = serve(() => ({ status: 500, body: {} }))
    let taken: boolean | undefined
    render(<Picker current="inference-server/lab/coder" pick={p => { taken = p('inference-server/lab/fast') }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(taken).toBe(false)
    expect(calls).toEqual([])
  })
})
