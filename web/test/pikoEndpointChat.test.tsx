import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  clearEndpointStop, endpointGroups, endpointOf, endpointStopOf, EndpointStopNotice, sessionKey, setEndpointStop, useMovePick,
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

describe('a stop on an endpoint', () => {
  it('is read from a stream\'s error and a session route\'s 409', () => {
    expect(endpointStopOf({ message: 'moved', endpoint: { session: 's1', name: 'lab', was: 'a.example', now: 'b.example' } }))
      .toEqual({ kind: 'moved', session: 's1', name: 'lab', was: 'a.example', now: 'b.example', message: 'moved' })
    expect(endpointStopOf({ error: 'gone', endpoint: { name: 'lab' } })).toMatchObject({ kind: 'moved', name: 'lab', now: '' })
    expect(endpointStopOf({ message: 'signed in', endpointDaemon: { signIn: true } })).toEqual({ kind: 'signIn', message: 'signed in' })
    expect(endpointStopOf({ message: 'other' })).toBeUndefined()
  })

  it('names both hosts, and goes on at the new one only when the person says', async () => {
    const calls = serve(() => ({ status: 200, body: { ok: true } }))
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'moved', name: 'lab', was: 'a.example', now: 'b.example', message: '' }))
    const notice = await screen.findByTestId('pwcode-endpoint-moved')
    expect(notice).toHaveTextContent('This chat was sent to a.example')
    expect(notice).toHaveTextContent('b.example: nothing was sent there')
    expect(calls).toEqual([])
    fireEvent.click(screen.getByRole('button', { name: 'Continue on b.example' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-moved')).toBeNull())
    expect(calls).toEqual(['POST /api/chat/pwcode/c1/endpoint/continue'])
  })

  it('met by a session\'s own view shows in its chat, and Not now sends nothing', async () => {
    const calls = serve(() => ({ status: 200, body: {} }))
    render(<EndpointStopNotice conversationId="c1" sessionId="s1" />)
    act(() => setEndpointStop(sessionKey('s1'), { kind: 'moved', name: 'lab', was: 'a.example', now: '', message: '' }))
    expect(await screen.findByTestId('pwcode-endpoint-moved')).toHaveTextContent("piko's list has no endpoint lab")
    expect(screen.queryByRole('button', { name: /Continue/ })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Not now' }))
    await waitFor(() => expect(screen.queryByTestId('pwcode-endpoint-moved')).toBeNull())
    expect(calls).toEqual([])
  })
})

function Picker({ current, pick }: { current: string; pick: (onPick: (m: string) => boolean) => void }) {
  const move = useMovePick('c1', current)
  return <>{move.notice}<button onClick={() => pick(move.onPick)}>pick</button></>
}

describe('a pick that crosses to another model\'s owner', () => {
  it('says what it sends first, and moves the chat only on the person\'s word', async () => {
    const calls = serve((_, b) => (b.confirmed ? { status: 200, body: { moved: true } } : { status: 409, body: { error: SENTENCE, move: { to: 'lab.example.org', sentence: SENTENCE } } }))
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
      'POST /api/chat/pwcode/c1/move {"model":"inference-server/lab/coder","confirmed":true}',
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

  it('on the same endpoint is the session\'s own, and asks nothing', () => {
    const calls = serve(() => ({ status: 500, body: {} }))
    let taken: boolean | undefined
    render(<Picker current="inference-server/lab/coder" pick={p => { taken = p('inference-server/lab/fast') }} />)
    fireEvent.click(screen.getByRole('button', { name: 'pick' }))
    expect(taken).toBe(false)
    expect(calls).toEqual([])
  })
})
