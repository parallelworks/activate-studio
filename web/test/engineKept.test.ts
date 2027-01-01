import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { forgetEngines, getLastEngine, switchEngine } from '../src/chatEngine'
import { choosePikoEndpoint, PIKO_USE_ENDPOINT_EVENT, type PikoUseEndpoint } from '../src/pwcode/pikoOffer'

/** Each request the page sent, in order, with its body. */
let sent: { method: string; url: string; body: string }[] = []
let kept = ''

beforeEach(() => {
  sent = []
  kept = ''
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const body = typeof init?.body === 'string' ? init.body : ''
    sent.push({ method, url, body })
    if (method === 'PUT' && url === '/api/chat/engine') {
      kept = (JSON.parse(body) as { engine: string }).engine
      return new Response(JSON.stringify({ engine: kept, kept: true }), { status: 200 })
    }
    if (url.startsWith('/api/chat/engine')) return new Response(JSON.stringify({ default: kept || 'studio', current: kept || 'studio', pwcode: true }), { status: 200 })
    return new Response('{}', { status: 200 })
  }))
})

afterEach(() => {
  vi.unstubAllGlobals()
  forgetEngines()
  localStorage.clear()
})

describe('the engine a new chat starts with', () => {
  it('is kept by the Studio when the person switches a new chat, before it is read again', async () => {
    await switchEngine('pwcode', null)
    const put = sent.findIndex(s => s.method === 'PUT' && s.url === '/api/chat/engine')
    expect(put).toBeGreaterThanOrEqual(0)
    expect(JSON.parse(sent[put].body)).toEqual({ engine: 'pwcode' })
    // The read that shows the new chat's engine comes after the Studio kept it.
    const read = sent.findIndex(s => s.method === 'GET' && s.url.startsWith('/api/chat/engine'))
    expect(read).toBeGreaterThan(put)
  })

  it("leaves the browser's own choice, as before, where the Studio keeps none (a shared Studio)", async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET'
      sent.push({ method, url, body: typeof init?.body === 'string' ? init.body : '' })
      if (method === 'PUT') return new Response(JSON.stringify({ engine: 'pwcode', kept: false }), { status: 200 })
      return new Response(JSON.stringify({ default: 'pwcode', current: 'pwcode', pwcode: true }), { status: 200 })
    }))
    await switchEngine('pwcode', null)
    expect(getLastEngine()).toBe('pwcode')
    expect(sent.some(s => s.method === 'GET' && s.url.startsWith('/api/chat/engine') && s.url.includes('last=pwcode'))).toBe(true)
  })

  it('says why where the Studio refuses the switch', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'piko is not installed on this computer.' }), { status: 409 })))
    await expect(switchEngine('pwcode', null)).rejects.toThrow('piko is not installed')
  })

  it('is piko after Install and use where no chat takes it, as in Settings', async () => {
    choosePikoEndpoint('inference-server/studio/coder')
    await vi.waitFor(() => expect(kept).toBe('pwcode'))
  })

  it('is left to the chat that takes Install and use', async () => {
    const take = (e: Event) => { (e as CustomEvent<PikoUseEndpoint>).detail.handled = true }
    window.addEventListener(PIKO_USE_ENDPOINT_EVENT, take)
    try {
      choosePikoEndpoint('inference-server/studio/coder')
      await new Promise(r => setTimeout(r, 20))
      expect(sent.some(s => s.method === 'PUT')).toBe(false)
    } finally { window.removeEventListener(PIKO_USE_ENDPOINT_EVENT, take) }
  })
})
