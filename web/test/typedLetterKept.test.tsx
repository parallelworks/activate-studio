import { act, cleanup, fireEvent, render } from '@testing-library/react'
import { flushSync } from 'react-dom'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ChatInput, ChatProvider, useChat, type ChatAdapter } from '@parallelworks/ui/ai'

vi.hoisted(() => {
  globalThis.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} })) as never
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as never
})

const adapter = {
  conversations: { list: async () => [], get: async () => null, create: async () => ({ id: 'n1', title: 'x' }), rename: async () => {}, remove: async () => {} },
  models: { list: async () => ({ models: [{ id: 'm', name: 'm' }], unreachableSessions: [], providerIssues: [] }) },
} as unknown as ChatAdapter

let redraw: (conversation?: string) => void = () => {}
const sent: string[] = []

/** The composer under a page that can draw it anew: as the chat is made,
 * read again or a reply ends. */
function Page() {
  const [state, setState] = useState({ n: 0, conversation: 'c1' })
  redraw = conversation => setState(s => ({ n: s.n + 1, conversation: conversation ?? s.conversation }))
  return (
    <ChatInput conversationId={state.conversation} requireModel={false} placeholder="Ask" hint={<span>{state.n}</span>}
      onSend={(text: string) => { sent.push(text) }} />
  )
}

function show() {
  render(<ChatProvider adapter={adapter} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}><Page /></ChatProvider>)
  return document.querySelector('textarea')!
}

const setDom = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!

/** A letter typed as the browser types it: the box takes it, then its
 * input event. during runs in that event before React's listeners, as a
 * render that was waiting is drawn there. */
function typeLetter(box: HTMLTextAreaElement, letter: string, during?: () => void) {
  const was = box.value
  setDom.call(box, was + letter)
  const flush = () => { document.removeEventListener('input', flush, true); if (during) flushSync(during) }
  document.addEventListener('input', flush, true)
  box.dispatchEvent(new InputEvent('input', { bubbles: true, data: letter, inputType: 'insertText' }))
}

afterEach(() => { cleanup(); localStorage.clear(); sent.length = 0 })

describe('a letter typed as the composer is drawn anew', () => {
  it('stays in the box and is sent', async () => {
    const box = show()
    box.focus()
    act(() => typeLetter(box, 'm'))
    act(() => typeLetter(box, 's', () => redraw()))
    act(() => typeLetter(box, 'g', () => redraw()))
    expect(box.value).toBe('msg')
    await act(async () => { fireEvent.keyDown(box, { key: 'Enter' }) })
    expect(sent).toEqual(['msg'])
    expect(box.value).toBe('')
  })

  it('gives way to a draft the page puts in the box in that moment', () => {
    localStorage.setItem('aiChatDraft:c2', 'the other chat’s draft')
    const box = show()
    box.focus()
    act(() => typeLetter(box, 'm'))
    act(() => typeLetter(box, 's', () => redraw('c2')))
    expect(box.value).toBe('the other chat’s draft')
  })

  it('is taken once, by its own input event, when nothing is drawn', () => {
    const box = show()
    box.focus()
    for (const l of 'hello') act(() => typeLetter(box, l))
    expect(box.value).toBe('hello')
    act(() => { fireEvent.input(box, { target: { value: 'hello there' } }) })
    expect(box.value).toBe('hello there')
  })
})

describe('text typed as the start screen becomes the chat', () => {
  it('goes to the chat’s box', async () => {
    let made: (c: { id: string; title: string }) => void = () => {}
    let creates = 0
    const making = {
      ...adapter,
      conversations: { ...(adapter as unknown as { conversations: object }).conversations, create: () => { creates++; return new Promise(r => { made = r }) } },
      streamCompletion: () => new Promise(() => {}),
    } as unknown as ChatAdapter
    function Screen() {
      const chat = useChat()
      const id = chat.currentConversation?.id
      return id
        ? <ChatInput key={id} conversationId={id} requireModel={false} placeholder="Ask" onSend={(t: string) => { void chat.sendMessage(t) }} />
        : <ChatInput key="new" requireModel={false} placeholder="Ask" onSend={(t: string) => { void chat.sendMessage(t) }} />
    }
    render(<ChatProvider adapter={making} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}><Screen /></ChatProvider>)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    const start = document.querySelector('textarea')!
    start.focus()
    for (const l of 'first') act(() => typeLetter(start, l))
    await act(async () => { fireEvent.keyDown(start, { key: 'Enter' }) })
    for (const l of 'ch') act(() => typeLetter(start, l))
    await act(async () => { made({ id: 'n1', title: 'first' }); await new Promise(r => setTimeout(r, 50)) })
    const box = document.querySelector('textarea')!
    expect(creates).toBe(1)
    expect(box).not.toBe(start)
    expect(box.value).toBe('ch')
    expect(localStorage.getItem('aiChatDraft:new')).toBeNull()
  })

  it('brings only what an input method committed, when the start screen goes in the middle of a composition', async () => {
    let made: (c: { id: string; title: string }) => void = () => {}
    const making = {
      ...adapter,
      conversations: { ...(adapter as unknown as { conversations: object }).conversations, create: () => new Promise(r => { made = r }) },
      streamCompletion: () => new Promise(() => {}),
    } as unknown as ChatAdapter
    function Screen() {
      const chat = useChat()
      const id = chat.currentConversation?.id
      return id
        ? <ChatInput key={id} conversationId={id} requireModel={false} placeholder="Ask" onSend={(t: string) => { void chat.sendMessage(t) }} />
        : <ChatInput key="new" requireModel={false} placeholder="Ask" onSend={(t: string) => { void chat.sendMessage(t) }} />
    }
    render(<ChatProvider adapter={making} currentUser={{ id: 'alex', username: 'alex' } as never} navigation={{ toConversation() {}, toNewChat() {} } as never}><Screen /></ChatProvider>)
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    const start = document.querySelector('textarea')!
    start.focus()
    for (const l of 'first') act(() => typeLetter(start, l))
    await act(async () => { fireEvent.keyDown(start, { key: 'Enter' }) })
    for (const l of 'caf') act(() => typeLetter(start, l))
    start.dispatchEvent(new CompositionEvent('compositionstart', { data: '' }))
    act(() => typeLetter(start, 'e'))
    await act(async () => { made({ id: 'n1', title: 'first' }); await new Promise(r => setTimeout(r, 50)) })
    expect(document.querySelector('textarea')!.value).toBe('caf')
  })
})
