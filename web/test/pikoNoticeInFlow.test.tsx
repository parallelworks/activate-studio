import { readFileSync } from 'node:fs'
import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeAll, describe, expect, it } from 'vitest'
import { clearEndpointStop, EndpointStopNotice, saidByStop, sessionKey, setEndpointStop, useMovePick } from '../src/pwcode/endpoints'

// The Studio's own rules, as styles.css declares them: each selector with
// the position it gives (jsdom computes no position from them).
const placed: { selector: string; position: string }[] = []
beforeAll(() => {
  const css = readFileSync('src/styles.css', 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
  for (const [, selectors, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const position = /(?:^|;)\s*position\s*:\s*([a-z]+)/.exec(body)?.[1]
    if (position) for (const selector of selectors.split(',')) placed.push({ selector: selector.trim(), position })
  }
})
afterEach(() => { clearEndpointStop('c1'); clearEndpointStop(sessionKey('s1')) })

/** Stands in the composer's flow: neither the floating banner's class nor
 *  a position that takes it out of the flow. */
function outOfFlow(el: HTMLElement): string[] {
  return placed.filter(r => (r.position === 'absolute' || r.position === 'fixed') && matches(el, r.selector)).map(r => r.selector)
}
function matches(el: HTMLElement, selector: string): boolean {
  try { return el.matches(selector) } catch { return false }
}
function inFlow(el: HTMLElement) {
  expect(el.classList.contains('cred-banner')).toBe(false)
  expect(outOfFlow(el)).toEqual([])
}

function Composer({ children }: { children: React.ReactNode }) {
  // As ChatInput lays out its notices: above the box, in one column.
  return <div className="space-y-2" data-testid="composer">{children}<textarea aria-label="Message to this session" /></div>
}

describe('a notice in a session\'s composer', () => {
  it('of each kind stands above the message box, in its flow', async () => {
    render(<Composer><EndpointStopNotice conversationId="c1" sessionId="s1" inComposer /></Composer>)
    const kinds = [
      [{ kind: 'noKey', name: 'llm', ours: true, refused: true, message: '' }, 'pwcode-endpoint-nokey'],
      [{ kind: 'noKey', name: 'llm', ours: true, message: '' }, 'pwcode-endpoint-nokey'],
      [{ kind: 'moved', name: 'llm', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: '' }, 'pwcode-endpoint-moved'],
      [{ kind: 'signIn', message: 'piko found a sign-in.' }, 'pwcode-endpoint-signin'],
    ] as const
    for (const [stop, id] of kinds) {
      act(() => setEndpointStop('c1', stop as Parameters<typeof setEndpointStop>[1]))
      const notice = await screen.findByTestId(id)
      inFlow(notice)
      // Before the box, in the same column.
      const box = screen.getByLabelText('Message to this session')
      expect(notice.parentElement).toBe(box.parentElement)
      expect(notice.compareDocumentPosition(box) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
  })

  it('asking to move the chat stands there too', async () => {
    function Picker() {
      const move = useMovePick('c1', 'inference-server/lab/coder', true, [])
      return <Composer>{move.notice}<button onClick={() => move.onPick('org:openai/gpt-5')}>pick</button></Composer>
    }
    const fetch0 = globalThis.fetch
    globalThis.fetch = (async () => new Response(JSON.stringify({ sentence: 'This sends the chat so far to ACTIVATE.' }), { status: 409, headers: { 'Content-Type': 'application/json' } })) as typeof fetch
    try {
      render(<Picker />)
      act(() => screen.getByRole('button', { name: 'pick' }).click())
      inFlow(await screen.findByTestId('pwcode-move'))
    } finally { globalThis.fetch = fetch0 }
  })

  it('says a stopped send once: the session\'s own card is left to it', () => {
    const said = 'Your endpoint llm is at b.example now, and this chat was sent to a.example: it is sent nothing there until you continue.'
    const stop = { kind: 'moved' as const, name: 'llm', was: 'a.example', now: 'b.example', to: 'https://b.example/v1', message: said }
    expect(saidByStop(said, stop)).toBe(true)
    expect(saidByStop('Send failed: ' + said, stop)).toBe(true)
    expect(saidByStop('piko stopped.', stop)).toBe(false)
    expect(saidByStop(said, undefined)).toBe(false)
    expect(saidByStop(said, { ...stop, message: '' })).toBe(false)
  })

  it('over the chat view outside a session is the banner at the top, as before', async () => {
    render(<EndpointStopNotice conversationId="c1" />)
    act(() => setEndpointStop('c1', { kind: 'noKey', name: 'llm', ours: true, refused: true, message: '' }))
    const notice = await screen.findByTestId('pwcode-endpoint-nokey')
    expect(notice.classList.contains('cred-banner')).toBe(true)
    // The rules are read: the banner is taken out of the flow.
    expect(outOfFlow(notice)).toContain('.cred-banner')
  })
})
