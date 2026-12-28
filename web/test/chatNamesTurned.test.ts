import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

let answer: unknown
beforeEach(() => {
  vi.resetModules()
  answer = { changed: 0, turned: 0 }
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(answer), { status: 200 })))
})
afterEach(() => vi.unstubAllGlobals())

describe('the list of chats after a read of a piko session moved a chat', () => {
  it('reads the chats again when the names count another move, once for each', async () => {
    const { readNames, useNames } = await import('../src/pwcode/chatNames')
    let reads = 0
    const on = () => { reads++ }
    window.addEventListener('ade:chats-changed', on)
    // The page's first read lists the chats as they are.
    const { renderHook, waitFor } = await import('@testing-library/react')
    const { unmount } = renderHook(() => useNames())
    await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalled())
    await new Promise(r => setTimeout(r, 10))
    expect(reads).toBe(0)
    // A chat opened, or one that went on in a terminal, moved.
    answer = { changed: 0, turned: 1 }
    await readNames()
    expect(reads).toBe(1)
    await readNames()
    expect(reads).toBe(1)
    // A rename and a move together are one read.
    answer = { changed: 1, turned: 2 }
    await readNames()
    expect(reads).toBe(2)
    unmount()
    window.removeEventListener('ade:chats-changed', on)
  })

  it('reads the chats again when a chat moved between the page reading them and its first names', async () => {
    // The page opens on a piko chat: it reads its chats, and the chat's
    // transcript moves the chat before the names are first read.
    answer = { changed: 0, turned: 1 }
    const { useNames } = await import('../src/pwcode/chatNames')
    let reads = 0
    const on = () => { reads++ }
    window.addEventListener('ade:chats-changed', on)
    const { renderHook, waitFor } = await import('@testing-library/react')
    const { unmount } = renderHook(() => useNames())
    await waitFor(() => expect(reads).toBe(1))
    unmount()
    window.removeEventListener('ade:chats-changed', on)
  })
})
