import { act, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@parallelworks/ui/ai', () => ({
  useChat: () => ({ currentConversation: { id: 'c8' }, isStreaming: false, loadConversation: async () => {} }),
}))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { askedEngine, forgetEngines, newConversation, readEngine } from '../src/chatEngine'

// A stall is piko's daemon not answering for a while (server-go chat,
// pikostall_test.go): a chat of piko's stays with it, and the chat bar
// asks again by itself until piko answers, while the page is shown.

const STALL = 'piko on this computer is not answering now. It may be busy, or the computer may have just woken up. Try again in a moment; if it still does not answer after a few minutes, restart the computer.'

let visibility: DocumentVisibilityState = 'visible'
beforeEach(() => {
  localStorage.clear(); forgetEngines(); visibility = 'visible'
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => visibility })
})
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

describe('A new chat the chat bar showed piko for', () => {
  it('asks for piko with its first message, though nobody chose it, so a stall then gets Retry on piko', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ setting: 'auto', default: 'pwcode', current: 'pwcode', answered: false, pwcode: true, reason: null })))
    await readEngine(null)
    newConversation('c1')
    expect(askedEngine('c1')).toEqual({ engine: 'pwcode' })
  })

  it('asks for nothing where the Studio was what it showed', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ setting: 'auto', default: 'studio', current: 'studio', answered: false, pwcode: true, reason: null })))
    await readEngine(null)
    newConversation('c2')
    expect(askedEngine('c2')).toEqual({})
  })
})

describe('While piko stalls', () => {
  it('keeps piko in the menu, asks again every few seconds while the page is shown, never while hidden, and stops once piko answers', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let answering = false
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      calls.push(url)
      if (url.startsWith('/api/chat/engine')) {
        return json(answering
          ? { setting: 'auto', default: 'studio', current: 'pwcode', answered: true, pwcode: true, reason: null, stalled: false }
          : { setting: 'auto', default: 'studio', current: 'pwcode', answered: true, pwcode: false, reason: STALL, stalled: true })
      }
      // A Studio with no ACTIVATE sign-in (piko on an endpoint).
      if (url === '/api/config') return json({ platform: false })
      return json({ id: 'c8', messages: [] })
    }))
    const reads = () => calls.filter(u => u.startsWith('/api/chat/engine')).length
    render(<PWCodeEngine conversationId="c8" />)
    await waitFor(() => expect(reads()).toBe(1))
    // The menu is there, on piko, though piko does not answer now.
    await waitFor(() => expect(document.querySelector('.engine-btn')).toHaveTextContent('piko'))
    // Shown: asked again by itself.
    await act(async () => { await vi.advanceTimersByTimeAsync(3100) })
    expect(reads()).toBe(2)
    await act(async () => { await vi.advanceTimersByTimeAsync(3000) })
    expect(reads()).toBe(3)
    // Hidden: nobody looks, nothing is asked.
    await act(async () => { visibility = 'hidden'; document.dispatchEvent(new Event('visibilitychange')) })
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
    expect(reads()).toBe(3)
    // piko answers again, and the page is shown: one read at once, and the
    // menu has piko back.
    answering = true
    await act(async () => { visibility = 'visible'; document.dispatchEvent(new Event('visibilitychange')) })
    await waitFor(() => expect(reads()).toBe(4))
    await waitFor(() => expect(document.querySelector('.engine-btn')).toHaveTextContent('piko'))
    // Answering, it is not asked again by itself.
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
    expect(reads()).toBe(4)
    expect(calls.filter(u => u.startsWith('/api/chat/engine') && u.includes('ask=1'))).toEqual([])
  })

  it('learns piko answers again within a few seconds, with the page left open and nothing pressed', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let answering = false
    let seen = 0
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.startsWith('/api/chat/engine')) {
        if (answering) seen++
        return json(answering
          ? { setting: 'auto', default: 'pwcode', current: 'pwcode', answered: true, pwcode: true, reason: null, stalled: false }
          : { setting: 'auto', default: 'pwcode', current: 'pwcode', answered: true, pwcode: false, reason: STALL, stalled: true })
      }
      if (url === '/api/config') return json({ platform: false })
      return json({ id: 'c8', messages: [] })
    }))
    render(<PWCodeEngine conversationId="c8" />)
    await waitFor(() => expect(document.querySelector('.engine-btn')).not.toBeNull())
    answering = true
    await act(async () => { await vi.advanceTimersByTimeAsync(3100) })
    expect(seen).toBe(1)
  })
})
