import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, BUCKET_REFUSED, noticeRefusal } from '../src/api'

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('writes in a bucket library', () => {
  it('reads the libraries again after a bucket refuses a write, and only then', () => {
    const seen: string[] = []
    const on = (e: Event) => seen.push(e.type)
    window.addEventListener('ade:config-changed', on)
    noticeRefusal(403, `${BUCKET_REFUSED}: AccessDenied`)
    noticeRefusal(403, 'Papers is read only')
    noticeRefusal(409, `${BUCKET_REFUSED}: AccessDenied`)
    noticeRefusal(403, undefined)
    window.removeEventListener('ade:config-changed', on)
    expect(seen).toEqual(['ade:config-changed'])
  })

  it('a save the bucket refuses says why, and the libraries are read again', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: `${BUCKET_REFUSED}: AccessDenied` }), { status: 403 })))
    let reloaded = 0
    const on = () => { reloaded++ }
    window.addEventListener('ade:config-changed', on)
    await expect(api.saveText('notes/a.md', 'x', 'none')).rejects.toThrow(BUCKET_REFUSED)
    window.removeEventListener('ade:config-changed', on)
    expect(reloaded).toBe(1)
  })

  it('asks how many objects a delete removes, for each path', async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify({ objects: 12, more: false }), { status: 200 }))
    vi.stubGlobal('fetch', fetch)
    expect(await api.bucketCount('papers of me', ['notes/a b', 'x.txt'])).toEqual({ objects: 12, more: false })
    expect(String((fetch.mock.calls[0] as unknown[])[0])).toBe('/api/libraries/papers%20of%20me/bucket/count?path=notes%2Fa%20b&path=x.txt')
  })
})
