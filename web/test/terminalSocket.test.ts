import { afterEach, describe, expect, it, vi } from 'vitest'
import { checkTerminal, openTerminal, terminalSocketUrl } from '../src/terminal/socket'

/** A WebSocket that records what the adapter sends and lets the test play
 *  the server's side. */
class FakeWS {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 3
  static last: FakeWS
  url: string
  readyState = FakeWS.CONNECTING
  binaryType = ''
  sent: Uint8Array[] = []
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  constructor(url: string) { this.url = url; FakeWS.last = this }
  send(b: ArrayBuffer) { this.sent.push(new Uint8Array(b)) }
  close() { this.readyState = FakeWS.CLOSED; this.onclose?.() }
  open() { this.readyState = FakeWS.OPEN; this.onopen?.() }
  message(bytes: Uint8Array) {
    // Copy in this realm: TextEncoder can hand back a buffer from another
    // realm, which `instanceof ArrayBuffer` in the adapter would reject.
    const copy = new Uint8Array(bytes)
    this.onmessage?.({ data: copy.buffer as ArrayBuffer })
  }
}

afterEach(() => { vi.unstubAllGlobals() })

describe('terminal socket', () => {
  it('addresses this computer, an ssh site and a cluster', () => {
    const loc = { protocol: 'https:', host: 'studio.example' }
    expect(terminalSocketUrl({ kind: 'local' }, loc)).toBe('wss://studio.example/api/terminal/socket?kind=local')
    expect(terminalSocketUrl({ kind: 'ssh', destination: 'ada@host', port: 2222 }, loc))
      .toBe('wss://studio.example/api/terminal/socket?kind=ssh&destination=ada%40host&port=2222')
    expect(terminalSocketUrl({ kind: 'pw', site: 'cluster-a' }, loc))
      .toBe('wss://studio.example/api/terminal/socket?kind=pw&site=cluster-a')
  })

  it('reports the server sentence a socket cannot show', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'Sign in with ACTIVATE first.' }), { status: 409 })))
    expect(await checkTerminal({ kind: 'pw', site: 'cluster-a' })).toBe('Sign in with ACTIVATE first.')
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
    expect(await checkTerminal({ kind: 'local' })).toBeNull()
  })

  it('carries input, resize, output and exit in the server\'s frames', () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const link = openTerminal({ kind: 'local' }, 100, 30)
    const ws = FakeWS.last
    expect(ws.url).toContain('/api/terminal/socket?kind=local&cols=100&rows=30')

    // Input typed before the socket opens is sent once it does.
    link.write('ls\n')
    expect(ws.sent).toHaveLength(0)
    ws.open()
    expect(ws.sent).toHaveLength(1)
    expect(ws.sent[0]![0]).toBe(0x02)
    expect(new TextDecoder().decode(ws.sent[0]!.subarray(1))).toBe('ls\n')

    link.resize(120, 40)
    expect(ws.sent[1]![0]).toBe(0x01)
    expect(JSON.parse(new TextDecoder().decode(ws.sent[1]!.subarray(1)))).toEqual({ cols: 120, rows: 40 })

    // A notice no key made (mode 2031's report) has a frame of its own,
    // which the server drops where the shell itself is in front.
    link.notify!('\x1b[?997;2n')
    expect(ws.sent[2]![0]).toBe(0x06)
    expect(new TextDecoder().decode(ws.sent[2]!.subarray(1))).toBe('\x1b[?997;2n')

    const output: string[] = []
    link.onData(d => output.push(typeof d === 'string' ? d : new TextDecoder().decode(d)))
    ws.message(Uint8Array.from([0x03, 0x68, 0x69]))
    expect(output.join('')).toBe('hi')

    let code: number | null | undefined
    link.onExit(c => { code = c })
    ws.message(new TextEncoder().encode('\x04{"code":7}'))
    expect(code).toBe(7)
    expect(link.state).toBe('open')
  })

  it('fails with the server sentence when the socket says error', () => {
    vi.stubGlobal('WebSocket', FakeWS)
    const link = openTerminal({ kind: 'pw', site: 'cluster-a' }, 80, 24)
    const states: string[] = []
    link.onState((s, why) => states.push(`${s}:${why ?? ''}`))
    FakeWS.last.open()
    FakeWS.last.message(new TextEncoder().encode('\x05No credential of your own.'))
    expect(link.state).toBe('failed')
    expect(states.at(-1)).toBe('failed:No credential of your own.')
  })
})
