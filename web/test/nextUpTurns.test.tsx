import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useRef, useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type Msg = { id: string; role: string; content: string }
const chat = vi.hoisted(() => ({ now: { currentConversation: null as { id: string; messages: Msg[] } | null, isStreaming: false } }))
vi.mock('@parallelworks/ui/ai', () => ({ useChat: () => chat.now }))

import { NextUp } from '../src/components/NextUp'
import { announceSent } from '../src/pwcode/sessionSent'

const u = (n: number): Msg => ({ id: `u${n}`, role: 'user', content: `question ${n}` })
const a = (n: number): Msg => ({ id: `a${n}`, role: 'assistant', content: `answer ${n}` })
const turn = (id: string, n: number) => ({ id, messages: Array.from({ length: n }, (_, i) => [u(i + 1), a(i + 1)]).flat() })

/** The chat as the package draws it: a controlled box, which it empties
 *  itself as a message is sent, and draws anew for another chat. */
let redraw: (box?: string) => void
function Host() {
  const ref = useRef<HTMLDivElement | null>(null)
  const [text, setText] = useState('')
  const [box, setBox] = useState('one')
  const [, again] = useState(0)
  redraw = b => { if (b) setBox(b); again(n => n + 1) }
  return (
    <div ref={ref}>
      <div className="chat-composer-dock">
        <textarea key={box} placeholder={chat.now.isStreaming ? 'Queue a message' : 'Reply'} value={text} onChange={e => setText(e.target.value)} />
        <button onClick={() => { setText(''); chat.now = { currentConversation: { id: 'c1', messages: [u(1), a(1), u(2)] }, isStreaming: true } }}>Send</button>
      </div>
      <NextUp canvas={ref} />
    </div>
  )
}

const chips = () => screen.queryAllByTitle(/^Because/).map(e => e.textContent)
const says = () => screen.getByRole('textbox').getAttribute('placeholder')
let answers: Record<string, string[]>
beforeEach(() => {
  answers = {}
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (url: RequestInfo | URL) => {
    const id = decodeURIComponent(String(url).split('conversation=')[1]!)
    const messages = chat.now.currentConversation!.messages
    const texts = answers[id] ?? [`after ${id} ${messages.at(-1)!.id}`, `more after ${messages.at(-1)!.id}`]
    return { json: async () => ({ suggestions: texts.map(text => ({ text, why: 'a reply came' })) }) } as Response
  })
})
afterEach(() => { vi.restoreAllMocks() })

describe('suggested next messages', () => {
  it('come after each turn, not the first alone', async () => {
    chat.now = { currentConversation: turn('c1', 1), isStreaming: false }
    render(<Host />)
    await waitFor(() => expect(chips()).toEqual(['after c1 a1', 'more after a1']))
    // The box is given its words by an effect, after the chips are drawn.
    await waitFor(() => expect(says()).toBe('after c1 a1  (Tab)'))
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'question 2' } })
    expect(chips()).toEqual([])
    await act(async () => { fireEvent.click(screen.getByText('Send')) })
    // While the reply is written, the last one's are not offered.
    expect(chips()).toEqual([])
    expect(says()).toBe('Queue a message')
    await act(async () => { chat.now = { currentConversation: turn('c1', 2), isStreaming: false }; redraw() })
    await waitFor(() => expect(chips()).toEqual(['after c1 a2', 'more after a2']))
    await waitFor(() => expect(says()).toBe('after c1 a2  (Tab)'))
    // The box gets its own words back.
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'n' } })
    expect(says()).toBe('Reply')
  })

  it('are in the box of a chat opened from the list while others show', async () => {
    chat.now = { currentConversation: turn('c1', 1), isStreaming: false }
    answers = { c1: ['Save that as a short note'], c2: ['Save that as a short note'] }
    render(<Host />)
    await waitFor(() => expect(says()).toBe('Save that as a short note  (Tab)'))
    // The new box is drawn with this chat's own suggestions the same.
    await act(async () => { redraw('two') })
    await waitFor(() => expect(says()).toBe('Save that as a short note  (Tab)'))
    await act(async () => { chat.now = { currentConversation: turn('c2', 1), isStreaming: false }; redraw('three') })
    await waitFor(() => expect(says()).toBe('Save that as a short note  (Tab)'))
  })

  it('of a turn before go as a piko session is sent another, which the provider does not see', async () => {
    chat.now = { currentConversation: turn('c1', 1), isStreaming: false }
    render(<Host />)
    await waitFor(() => expect(chips()).toHaveLength(2))
    await act(async () => { announceSent('c2') })
    expect(chips()).toHaveLength(2)
    await act(async () => { announceSent('c1') })
    expect(chips()).toEqual([])
    expect(says()).toBe('Reply')
  })

  it('are in the box on screen, not that of a piko chat kept hidden before it', async () => {
    chat.now = { currentConversation: turn('c1', 1), isStreaming: false }
    const kept = (hidden: boolean) => hidden ? { display: 'none' } : undefined
    let swap: (n: number) => void = () => {}
    function Kept() {
      const ref = useRef<HTMLDivElement | null>(null)
      const [on, setOn] = useState(1)
      swap = setOn
      return <div ref={ref}>{[0, 1].map(n => <div key={n} style={kept(n !== on)}><textarea aria-label={`box ${n}`} placeholder="Reply to piko" /></div>)}<NextUp canvas={ref} /></div>
    }
    render(<Kept />)
    const at = (n: number) => screen.getByLabelText(`box ${n}`).getAttribute('placeholder')
    await waitFor(() => expect(at(1)).toBe('after c1 a1  (Tab)'))
    expect(at(0)).toBe('Reply to piko')
    chat.now = { currentConversation: turn('c2', 1), isStreaming: false }
    await act(async () => { swap(0) })
    await waitFor(() => expect(at(0)).toBe('after c2 a1  (Tab)'))
    expect(at(1)).toBe('Reply to piko')
  })

  it('are not those of the chat that was open before', async () => {
    const late: Record<string, (v: Response) => void> = {}
    vi.mocked(globalThis.fetch).mockImplementation(url => new Promise(r => { late[String(url).split('=')[1]!] = r }))
    const give = (id: string) => late[id]!({ json: async () => ({ suggestions: [{ text: `for ${id}`, why: 'a reply came' }] }) } as Response)
    chat.now = { currentConversation: turn('c1', 1), isStreaming: false }
    render(<Host />)
    await act(async () => { chat.now = { currentConversation: turn('c2', 1), isStreaming: false }; redraw() })
    await act(async () => { give('c2') })
    await act(async () => { give('c1') })
    expect(chips()).toEqual(['for c2'])
  })
})
