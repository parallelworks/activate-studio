import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import type { ChatMessage } from '@parallelworks/ui/ai'
import { clearEndpointStop, EndpointStopNotice } from '../src/pwcode/endpoints'
import { useKeyStopTold } from '../src/pwcode/turnFailure'

// The key's way out over the composer is told for a reply that failed while
// the chat was open, never for one already there when it opened: a chat
// whose last reply failed on its key says nothing when opened again, after
// the key was given again or Not now was pressed.

const UNREAD = 'stream error: could not read the inference server credential file on this host'
const owner = { name: 'llm', ours: true }
const asked: ChatMessage = { id: 'u1', role: 'user', content: 'Hello' }
const failed = (id: string): ChatMessage => ({ id, role: 'assistant', content: '', parts: [{ kind: 'error', text: UNREAD }] })
// The notice's title, which says it once.
const NO_KEY = '^piko has no key for llm$'

function Chat({ messages, loaded }: { messages: ChatMessage[]; loaded: boolean }) {
  useKeyStopTold('c1', loaded, messages, owner)
  return <EndpointStopNotice conversationId="c1" />
}

afterEach(() => { cleanup(); clearEndpointStop('c1') })

const REFUSED_TEXT = 'stream error: 127.0.0.1:7790 rejected its credential (HTTP 401)'
const refused = (id: string): ChatMessage => ({ id, role: 'assistant', content: '', parts: [{ kind: 'error', text: REFUSED_TEXT }] })
const answered = (id: string): ChatMessage => ({ id, role: 'assistant', content: 'fan.txt says: hello' })

function Session({ messages }: { messages: ChatMessage[] }) {
  useKeyStopTold('c1', true, messages, owner)
  return <EndpointStopNotice conversationId="c1" inComposer onRetry={async () => true} />
}

describe("the key's way out over the composer", () => {
  it("names the refused message for Retry, and goes when a later reply is answered", () => {
    const { rerender } = render(<Session messages={[asked]} />)
    rerender(<Session messages={[asked, refused('a1')]} />)
    expect(screen.getByText("llm refused piko's key")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    // The message sent again (from the box, say) and answered: the key works.
    rerender(<Session messages={[asked, refused('a1'), { ...asked, id: 'u2' }]} />)
    expect(screen.getByText("llm refused piko's key")).toBeInTheDocument()
    rerender(<Session messages={[asked, refused('a1'), { ...asked, id: 'u2' }, answered('a2')]} />)
    expect(screen.queryByText("llm refused piko's key")).toBeNull()
  })

  it('is told for a reply that fails while the chat is open, once', () => {
    const { rerender } = render(<Chat messages={[]} loaded={false} />)
    rerender(<Chat messages={[asked]} loaded />)
    expect(screen.queryByText(new RegExp(NO_KEY))).toBeNull()
    rerender(<Chat messages={[asked, failed('a1')]} loaded />)
    expect(screen.getByText(new RegExp(NO_KEY))).toBeInTheDocument()
    // Not now (or the key given again) takes it away, and the same reply
    // does not tell it again.
    act(() => clearEndpointStop('c1'))
    rerender(<Chat messages={[asked, failed('a1')]} loaded />)
    expect(screen.queryByText(new RegExp(NO_KEY))).toBeNull()
  })

  it('is not told again for that reply once the key was given again, the chat left and opened again', () => {
    const first = render(<Chat messages={[]} loaded={false} />)
    first.rerender(<Chat messages={[asked, failed('a1')]} loaded={false} />)
    first.rerender(<Chat messages={[asked]} loaded />)
    first.rerender(<Chat messages={[asked, failed('a1')]} loaded />)
    expect(screen.getByText(new RegExp(NO_KEY))).toBeInTheDocument()
    act(() => clearEndpointStop('c1')) // the key given again
    first.unmount() // the chat left
    const again = render(<Chat messages={[]} loaded={false} />)
    again.rerender(<Chat messages={[asked, failed('a1')]} loaded />)
    expect(screen.queryByText(new RegExp(NO_KEY))).toBeNull()
    // A reply that fails after that, in front of the person, is told.
    again.rerender(<Chat messages={[asked, failed('a1'), { ...asked, id: 'u2' }, failed('a2')]} loaded />)
    expect(screen.getByText(new RegExp(NO_KEY))).toBeInTheDocument()
  })
})
