import { render, screen } from '@testing-library/react'
import { useRef } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

const conv = { id: 'c1', messages: [{ id: 'u1', role: 'user', content: 'write it' }, { id: 'a1', role: 'assistant', content: 'Done.' }] }
vi.mock('@parallelworks/ui/ai', () => ({ useChat: () => ({ currentConversation: conv, isStreaming: false }) }))

import { NextUp } from '../src/components/NextUp'

const box = (top: number, bottom: number) => ({ top, bottom, left: 100, right: 900, width: 800, height: bottom - top, x: 100, y: top, toJSON: () => ({}) }) as DOMRect

// The composer as ui draws it: its notices (a Not sent card among them) above the box, in one dock.
function Host() {
  const ref = useRef<HTMLDivElement | null>(null)
  return (
    <div ref={ref} data-testid="canvas">
      <div className="chat-composer-dock" data-testid="dock">
        <div data-testid="not-sent">Not sent. Retry sends it at the end of this session.</div>
        <textarea placeholder="Send a message" />
      </div>
      <NextUp canvas={ref} />
    </div>
  )
}

afterEach(() => { vi.restoreAllMocks() })

describe('the follow-up chips', () => {
  it('sit above the notices over the box, so a Not sent card stays readable', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue({ json: async () => ({ after: 'a1', suggestions: [{ text: 'Save that as a short note', why: 'a reply came' }] }) } as Response)
    // Canvas 0 to 900; the dock starts at 700, its card takes 700 to 780, the box 780 to 860.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.dataset.testid === 'canvas') return box(0, 900)
      if (this.dataset.testid === 'dock') return box(700, 880)
      if (this.tagName === 'TEXTAREA') return box(780, 860)
      return box(0, 0)
    })
    render(<Host />)
    const chips = await screen.findByRole('group', { name: 'Suggested next messages' })
    // Their lower edge is at or above the dock's top (900 - 700 = 200 from the canvas's bottom).
    expect(parseFloat(chips.style.bottom)).toBeGreaterThanOrEqual(200)
  })
})
