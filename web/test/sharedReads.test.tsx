import { act, render, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../src/api'
import { useAppConfig } from '../src/config'
import { useLabelVocabulary } from '../src/labelVocabulary'
import { watch } from '../src/live'

// Many parts of the page ask for the counts, the labels and the
// configuration as they mount. Reads of one address under way at once share
// one request; nothing is kept past it, and a read asked after a change
// (one this page made, or an event that says so) is a request of its own.

type Pending = { url: string; method: string; answer: (body: unknown) => void }
let pending: Pending[]
let asked: string[]

beforeEach(() => {
  pending = []
  asked = []
  vi.stubGlobal('fetch', vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    asked.push(`${method} ${url}`)
    return new Promise<Response>(resolve => {
      pending.push({ url, method, answer: body => resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })) })
    })
  }))
})
afterEach(() => { vi.unstubAllGlobals() })

const count = (path: string) => asked.filter(a => a === `GET ${path}`).length
/** Answers every request under way for `path`. */
const answer = async (path: string, body: unknown) => {
  await act(async () => {
    for (const p of pending.filter(p => p.url === path)) p.answer(body)
    pending = pending.filter(p => p.url !== path)
    await new Promise(r => setTimeout(r, 0))
  })
}

function Labels({ id }: { id: string }) {
  const v = useLabelVocabulary()
  return <p data-testid={id}>{v.map(t => t.tag).join(',')}</p>
}
function Config({ id }: { id: string }) {
  const c = useAppConfig()
  return <p data-testid={id}>{c.loaded ? c.appName : ''}</p>
}

describe('reads many parts ask for at once', () => {
  it('asks once for the labels where three parts mount together, and each part has them', async () => {
    const page = render(<><Labels id="a" /><Labels id="b" /><Labels id="c" /></>)
    await waitFor(() => expect(count('/api/tags')).toBe(1))
    await answer('/api/tags', { tags: [{ tag: 'red', count: 2 }] })
    for (const id of ['a', 'b', 'c']) await waitFor(() => expect(page.getByTestId(id).textContent).toBe('red'))
    expect(count('/api/tags')).toBe(1)
  })

  it('asks once for the counts where the page and the footer ask together, and each has them', async () => {
    const got: unknown[] = []
    const w = watch<{ files: number }>('/api/kb/stats', 60_000, v => got.push(v.files))
    const a = api.stats(), b = api.stats()
    await waitFor(() => expect(count('/api/kb/stats')).toBe(1))
    await answer('/api/kb/stats', { available: true, files: 7 })
    expect((await a).files).toBe(7)
    expect((await b).files).toBe(7)
    await waitFor(() => expect(got).toEqual([7]))
    w.stop()
    expect(count('/api/kb/stats')).toBe(1)
  })

  it('asks once for the configuration where many parts mount together', async () => {
    const page = render(<>{Array.from({ length: 12 }, (_, i) => <Config key={i} id={`c${i}`} />)}</>)
    await waitFor(() => expect(count('/api/config')).toBe(1))
    await answer('/api/config', { appName: 'Lab Studio' })
    for (let i = 0; i < 12; i++) await waitFor(() => expect(page.getByTestId(`c${i}`).textContent).toBe('Lab Studio'))
    expect(count('/api/config')).toBe(1)
  })

  it('gives each part its own copy, so one that changes what it got does not change another’s', async () => {
    const a = api.tagVocabulary(), b = api.tagVocabulary()
    await answer('/api/tags', { tags: [{ tag: 'red', count: 2 }] })
    const [x, y] = [await a, await b]
    x.tags.push({ tag: 'blue', count: 1 })
    expect(y.tags).toEqual([{ tag: 'red', count: 2 }])
  })

  it('keeps nothing once the read is answered: the next read is a request of its own', async () => {
    const first = api.tagVocabulary()
    await answer('/api/tags', { tags: [{ tag: 'red', count: 1 }] })
    await first
    const second = api.tagVocabulary()
    expect(count('/api/tags')).toBe(2)
    await answer('/api/tags', { tags: [{ tag: 'blue', count: 1 }] })
    expect((await second).tags[0].tag).toBe('blue')
  })

  it('does not join a read begun before a change the page was told of', async () => {
    const before = api.tagVocabulary()
    // A label was added: every part that shows labels reads them again.
    const page = render(<><Labels id="a" /><Labels id="b" /></>)
    await waitFor(() => expect(count('/api/tags')).toBe(1))
    act(() => { window.dispatchEvent(new Event('ade-tags-changed')) })
    // The parts read again after the event: one new request, shared by both.
    await waitFor(() => expect(count('/api/tags')).toBe(2))
    const old = pending.find(p => p.url === '/api/tags')!
    await act(async () => { old.answer({ tags: [{ tag: 'old', count: 1 }] }); pending.splice(pending.indexOf(old), 1); await new Promise(r => setTimeout(r, 0)) })
    expect((await before).tags[0].tag).toBe('old')
    await answer('/api/tags', { tags: [{ tag: 'new', count: 1 }] })
    for (const id of ['a', 'b']) await waitFor(() => expect(page.getByTestId(id).textContent).toBe('new'))
    expect(count('/api/tags')).toBe(2)
  })

  it('does not join a count begun before the library changed', async () => {
    const before = api.stats()
    // An upload or a delete says the library changed.
    window.dispatchEvent(new Event('ade-kb-changed'))
    const after = api.stats(), also = api.stats()
    expect(count('/api/kb/stats')).toBe(2)
    await answer('/api/kb/stats', { available: true, files: 1 })
    await Promise.all([before, after, also])
  })

  it('does not join a read of the configuration begun before it changed', async () => {
    const page = render(<><Config id="a" /><Config id="b" /></>)
    await act(async () => { await new Promise(r => setTimeout(r, 0)) })
    // A read under way: the mount's, where nothing was read yet, or one a
    // change starts.
    if (!count('/api/config')) act(() => { window.dispatchEvent(new Event('ade:config-changed')) })
    expect(count('/api/config')).toBe(1)
    // A setting saved while it is under way: every part reads the
    // configuration again, once.
    act(() => { window.dispatchEvent(new Event('ade:config-changed')) })
    expect(count('/api/config')).toBe(2)
    const old = pending.find(p => p.url === '/api/config')!
    await act(async () => { old.answer({ appName: 'Before' }); pending.splice(pending.indexOf(old), 1); await new Promise(r => setTimeout(r, 0)) })
    await answer('/api/config', { appName: 'After' })
    for (const id of ['a', 'b']) await waitFor(() => expect(page.getByTestId(id).textContent).toBe('After'))
    expect(count('/api/config')).toBe(2)
  })

  it('does not join a read asked more than a few seconds after the one under way began', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      void api.stats()
      await vi.advanceTimersByTimeAsync(6_000)
      void api.stats()
      expect(count('/api/kb/stats')).toBe(2)
    } finally { vi.useRealTimers() }
  })
})
