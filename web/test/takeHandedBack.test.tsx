import { renderHook } from '@testing-library/react'
import type { SessionViewHandle } from '@parallelworks/ui/ai'
import { describe, expect, it, vi } from 'vitest'
import { useTakeHandedBack } from '../src/pwcode/session/useTakeHandedBack'

const setup = (over: { took?: boolean; shown?: boolean; holdsImages?: boolean; drawn?: boolean } = {}) => {
  const recall = vi.fn(async () => over.took ?? true)
  const drop = vi.fn()
  const view = { current: { recall } as unknown as SessionViewHandle }
  const hook = renderHook(({ n, shown }) => useTakeHandedBack(view,
    { handedBack: n, handedBackShown: !!over.drawn, dropShownHandedBack: drop }, { shown, holdsImages: over.holdsImages }),
  { initialProps: { n: 0, shown: over.shown ?? true } })
  return { recall, drop, hook }
}

describe('a message a turn gave back', () => {
  it('goes back in the box as it comes back', () => {
    const { recall, hook } = setup()
    expect(recall).not.toHaveBeenCalled()
    hook.rerender({ n: 1, shown: true })
    expect(recall).toHaveBeenCalledExactlyOnceWith()
  })

  it('waits while another conversation is in view', () => {
    const { recall, hook } = setup({ shown: false })
    hook.rerender({ n: 1, shown: false })
    expect(recall).not.toHaveBeenCalled()
    hook.rerender({ n: 1, shown: true })
    expect(recall).toHaveBeenCalledOnce()
  })

  // Once a message stands in the chat as sent, the box is empty, though its
  // turn failed: it is let go, and stays in the chat and behind ↑.
  it('is let go, the box left empty, while it is still drawn where it was sent', () => {
    const { recall, drop, hook } = setup({ drawn: true })
    hook.rerender({ n: 1, shown: true })
    expect(recall).not.toHaveBeenCalled()
    expect(drop).toHaveBeenCalledOnce()
  })

  it('is let go where the box holds images', () => {
    const { recall, drop, hook } = setup({ drawn: true, holdsImages: true })
    hook.rerender({ n: 1, shown: true })
    expect(recall).not.toHaveBeenCalled()
    expect(drop).toHaveBeenCalledOnce()
  })
})
