import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { STARTING_FIRST_MS, endWait, usePikoStarting, usePikoStartingWhile, watchStart } from '../src/pwcode/pikoStarting'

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

  it('asks the same while a picture is saved, and stops when it is', async () => {
    vi.useFakeTimers()
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(JSON.stringify({ starting: true }), { status: 200 }))
    const { result, rerender } = renderHook(({ busy }) => { usePikoStartingWhile(busy); return usePikoStarting() }, { initialProps: { busy: true } })
    await act(async () => { await vi.advanceTimersByTimeAsync(STARTING_FIRST_MS + 10) })
    expect(result.current).toBe(true)
    await act(async () => { rerender({ busy: false }) })
    expect(result.current).toBe(false)
  })

  it('Do not send asks the server to end the waits of the session', async () => {
    const asked = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response('{"ended":true}', { status: 200 }))
    await endWait('studio', 's1')
    expect(asked).toHaveBeenCalledWith('/api/chat/pwcode/starting/end', expect.objectContaining({ method: 'POST', body: JSON.stringify({ machine: 'studio', session: 's1' }) }))
  })
})
