import { act, fireEvent, render } from '@testing-library/react'
import { useRef, useState } from 'react'
import { afterEach, describe, expect, it } from 'vitest'
import { CarryOnLeave, forgetCarry, useCarriedComposer } from '../src/pwcode/session/carryComposer'

// A new chat becomes a piko chat: the Studio's thread, whose box has the
// keyboard, goes, and the session's view takes its place.

/** The session view's box, controlled as the composer's is. */
function SessionBox({ id }: { id: string }) {
  const pane = useRef<HTMLDivElement>(null)
  const [text, setText] = useState('')
  useCarriedComposer(id, pane)
  return <div ref={pane}><textarea aria-label="Message to this session" value={text} onChange={e => setText(e.target.value)} /></div>
}

/** The Studio's thread for the chat, then the session's view in its place. */
function Chat({ open, piko, id = 'c1' }: { open: string; piko: boolean; id?: string }) {
  return (
    <div className="chat-canvas">
      {piko ? <SessionBox id={id} /> : <>
        <textarea aria-label="Ask anything" defaultValue="" />
        <CarryOnLeave key={id} conversationId={id} open={() => open} />
      </>}
    </div>
  )
}

const studioBox = () => document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Ask anything"]')!
const sessionBox = () => document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Message to this session"]')!
const type = (s: string) => { for (const key of s) fireEvent.keyDown(document.activeElement ?? document.body, { key }) }

afterEach(() => { forgetCarry(); document.body.innerHTML = '' })

describe('a new chat that becomes a piko chat', () => {
  it("gives the session's box the keyboard and what was typed meanwhile", async () => {
    const r = render(<Chat open="c1" piko={false} />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'hal' } })
    // The session is linked: its view takes the thread's place...
    r.rerender(<div className="chat-canvas" />)
    expect(document.activeElement).toBe(document.body)
    // ...and what is typed before its box is drawn reaches the page alone.
    type('ie th')
    await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('halie th')
    expect(document.activeElement).toBe(sessionBox())
  })

  it('carries from the start screen to the chat it became, straight to its session view', async () => {
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'h' } })
    // The first message made the chat, and its session was linked at once.
    open = 'c9'
    r.rerender(<div className="chat-canvas" />)
    type('alie')
    await act(async () => { r.rerender(<Chat open="c9" piko id="c9" />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('halie')
    expect(document.activeElement).toBe(sessionBox())
  })

  it("brings what was typed after Send once and in order, where the thread's box has it already", async () => {
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    // Typed after Send, in the start screen's box.
    fireEvent.change(studioBox(), { target: { value: 's' } })
    open = 'c7'
    // The chat's thread: the composer brings the start screen's text into
    // its box (ui's ChatInput does), and the person types on there.
    r.rerender(<Chat open="c7" piko={false} id="c7" />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'seco' } })
    // Its session is linked: the session's view takes the thread's place.
    r.rerender(<div className="chat-canvas" />)
    type('nd')
    await act(async () => { r.rerender(<Chat open="c7" piko id="c7" />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('second')
    expect(document.activeElement).toBe(sessionBox())
  })

  it('leaves the keyboard where the person put it meanwhile, and keeps the text', async () => {
    const r = render(<><input aria-label="Search conversations" /><Chat open="c1" piko={false} /></>)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'two' } })
    r.rerender(<><input aria-label="Search conversations" /><div className="chat-canvas" /></>)
    const search = document.querySelector<HTMLInputElement>('input')!
    search.focus()
    type('pump')
    await act(async () => { r.rerender(<><input aria-label="Search conversations" /><Chat open="c1" piko /></>); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('two')
    expect(document.activeElement).toBe(document.querySelector('input'))
  })

  it('carries nothing when another chat is opened', async () => {
    const r = render(<Chat open="c1" piko={false} />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'not for c2' } })
    r.rerender(<Chat open="c2" piko={false} id="c2" />)
    await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('')
  })
})
