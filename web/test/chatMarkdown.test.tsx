import { act, render } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'
import { Markdown, preloadMarkdown } from '@parallelworks/ui'
import { CHAT_MARKDOWN } from '../src/chatMarkdown'

const REPLY = 'The study:\n\n![Design Explorer](/?embed=session&user=u&name=design-explorer-x)\n'

describe('the chat reply markdown', () => {
  it('keeps an embedded viewer across redraws of the chat', async () => {
    await preloadMarkdown()
    let redraw = () => {}
    function Chat() {
      const [n, setN] = useState(0)
      redraw = () => setN(n + 1)
      // The chat view hands its markdown tags over on every redraw, as
      // ChatProvider's config does.
      return <div data-redraws={n}><Markdown components={CHAT_MARKDOWN}>{REPLY}</Markdown></div>
    }
    const { container } = render(<Chat />)
    await act(async () => { await new Promise(r => setTimeout(r, 0)) })
    const first = container.querySelector('iframe')
    expect(first?.getAttribute('src')).toContain('/?embed=session')
    // A configuration refresh redraws the chat every 15 seconds. The frame
    // was a new element each time, so the session reloaded and cleared.
    for (let i = 0; i < 3; i++) await act(async () => { redraw() })
    expect(container.querySelector('iframe')).toBe(first)
  })

  it('is one object for the life of the page', async () => {
    const again = (await import('../src/chatMarkdown')).CHAT_MARKDOWN
    expect(again).toBe(CHAT_MARKDOWN)
    expect(Object.keys(CHAT_MARKDOWN)).toEqual(expect.arrayContaining(['a', 'img', 'p', 'inlineCode']))
  })
})
