import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

const chat = {
  models: [{ id: 'org/model-a', name: 'Model A' }],
  providerIssues: [{ provider: 'x' }],
  refreshModels: vi.fn(),
  isLoadingModels: false,
  modelsError: null,
}
vi.mock('@parallelworks/ui/ai', () => ({ useChat: () => chat }))

import { forgetModelSource, usePlatformModels } from '../src/pwcode/session/usePlatformModels'

// ACTIVATE's own list for piko (GET /api/chat/models?for=piko): its models
// where the viewer is signed in to ACTIVATE, none where not.
const ACTIVATE = [{ id: 'me:openai/gpt-5', name: 'gpt-5', provider: 'openai', provider_name: 'OpenAI' }]
let signedIn = true
const answer = (source: string | null, ok = true) =>
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.startsWith('/api/chat/models?for=piko')) return { ok: true, json: async () => ({ models: signedIn ? ACTIVATE : [], providerIssues: [], activate: signedIn }) }
    return { ok, json: async () => (source ? { models: { source } } : {}) }
  }))
const asked = (prefix: string) => vi.mocked(fetch).mock.calls.filter(([u]) => String(u).startsWith(prefix)).map(([u]) => String(u))
const WHY = "ACTIVATE's models are not available now: piko for your ACTIVATE account is not answering on this computer. Your endpoint's models still answer."

describe('the platform models a piko session is offered', () => {
  afterEach(() => { vi.unstubAllGlobals(); forgetModelSource(); signedIn = true; chat.refreshModels.mockClear() })

  it("are the chat's models while they come from ACTIVATE", async () => {
    answer('cli')
    const { result } = renderHook(() => usePlatformModels())
    await waitFor(() => expect(fetch).toHaveBeenCalledWith('/api/access'))
    await new Promise(r => setTimeout(r, 10))
    expect(result.current.models).toEqual(chat.models)
  })

  it.each(['endpoint', 'sidecar', 'none'])("are ACTIVATE's own, read for piko, while the Studio takes its models from %s", async source => {
    answer(source)
    const { result } = renderHook(() => usePlatformModels())
    await waitFor(() => expect(result.current.models).toEqual(ACTIVATE))
    expect(result.current.models).not.toContainEqual(chat.models[0])
    expect(result.current.providerIssues).toEqual([])
    expect(asked('/api/chat/models')).toEqual(['/api/chat/models?for=piko'])
  })

  it('are none where the viewer is not signed in to ACTIVATE and the Studio takes its models from an endpoint', async () => {
    signedIn = false
    answer('endpoint')
    const { result } = renderHook(() => usePlatformModels())
    await waitFor(() => expect(asked('/api/chat/models')).toEqual(['/api/chat/models?for=piko']))
    await waitFor(() => expect(result.current.isLoading).toBe(false))
    expect(result.current.models).toEqual([])
    expect(result.current.error).toBeNull()
  })

  it('read where the models come from, and ACTIVATE\'s list, once a minute, not at every chat switched to', async () => {
    answer('endpoint')
    const first = renderHook(() => usePlatformModels())
    await waitFor(() => expect(first.result.current.models).toEqual(ACTIVATE))
    first.unmount()
    // The next session view starts from the answers already read.
    const second = renderHook(() => usePlatformModels())
    expect(second.result.current.models).toEqual(ACTIVATE)
    await new Promise(r => setTimeout(r, 10))
    expect(asked('/api/access')).toHaveLength(1)
    expect(asked('/api/chat/models')).toHaveLength(1)
  })

  it("are the one line while piko for the ACTIVATE account does not answer, ask nothing then, and are read again once it does", async () => {
    answer('endpoint')
    const { result, rerender } = renderHook(({ why }: { why: string }) => usePlatformModels(why), { initialProps: { why: WHY } })
    await new Promise(r => setTimeout(r, 10))
    expect(result.current.models).toEqual([])
    expect(result.current.error).toEqual({ message: WHY })
    expect(asked('/api/chat/models')).toEqual([])
    rerender({ why: '' })
    await waitFor(() => expect(result.current.models).toEqual(ACTIVATE))
    expect(result.current.error).toBeNull()
    expect(asked('/api/chat/models')).toEqual(['/api/chat/models?for=piko&refresh=1'])
  })

  it("are the one line too where the Studio's models are ACTIVATE's, and the chat's list is read again after", async () => {
    answer('cli')
    const { result, rerender } = renderHook(({ why }: { why: string }) => usePlatformModels(why), { initialProps: { why: WHY } })
    await new Promise(r => setTimeout(r, 10))
    expect(result.current.error).toEqual({ message: WHY })
    expect(result.current.models).toEqual([])
    await act(async () => { rerender({ why: '' }) })
    expect(result.current.models).toEqual(chat.models)
    expect(chat.refreshModels).toHaveBeenCalledTimes(1)
  })

  it("keep the chat's models when the source cannot be read", async () => {
    answer(null, false)
    const { result } = renderHook(() => usePlatformModels())
    await new Promise(r => setTimeout(r, 10))
    expect(result.current.models).toEqual(chat.models)
  })
})
