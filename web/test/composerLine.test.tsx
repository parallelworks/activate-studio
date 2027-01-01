import { act, render } from '@testing-library/react'
import { readFileSync } from 'node:fs'
import { useRef } from 'react'
import { createPortal } from 'react-dom'
import { describe, expect, it } from 'vitest'
import { useByComposer } from '../src/pwcode/NewChatTarget'

// The chat package's thread as drawn scrolled up, cut to what places the
// line: the "Jump to latest" pill and the pinned prompt carry the
// composer's class for its edge and shadow, before the dock.
function Thread({ pill, pin, edit, where }: { pill: boolean; pin?: boolean; edit?: boolean; where: 'over' | 'under' }) {
  const canvas = useRef<HTMLDivElement>(null)
  return (
    <div ref={canvas} className="chat-canvas">
      <div className="chat-thread">
        {pin && <div className="chat-prompt-pin"><button type="button" className="chat-composer">the question</button></div>}
        <div data-testid="message">
          {edit && <textarea className="chat-composer" defaultValue="a sent message, edited" />}
        </div>
        <div className="sticky bottom-0" data-testid="sticky">
          {pill && <button type="button" className="chat-composer chat-jump">Jump to latest</button>}
          <div className="chat-composer-dock">
            <div className="mx-auto">
              <div>
                <div className="relative" data-testid="box">
                  <div className="chat-composer"><textarea aria-label="Reply" /></div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      <Line canvas={canvas} where={where} />
    </div>
  )
}

function Line({ canvas, where }: { canvas: React.RefObject<HTMLElement | null>; where: 'over' | 'under' }) {
  const host = useByComposer(canvas, true, where)
  return createPortal(<span data-testid="line">Searches all libraries</span>, host)
}

const hostOf = (c: HTMLElement) => c.querySelector('[data-testid="line"]')!.parentElement!
const box = (c: HTMLElement) => c.querySelector('[data-testid="box"]')!

describe('the line under the message box', () => {
  it('stays under the box while the thread is scrolled up and the jump pill shows', () => {
    const { container } = render(<Thread pill where="under" />)
    expect(hostOf(container).previousElementSibling).toBe(box(container))
    // Not beside the pill, across the thread, which pushes the box down.
    expect(hostOf(container).parentElement).not.toBe(container.querySelector('[data-testid="sticky"]'))
  })

  it('stays there when the pill comes and goes as the person scrolls', async () => {
    const { container, rerender } = render(<Thread pill={false} where="under" />)
    expect(hostOf(container).previousElementSibling).toBe(box(container))
    rerender(<Thread pill where="under" />)
    await act(async () => { await new Promise(r => setTimeout(r, 0)) })
    expect(hostOf(container).previousElementSibling).toBe(box(container))
    rerender(<Thread pill={false} where="under" />)
    await act(async () => { await new Promise(r => setTimeout(r, 0)) })
    expect(hostOf(container).previousElementSibling).toBe(box(container))
  })

  it('is not taken to the pinned prompt or to a sent message being edited', () => {
    const { container } = render(<Thread pill pin edit where="under" />)
    expect(hostOf(container).previousElementSibling).toBe(box(container))
  })

  it('puts what goes over the box over it, not over the pill', () => {
    const { container } = render(<Thread pill pin where="over" />)
    expect(hostOf(container).nextElementSibling).toBe(box(container))
  })
})

describe('the thread under the chat header', () => {
  // The package draws the thread at the column's full height; under the
  // header and the notices that is taller than the room left, and the
  // clipping card cut the box's foot and the line under it. jsdom has no
  // layout, so this reads the rule (the browser walk measures it).
  it('may shrink to the room the header leaves', () => {
    const css = readFileSync('src/styles.css', 'utf8')
    expect(css).toMatch(/\.chat-own > \* \{[^}]*min-height: 0/)
  })
})
