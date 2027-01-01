import type { ReactNode } from 'react'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { Popover } from '@parallelworks/ui'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SaveChat, againNote, readersNote, type ChatDest, type ChatSave } from '../src/components/SaveChat'

// jsdom has no PointerEvent, which the radio's click reads.
if (!('PointerEvent' in window)) {
  class PointerEventShim extends MouseEvent {
    pointerType: string
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerType = init.pointerType ?? '' }
  }
  Object.assign(window, { PointerEvent: PointerEventShim })
}

const path = 'chat-sessions/2026-11-30-abcd1234.md'
const OWN: ChatDest = { library: 'u-space', label: 'My library', path, space: true, shared: false, readers: 'Only you can read it there.', replaces: true }
const MAIN: ChatDest = { library: 'kb', label: 'Team library', path, space: false, shared: true, readers: 'Everyone who uses this Studio can read it there.', replaces: false }
const RUNS: ChatDest = { library: 'u-runs', label: 'Runs', path, space: false, shared: false, readers: "It is written as your account there, and that folder's permissions say who else can read it.", replaces: true }

function serve() {
  const calls: { method: string; url: string; body?: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined
    calls.push({ method: init?.method ?? 'GET', url, body })
    const chosen = [OWN, MAIN, RUNS].find(d => d.library === body?.library) ?? OWN
    const reply: ChatSave = { ...chosen, choices: [OWN, MAIN, RUNS] }
    return new Response(JSON.stringify(reply), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

/** In a panel, as the chat's menu opens it. */
const open = (body: ReactNode) => render(<Popover open title="Save this chat to a library" at={document.body}>{body}</Popover>)

afterEach(() => { vi.unstubAllGlobals() })

describe('Save to library, choosing where', () => {
  it('offers My library first and chosen, says who reads each, and saves where the person chooses', async () => {
    const calls = serve()
    open(<SaveChat conversationId="c1" />)
    const group = await screen.findByRole('radiogroup', { name: 'Save to' })
    const radios = within(group).getAllByRole('radio')
    expect(radios.map(r => r.getAttribute('aria-label'))).toEqual(['My library', 'Team library (shared)', 'Runs'])
    expect(radios[0]).toBeChecked()
    expect(within(group).getByText('Only you can read it there.')).toBeInTheDocument()
    expect(within(group).getByText('Everyone who uses this Studio can read it there.')).toBeInTheDocument()
    expect(screen.getByText(/Saves a copy of this chat to My library as/)).toBeInTheDocument()

    fireEvent.click(radios[1])
    expect(await screen.findByText(/Saves a copy of this chat to Team library \(shared\) as/)).toBeInTheDocument()
    expect(screen.getByText(/A copy saved there before stays; only an administrator can replace it/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText(/Saved to Team library \(shared\) as/)).toBeInTheDocument()
    expect(screen.getByText(/Everyone who uses this Studio can read it there/)).toBeInTheDocument()
    expect(calls.at(-1)).toEqual({ method: 'POST', url: '/api/chat/conversations/c1/save', body: { library: 'kb' } })
  })

  it('saves to the default without naming a library when the person keeps it', async () => {
    const calls = serve()
    open(<SaveChat conversationId="c1" />)
    await screen.findByRole('radiogroup', { name: 'Save to' })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText(/Saved to My library as/)).toBeInTheDocument()
    expect(calls.at(-1)?.body).toEqual({ library: 'u-space' })
  })

  it('says what saving again does, and who reads a copy, from what the server says', () => {
    expect(againNote(OWN)).toBe('Saving again replaces the copy.')
    expect(againNote(MAIN)).toBe('A copy saved there before stays; only an administrator can replace it.')
    expect(readersNote(RUNS)).toMatch(/your account there/)
    expect(readersNote({ ...OWN, readers: '' })).toBe('')
  })
})
