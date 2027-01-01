import { act, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({ currentConversation: null, isStreaming: false, loadConversation: async () => {} }),
}))

import { ACTIVATE_ASK_MS, PWCodeEngine } from '../src/components/PWCodeEngine'
import { forgetEngines } from '../src/chatEngine'

// While only the Studio's own endpoint answers (the ACTIVATE account's piko
// does not, server-go chat/pwcodeactivatedown.go), the chat bar keeps piko
// and asks again by itself now and then, so ACTIVATE's models come back
// without a press once its piko answers.

const WHY = "ACTIVATE's models are not available now: piko for your ACTIVATE account is not answering on this computer. Your endpoint's models still answer."

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

let visibility: DocumentVisibilityState = 'visible'
beforeEach(() => {
  localStorage.clear(); forgetEngines(); visibility = 'visible'
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility })
})
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

describe("While ACTIVATE's piko does not answer and the Studio's endpoint does", () => {
  it('keeps piko in the menu, asks again by itself while the page is shown, and stops once ACTIVATE is back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let back = false
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      calls.push(url)
      if (url.startsWith('/api/chat/engine')) {
        return json({ setting: 'auto', default: 'pwcode', current: 'pwcode', answered: false, pwcode: true, reason: null, onEndpoint: !back, activateWhy: back ? null : WHY })
      }
      if (url === '/api/config') return json({ platform: true })
      return json({})
    }))
    const reads = () => calls.filter(u => u.startsWith('/api/chat/engine')).length
    render(<PWCodeEngine conversationId={null} />)
    await waitFor(() => expect(reads()).toBe(1))
    await waitFor(() => expect(document.querySelector('.engine-btn')).toHaveTextContent('piko'))
    await act(async () => { await vi.advanceTimersByTimeAsync(ACTIVATE_ASK_MS + 100) })
    expect(reads()).toBe(2)
    // Hidden: nothing is asked.
    await act(async () => { visibility = 'hidden'; document.dispatchEvent(new Event('visibilitychange')) })
    await act(async () => { await vi.advanceTimersByTimeAsync(ACTIVATE_ASK_MS * 3) })
    expect(reads()).toBe(2)
    await act(async () => { visibility = 'visible'; document.dispatchEvent(new Event('visibilitychange')) })
    await waitFor(() => expect(reads()).toBe(3))
    // ACTIVATE's piko answers again: the next ask learns it, and asking
    // by itself stops.
    back = true
    await act(async () => { await vi.advanceTimersByTimeAsync(ACTIVATE_ASK_MS + 100) })
    const after = reads()
    await act(async () => { await vi.advanceTimersByTimeAsync(ACTIVATE_ASK_MS * 3) })
    expect(reads()).toBe(after)
    expect(document.querySelector('.engine-btn')).toHaveTextContent('piko')
  })
})
