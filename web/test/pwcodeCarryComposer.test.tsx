import { act, fireEvent, render } from '@testing-library/react'
import { useRef, useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { CarryOnLeave, chatMade, forgetCarry, useCarriedComposer } from '../src/pwcode/session/carryComposer'

// A new chat becomes a piko chat: the Studio's thread, whose box has the
// keyboard, goes, and the session's view takes its place.

/** The session view's box, controlled as the composer's is; off while the
 *  session is read. */
function SessionBox({ id, off = false }: { id: string; off?: boolean }) {
  const pane = useRef<HTMLDivElement>(null)
  const [text, setText] = useState('')
  useCarriedComposer(id, pane)
  return <div ref={pane}><textarea aria-label="Message to this session" disabled={off} value={text} onChange={e => setText(e.target.value)} /></div>
}

/** What ui's ChatInput stores for a box as it is typed in: "new" for the
 *  start screen's, the chat's id for its thread's. It clears it as the box
 *  sends, before the box is drawn empty. */
const stored = (box: string, text: string) => localStorage.setItem(`aiChatDraft:${box}`, JSON.stringify({ text, savedAt: Date.now() }))
const draft = (box: string) => localStorage.getItem(`aiChatDraft:${box}`)
const keeps = (box: string) => (e: { target: { value: string } }) => stored(box, e.target.value)

/** The Studio's thread for the chat, then the session's view in its place. */
function Chat({ open, piko, id = 'c1' }: { open: string; piko: boolean; id?: string }) {
  return (
    <div className="chat-canvas">
      {piko ? <SessionBox id={id} /> : <>
        <textarea aria-label="Ask anything" defaultValue={JSON.parse(draft(id) ?? '{"text":""}').text} onChange={keeps(id)} />
        <CarryOnLeave key={id} conversationId={id} open={() => open} />
      </>}
    </div>
  )
}

const studioBox = () => document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Ask anything"]')!
const sessionBox = () => document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Message to this session"]')!
const type = (s: string) => { for (const key of s) fireEvent.keyDown(document.activeElement ?? document.body, { key }) }

afterEach(() => { forgetCarry(); document.body.innerHTML = ''; localStorage.clear(); vi.useRealTimers() })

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
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" onChange={keeps('new')} /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'h' } })
    // The first message made the chat, and its session was linked at once.
    open = 'c9'
    chatMade('c9')
    r.rerender(<div className="chat-canvas" />)
    type('alie')
    await act(async () => { r.rerender(<Chat open="c9" piko id="c9" />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('halie')
    expect(document.activeElement).toBe(sessionBox())
  })

  it("brings what was typed after Send once and in order, where the thread's box has it already", async () => {
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" onChange={keeps('new')} /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    // Typed after Send, in the start screen's box.
    fireEvent.change(studioBox(), { target: { value: 's' } })
    open = 'c7'
    chatMade('c7')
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

  it("clears the thread box's stored draft once the text has landed, not before", async () => {
    const r = render(<Chat open="c1" piko={false} />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'ha' } })
    stored('c1', 'ha')
    r.rerender(<div className="chat-canvas" />)
    expect(draft('c1')).not.toBeNull()
    await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('ha')
    // Shown again without piko, the thread opens empty.
    expect(draft('c1')).toBeNull()
  })

  it("clears the start screen's stored draft once the text has landed, so the next New chat opens empty", async () => {
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" onChange={keeps('new')} /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'ha' } })
    stored('new', 'ha')
    open = 'c9'
    chatMade('c9')
    r.rerender(<div className="chat-canvas" />)
    expect(draft('new')).not.toBeNull()
    await act(async () => { r.rerender(<Chat open="c9" piko id="c9" />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('ha')
    expect(draft('new')).toBeNull()
  })

  it('leaves the stored drafts where the carry ran out before the session view came', async () => {
    vi.useFakeTimers()
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="" onChange={keeps('new')} /><CarryOnLeave conversationId={null} open={() => open} /></div>
    const r = render(<Start />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'ha' } })
    stored('new', 'ha')
    open = 'c9'
    chatMade('c9')
    r.rerender(<Chat open="c9" piko={false} id="c9" />)
    fireEvent.change(studioBox(), { target: { value: 'halie' } })
    stored('c9', 'halie')
    r.rerender(<div className="chat-canvas" />)
    act(() => { vi.advanceTimersByTime(10001) })
    r.rerender(<Chat open="c9" piko id="c9" />)
    act(() => { vi.advanceTimersByTime(200) })
    expect(sessionBox().value).toBe('')
    expect(JSON.parse(draft('new')!).text).toBe('ha')
    expect(JSON.parse(draft('c9')!).text).toBe('halie')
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

  it("carries nothing from the start screen into a chat opened from the list: a failed message's words stay there", async () => {
    let open: string | null = null
    const Start = () => <div className="chat-canvas"><textarea aria-label="Ask anything" defaultValue="fail-me alpha" onChange={keeps('new')} /><CarryOnLeave conversationId={null} open={() => open} /></div>
    // ui put a message that failed back in the box it was sent from.
    stored('new', 'fail-me alpha')
    const r = render(<Start />)
    // The person opens a piko chat they had, from the list.
    open = 'c1'
    r.rerender(<div className="chat-canvas" />)
    await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('')
    expect(JSON.parse(draft('new')!).text).toBe('fail-me alpha')
  })

  it('carries nothing when another chat is opened', async () => {
    const r = render(<Chat open="c1" piko={false} />)
    studioBox().focus()
    fireEvent.change(studioBox(), { target: { value: 'not for c2' } })
    r.rerender(<Chat open="c2" piko={false} id="c2" />)
    await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
    expect(sessionBox().value).toBe('')
  })

  // A message sent while the chat's first reply is written waits for it
  // (steered into it, then sent after it). It is the chat's from then on,
  // and never comes back into a box.
  describe('a message sent as the session view takes over', () => {
    /** The thread's box sends as ui's ChatInput does: the stored draft goes
     *  at once, and the box is drawn empty with the next render. */
    const openC1 = () => 'c1'
    let act1: { send: () => void; piko: () => void; open: () => void }
    function Race({ keep = stored }: { keep?: (box: string, text: string) => void }) {
      const [piko, setPiko] = useState(false)
      const [off, setOff] = useState(true)
      const [text, setText] = useState('')
      act1 = {
        send: () => { localStorage.removeItem('aiChatDraft:c1'); setText('') },
        piko: () => setPiko(true),
        open: () => setOff(false),
      }
      return (
        <div className="chat-canvas">
          {piko ? <SessionBox id="c1" off={off} /> : <>
            {/* First, as ChatView draws it, so the box is still there as it goes. */}
            <CarryOnLeave key="c1" conversationId="c1" open={openC1} />
            <textarea aria-label="Ask anything" value={text} onChange={e => { setText(e.target.value); keep('c1', e.target.value) }} />
          </>}
        </div>
      )
    }

    it('is not carried where its Send and the session view come in one render', async () => {
      render(<Race />)
      studioBox().focus()
      fireEvent.change(studioBox(), { target: { value: 'bravo two' } })
      // Send, and the session view coming, drawn together: the thread goes
      // with its box still showing what it sent.
      act(() => { act1.send(); act1.piko() })
      // The session's box is read before it takes text: what is typed
      // meanwhile reaches the page.
      type('charl')
      act(() => { act1.open() })
      await act(async () => { await new Promise(res => setTimeout(res, 80)) })
      expect(sessionBox().value).toBe('charl')
    })

    it('is not carried where the thread showed again and it was sent from there', async () => {
      const r = render(<Chat open="c1" piko={false} />)
      studioBox().focus()
      fireEvent.change(studioBox(), { target: { value: 'bravo two' } })
      // The session view shows, then the thread again, with its box as it was.
      r.rerender(<div className="chat-canvas" />)
      r.rerender(<Chat open="c1" piko={false} />)
      expect(studioBox().value).toBe('bravo two')
      studioBox().focus()
      // Sent from there; the next message is begun.
      localStorage.removeItem('aiChatDraft:c1')
      fireEvent.change(studioBox(), { target: { value: '' } })
      fireEvent.change(studioBox(), { target: { value: 'charl' } })
      r.rerender(<div className="chat-canvas" />)
      await act(async () => { r.rerender(<Chat open="c1" piko />); await new Promise(res => setTimeout(res, 80)) })
      expect(sessionBox().value).toBe('charl')
    })

    it('comes across where it was not sent and ui put it back in the box', async () => {
      render(<Race />)
      studioBox().focus()
      fireEvent.change(studioBox(), { target: { value: 'bravo two' } })
      act(() => { act1.send() })
      expect(studioBox().value).toBe('')
      // Not sent: ui's ChatInput puts the words back, and stores them.
      fireEvent.change(studioBox(), { target: { value: 'bravo two' } })
      act(() => { act1.piko() })
      act(() => { act1.open() })
      await act(async () => { await new Promise(res => setTimeout(res, 80)) })
      expect(sessionBox().value).toBe('bravo two')
    })
  })

  describe('words typed and not sent that ui does not store', () => {
    /** As ui's ChatInput stores a box's text: none over 10,000 characters,
     *  and none where storage refuses it. */
    const uiStores = (box: string, text: string) => {
      try {
        if (!text || text.length > 10000) localStorage.removeItem(`aiChatDraft:${box}`)
        else stored(box, text)
      } catch { /* no storage */ }
    }
    const openC1 = () => 'c1'
    let act1: { piko: () => void; open: () => void }
    function Swap() {
      const [piko, setPiko] = useState(false)
      const [off, setOff] = useState(true)
      const [text, setText] = useState('')
      act1 = { piko: () => setPiko(true), open: () => setOff(false) }
      return (
        <div className="chat-canvas">
          {piko ? <SessionBox id="c1" off={off} /> : <>
            <CarryOnLeave key="c1" conversationId="c1" open={openC1} />
            <textarea aria-label="Ask anything" value={text} onChange={e => { setText(e.target.value); uiStores('c1', e.target.value) }} />
          </>}
        </div>
      )
    }
    async function swap() {
      act(() => { act1.piko() })
      act(() => { act1.open() })
      await act(async () => { await new Promise(res => setTimeout(res, 80)) })
    }

    it('come across where they are over 10,000 characters', async () => {
      render(<Swap />)
      studioBox().focus()
      const long = 'x'.repeat(9999)
      fireEvent.change(studioBox(), { target: { value: long } })
      fireEvent.keyDown(studioBox(), { key: 'y' })
      fireEvent.change(studioBox(), { target: { value: `${long}yz` } })
      expect(draft('c1')).toBeNull()
      await swap()
      expect(sessionBox().value).toBe(`${long}yz`)
    })

    it('come across where storage will not take them', async () => {
      vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('full', 'QuotaExceededError') })
      try {
        render(<Swap />)
        studioBox().focus()
        fireEvent.change(studioBox(), { target: { value: 'bravo two' } })
        fireEvent.keyDown(studioBox(), { key: 'Shift' })
        await swap()
        expect(sessionBox().value).toBe('bravo two')
      } finally { vi.restoreAllMocks() }
    })
  })
})
