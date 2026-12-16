import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { PWCodeToolsNote } from '../src/pwcode/ToolsNote'
import { pwClient } from '../src/pwcode/api'

afterEach(() => { vi.unstubAllGlobals(); localStorage.clear() })

// Another pw code has the chat's session open on a host the Studio cannot
// move the chat to (server-go chat/pwcodehost.go).
describe('a session another pw code has open', () => {
  it('says where, and what to run there to see it and close it', () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')))
    render(<PWCodeToolsNote conversationId="c1" link={{ session: 's1', relay: true, hasTools: true, machine: 'm2', machineName: 'my-cluster', heldOn: 'login-9.example.org' }} />)
    const note = screen.getByTestId('pwcode-held-line')
    expect(note).toHaveTextContent('This session is open in another pw code on login-9.example.org')
    expect(note).toHaveTextContent('ps -o pid,etime,args -p <pid>')
    expect(note).toHaveTextContent('pw code daemon status')
    expect(note).toHaveTextContent('pw code daemon stop')
    expect(note).toHaveTextContent('The Studio does not stop it for you.')
  })

  it('says nothing of it when no other pw code has it', () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}')))
    render(<PWCodeToolsNote conversationId="c1" link={{ session: 's1', relay: true, hasTools: true, machineName: 'my-cluster' }} />)
    expect(screen.queryByTestId('pwcode-held-line')).toBeNull()
  })

  // The view's read moved the chat to the pw code that has the session:
  // the chat reads its link again, so the view follows it there.
  it('has the chat read its link again when the Studio moved it', async () => {
    const seen: unknown[] = []
    const on = (e: Event) => seen.push((e as CustomEvent).detail)
    window.addEventListener('ade-pwcode-session', on)
    const moved = async () => new Response('{"id":"s1","status":"idle"}', { headers: { 'Content-Type': 'application/json', 'X-Studio-Chat-Moved': 'c1' } })
    const still = async () => new Response('{"id":"s1","status":"idle"}', { headers: { 'Content-Type': 'application/json' } })
    const path = '/api/code/machines/{machine}/sessions/{id}' as never
    await pwClient.GET(path, { params: { path: { machine: 'm2', id: 's1' } }, fetch: still } as never)
    expect(seen).toEqual([])
    await pwClient.GET(path, { params: { path: { machine: 'm2', id: 's1' } }, fetch: moved } as never)
    window.removeEventListener('ade-pwcode-session', on)
    expect(seen).toEqual([{ conversationId: 'c1', session: 's1' }])
  })
})
