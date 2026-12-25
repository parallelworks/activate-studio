import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { STARTING_FIRST_MS, usePikoStarting, watchStart } from '../src/pwcode/pikoStarting'

afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

describe('a message that waits for piko to start', () => {
  it('says piko is starting while the server starts it, and not after the send ends', async () => {
    vi.useFakeTimers()
    const asked = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(JSON.stringify({ starting: true }), { status: 200 }))
    const { result } = renderHook(() => usePikoStarting())
    let end!: () => void
    const send = watchStart(new Promise<void>(r => { end = r }))
    expect(result.current).toBe(false)
    await act(async () => { await vi.advanceTimersByTimeAsync(STARTING_FIRST_MS + 10) })
    expect(asked).toHaveBeenCalledWith('/api/chat/pwcode/starting')
    expect(result.current).toBe(true)
    await act(async () => { end(); await send })
    expect(result.current).toBe(false)
  })

  it('asks nothing for a send that ends at once', async () => {
    vi.useFakeTimers()
    const asked = vi.spyOn(globalThis, 'fetch')
    await watchStart(Promise.resolve())
    await vi.advanceTimersByTimeAsync(STARTING_FIRST_MS * 3)
    expect(asked).not.toHaveBeenCalled()
  })
})
