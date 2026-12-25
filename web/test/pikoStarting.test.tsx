import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { STARTING_FIRST_MS, endWait, usePikoStarting, usePikoStartingWhile, watchStart } from '../src/pwcode/pikoStarting'

afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

describe('a message that waits for piko to start', () => {
  it('says piko is starting for the session while the server starts it, and not after the send ends', async () => {
    vi.useFakeTimers()
    const asked = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(JSON.stringify({ starting: true }), { status: 200 }))
    const { result } = renderHook(() => [usePikoStarting('studio', 's1'), usePikoStarting('studio', 's2')])
    let end!: () => void
    const send = watchStart('studio', 's1', new Promise<void>(r => { end = r }))
    expect(result.current).toEqual([false, false])
    await act(async () => { await vi.advanceTimersByTimeAsync(STARTING_FIRST_MS + 10) })
    expect(asked).toHaveBeenCalledWith('/api/chat/pwcode/starting?machine=studio&session=s1')
    // Another chat's view is not told.
    expect(result.current).toEqual([true, false])
    await act(async () => { end(); await send })
    expect(result.current).toEqual([false, false])
  })

  it('asks nothing for a send that ends at once', async () => {
    vi.useFakeTimers()
    const asked = vi.spyOn(globalThis, 'fetch')
    await watchStart('studio', 's1', Promise.resolve())
    await vi.advanceTimersByTimeAsync(STARTING_FIRST_MS * 3)
    expect(asked).not.toHaveBeenCalled()
  })

  it('asks the same while a picture is saved, and stops when it is', async () => {
    vi.useFakeTimers()
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => new Response(JSON.stringify({ starting: true }), { status: 200 }))
    const { result, rerender } = renderHook(({ busy }) => { usePikoStartingWhile('studio', 's1', busy); return usePikoStarting('studio', 's1') }, { initialProps: { busy: true } })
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
