import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reopenApp } from '../src/nativeShell'
import { NEW_SHELL_LINE, openTerminal, takeRestarted } from '../src/terminal/socket'
import { resetTerminalsEnd, TerminalsEndAsk } from '../src/terminalsEnd'

// Closing the app's window on Linux stops the Studio, which ends every open
// terminal. The window asks the page first (desktop/wails, closeask.go): with
// no program running in one it closes at once; with one it asks in the
// words the restart buttons use, naming how many. After Reopen now, the first
// shell in the window that opens says it is a new one.

const reply = (body: unknown, code = 200) => new Response(JSON.stringify(body), { status: code, headers: { 'Content-Type': 'application/json' } })

let posted: { action: string; answer?: string }[] = []

/** The app's window (shell/shim.js), and the server's count of open
 *  terminals, or the refusal someone who may not update gets (null). */
function shell(terminals: { open: number; inUse: number; unseen: number } | null) {
  posted = []
  vi.stubGlobal('webkit', { messageHandlers: { studioShell: { postMessage: vi.fn(async (m: { action: string; answer?: string }) => { posted.push(m); return true }) } } })
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    if (String(input) === '/api/updates/terminals') return terminals ? reply(terminals) : reply({ error: "Only this Studio's administrators install updates." }, 403)
    return reply({ error: 'not found' }, 404)
  }))
}

const answers = () => posted.filter(m => m.action === 'windowClose').map(m => m.answer)
const close = () => window.dispatchEvent(new CustomEvent('studio-shell-close'))

beforeEach(() => localStorage.clear())
afterEach(() => {
  vi.unstubAllGlobals()
  resetTerminalsEnd()
  localStorage.clear()
})

describe('closing the app\'s window', () => {
  it('with only idle shells open, closes at once and asks nothing', async () => {
    shell({ open: 2, inUse: 0, unseen: 0 })
    render(<TerminalsEndAsk />)
    close()
    await waitFor(() => expect(answers()).toEqual(['close']))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('with a program running in a terminal, asks first, naming how many; Not now keeps the window', async () => {
    shell({ open: 3, inUse: 2, unseen: 0 })
    render(<TerminalsEndAsk />)
    close()
    const ask = await screen.findByRole('dialog', { name: 'End 2 terminals in use?' })
    expect(ask).toHaveTextContent('Closing the window stops the Studio, which ends every open terminal on it. A program is running in 2 of them')
    expect(answers()).toEqual(['asking'])
    fireEvent.click(within(ask).getByRole('button', { name: 'Not now' }))
    await waitFor(() => expect(answers()).toEqual(['asking', 'stay']))
    expect(screen.queryByRole('dialog')).toBeNull()

    close()
    fireEvent.click(within(await screen.findByRole('dialog', { name: 'End 2 terminals in use?' })).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(answers()).toEqual(['asking', 'stay', 'asking', 'close']))
  })

  it('asks too where a program may be running that the Studio cannot see', async () => {
    shell({ open: 1, inUse: 1, unseen: 1 })
    render(<TerminalsEndAsk />)
    close()
    expect(await screen.findByRole('dialog', { name: 'End a terminal in use?' })).toHaveTextContent('may be where the Studio cannot see')
  })

  it('closes at once where the count cannot be read', async () => {
    shell(null)
    render(<TerminalsEndAsk />)
    close()
    await waitFor(() => expect(answers()).toEqual(['close']))
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})

/** A WebSocket the test plays the server's side of. */
class FakeWS {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 3
  static last: FakeWS
  readyState = FakeWS.CONNECTING
  binaryType = ''
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  constructor(public url: string) { FakeWS.last = this }
  send() {}
  close() { this.readyState = FakeWS.CLOSED; this.onclose?.() }
  open() { this.readyState = FakeWS.OPEN; this.onopen?.() }
  message(bytes: Uint8Array) { this.onmessage?.({ data: new Uint8Array(bytes).buffer as ArrayBuffer }) }
}

/** A window's own session storage. */
class MemoryStorage {
  private m = new Map<string, string>()
  get length() { return this.m.size }
  key(i: number) { return [...this.m.keys()][i] ?? null }
  getItem(k: string) { return this.m.get(k) ?? null }
  setItem(k: string, v: string) { this.m.set(k, String(v)) }
  removeItem(k: string) { this.m.delete(k) }
  clear() { this.m.clear() }
}

const prompt = () => { FakeWS.last.open(); FakeWS.last.message(Uint8Array.from([0x03, ...new TextEncoder().encode('alex@studio:~$ ')])) }

describe('Reopen now', () => {
  it('ends the shells open on the page, and the first shell in the window that opens says it is new', async () => {
    shell(null)
    vi.stubGlobal('WebSocket', FakeWS)
    const link = openTerminal({ kind: 'local' }, 80, 24)
    FakeWS.last.open()
    expect(await reopenApp()).toBe(true)
    expect(posted.some(m => m.action === 'relaunch')).toBe(true)
    // The window quits without a word from the server to this page.
    link.close()
    expect(takeRestarted()).toBe(false)

    // The window that opens again: a page of its own, without the old
    // window's session storage.
    vi.stubGlobal('sessionStorage', new MemoryStorage())
    vi.resetModules()
    const next = await import('../src/terminal/socket')
    const seen: string[] = []
    next.openTerminal({ kind: 'local' }, 80, 24).onData(d => seen.push(typeof d === 'string' ? d : new TextDecoder().decode(d)))
    prompt()
    expect(seen.join('')).toBe(`\x1b[2m${NEW_SHELL_LINE}\x1b[0m\r\nalex@studio:~$ `)
    const after: string[] = []
    next.openTerminal({ kind: 'local' }, 80, 24).onData(d => after.push(typeof d === 'string' ? d : new TextDecoder().decode(d)))
    prompt()
    expect(after.join('')).toBe('alex@studio:~$ ')
  })

  it('with no shell open, the next window\'s first shell says nothing', async () => {
    shell(null)
    vi.stubGlobal('WebSocket', FakeWS)
    expect(await reopenApp()).toBe(true)
    vi.stubGlobal('sessionStorage', new MemoryStorage())
    vi.resetModules()
    const next = await import('../src/terminal/socket')
    const seen: string[] = []
    next.openTerminal({ kind: 'local' }, 80, 24).onData(d => seen.push(typeof d === 'string' ? d : new TextDecoder().decode(d)))
    prompt()
    expect(seen.join('')).toBe('alex@studio:~$ ')
  })
})
