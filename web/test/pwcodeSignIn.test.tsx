import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { connectionLines } from '../src/components/StatusPanel'
import { ToolsReach } from '../src/components/ToolsReach'
import { PWCodeSignInNotice, SIGNIN_EVENT, type SignIn, SignInMessage } from '../src/pwcode/signIn'

// What the server says (pwcode.SignInMessage), steps and all.
const message = 'pw code on gpu is not signed in to ACTIVATE, so it cannot reach a model.\n\nPress Sign pw code in on gpu and approve the code it shows in your browser, as yourself. The sign-in is saved in your home folder on gpu.\n\nOr sign it in by hand:\n\n1. Open a terminal on gpu.\n2. Run `pw auth platform.example` and enter the code it shows in a browser. Or save an API key instead: run `pw auth --with-api-key` and paste the key.\n3. Press Check again.\n\npw code there uses that sign-in from then on.'
const unsigned: SignIn = { state: 'signed_out', machine: 'gpu', machineId: 'm2', label: 'pw code not signed in to ACTIVATE', message, host: 'platform.example' }

const sse = (events: [string, unknown][]) => new ReadableStream({
  start(c) {
    for (const [e, d] of events) c.enqueue(new TextEncoder().encode(`event: ${e}\ndata: ${JSON.stringify(d)}\n\n`))
    c.close()
  },
})

afterEach(() => { vi.unstubAllGlobals() })

describe('pw code not signed in to ACTIVATE', () => {
  it('shows the steps as a numbered list with the commands as code', () => {
    render(<SignInMessage text={message} />)
    const steps = screen.getAllByRole('listitem')
    expect(steps.map(s => s.textContent)).toEqual([
      'Open a terminal on gpu.',
      'Run pw auth platform.example and enter the code it shows in a browser. Or save an API key instead: run pw auth --with-api-key and paste the key.',
      'Press Check again.',
    ])
    expect([...document.querySelectorAll('code')].map(c => c.textContent)).toEqual(['pw auth platform.example', 'pw auth --with-api-key'])
  })

  it('fails a message it did not send with one line, and puts the steps and Check again over the composer', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(sse([
      ['error', { message, kind: 'pwcode', signIn: unsigned }],
    ]), { status: 200 })))
    render(<PWCodeSignInNotice conversationId="c1" />)
    const { createStudioAdapter } = await import('../src/adapter')
    const sent = createStudioAdapter().streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hi' }], conversationId: 'c1' } as never, { onContent: () => {} } as never)
    await expect(sent).rejects.toThrow(/^pw code on gpu is not signed in to ACTIVATE, so it cannot reach a model\.$/)
    const notice = await screen.findByTestId('pwcode-signin-notice')
    expect(notice).toHaveTextContent('pw code on gpu is not signed in to ACTIVATE')
    expect(notice).toHaveTextContent('Run pw auth platform.example')
    // Check again asks that machine, and the notice goes once it is signed in.
    const asked: unknown[] = []
    vi.stubGlobal('fetch', vi.fn(async (_u: string, init?: RequestInit) => {
      asked.push(JSON.parse(String(init?.body)))
      return new Response(JSON.stringify({ state: 'signed_in', machine: 'gpu', user: 'alex' }), { status: 200 })
    }))
    fireEvent.click(screen.getByTestId('pwcode-signin-check'))
    await waitFor(() => expect(screen.queryByTestId('pwcode-signin-notice')).toBeNull())
    expect(asked).toEqual([{ machine: 'm2', conversation: 'c1' }])
  }, 30_000)

  it('says it again when Check again finds it still not signed in', async () => {
    render(<PWCodeSignInNotice conversationId="c1" />)
    act(() => { window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: 'c1', signIn: unsigned } })) })
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(unsigned), { status: 200 })))
    fireEvent.click(await screen.findByTestId('pwcode-signin-check'))
    expect(await screen.findByTestId('pwcode-signin-checked')).toHaveTextContent('Still not signed in.')
    expect(screen.getByTestId('pwcode-signin-notice')).toBeInTheDocument()
  })

  it('lists each machine\'s sign-in in the status panel', () => {
    const rows = connectionLines({ platform: true, authEnabled: true, ai: null, mcp: null, libs: [], userLibs: [], signIns: [
      { state: 'signed_in', machine: 'box', machineId: 'studio', user: 'alex' },
      unsigned,
      { state: 'expired', machine: 'old', label: 'x', message: 'm' },
      { state: 'unknown', machine: 'far' },
    ] }).filter(r => r.kind === 'pwcode')
    expect(rows.map(r => `${r.name}: ${r.meta} (${r.tone})`)).toEqual([
      'box: signed in as alex (success)',
      'gpu: not signed in (warning)',
      'old: sign-in expired (warning)',
      'far: not known (muted)',
    ])
    expect(rows[1].title).toBe(message)
  })
})

describe('whether a machine reaches the Studio over HTTPS', () => {
  const tools = { state: 'offer' as const, machine: 'gpu', machineId: 'm2', available: true }
  it('asks where the tools are offered and says why it cannot, with Check again', async () => {
    const why = 'This machine cannot open a secure connection to platform.example (TLS failed). To see which, run on this machine: openssl s_client -connect platform.example:443'
    const bodies: unknown[] = []
    vi.stubGlobal('fetch', vi.fn(async (_u: string, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)))
      return new Response(JSON.stringify(bodies.length === 1 ? { ok: false, exit: 35, why, checkedAt: '' } : { ok: true, exit: 0, status: 401, checkedAt: '' }), { status: 200 })
    }))
    render(<ToolsReach tools={tools} />)
    const line = await screen.findByText(/cannot reach this Studio over HTTPS/)
    expect(line).toHaveTextContent('openssl s_client -connect platform.example:443')
    fireEvent.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText('gpu reaches this Studio over HTTPS.')).toBeInTheDocument()
    expect(bodies).toEqual([{ machineId: 'm2', fresh: false }, { machineId: 'm2', fresh: true }])
  })

  it('uses what the offer kept, and says nothing where the Studio cannot ask', async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify({ error: 'gpu is not connected.' }), { status: 409 }))
    vi.stubGlobal('fetch', fetch)
    const { rerender } = render(<ToolsReach tools={{ ...tools, reach: { ok: true, exit: 0, status: 401, checkedAt: '' } }} />)
    expect(screen.getByTestId('tools-reach')).toHaveAttribute('data-state', 'ok')
    expect(fetch).not.toHaveBeenCalled()
    rerender(<ToolsReach key="other" tools={tools} />)
    await waitFor(() => expect(screen.queryByTestId('tools-reach')).toBeNull())
  })
})

describe('Sign pw code in on a machine', () => {
  const waiting = { state: 'waiting', machine: 'gpu', url: 'https://platform.example/device', code: 'WXYZ-1234' }
  // A stand-in for the routes: answers in turn for each POST and GET.
  function routes(r: { start?: object; cancel?: object; get: () => object }) {
    const asked: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (u: string, init?: RequestInit) => {
      const m = init?.method ?? 'GET'
      asked.push(`${m} ${u}${init?.body ? ` ${String(init.body)}` : ''}`)
      const body = u.endsWith('/cancel') ? r.cancel : m === 'POST' ? r.start : r.get()
      return new Response(JSON.stringify(body ?? {}), { status: 200 })
    }))
    return asked
  }

  it('offers it first, shows the code with Open and Copy, and clears the notice once it is approved in another tab', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let now: object = { state: 'none' }
    const asked = routes({ start: waiting, get: () => now })
    const writeText = vi.fn(async () => {})
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const seen: SignIn[] = []
    const hear = (e: Event) => seen.push((e as CustomEvent).detail.signIn)
    window.addEventListener(SIGNIN_EVENT, hear)
    render(<PWCodeSignInNotice conversationId="c1" />)
    act(() => { window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: 'c1', signIn: unsigned } })) })
    const offer = await screen.findByTestId('pwcode-device-start')
    expect(offer).toHaveTextContent('Sign pw code in on gpu')
    // The steps by hand fold under the offer.
    expect(screen.getByText('Or sign it in by hand').tagName).toBe('SUMMARY')
    // The offer comes before the steps by hand.
    expect(offer.compareDocumentPosition(screen.getByText('Or sign it in by hand')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    fireEvent.click(offer)
    expect(await screen.findByTestId('pwcode-device-code')).toHaveTextContent('WXYZ-1234')
    expect(asked).toContain('POST /api/chat/pwcode/signin/device {"machine":"m2"}')
    fireEvent.click(screen.getByTestId('pwcode-device-open'))
    expect(open).toHaveBeenCalledWith('https://platform.example/device', '_blank', 'noopener')
    fireEvent.click(screen.getByTestId('pwcode-device-copy'))
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('WXYZ-1234'))
    // Approved in the browser: the next look finds it done.
    now = { state: 'done', machine: 'gpu', user: 'alex', message: 'pw code on gpu is signed in to ACTIVATE as alex.' }
    await act(async () => { await vi.advanceTimersByTimeAsync(2500) })
    await waitFor(() => expect(screen.queryByTestId('pwcode-signin-notice')).toBeNull())
    expect(seen.some(s => s.state === 'signed_in' && s.machineId === 'm2' && s.user === 'alex')).toBe(true)
    window.removeEventListener(SIGNIN_EVENT, hear)
    open.mockRestore()
    vi.useRealTimers()
  })

  it('cancels, and offers it again after a code expires', async () => {
    const asked = routes({ start: waiting, cancel: { state: 'canceled', machine: 'gpu', message: 'Sign-in canceled. Nothing was saved on gpu.' }, get: () => ({ state: 'none' }) })
    render(<PWCodeSignInNotice conversationId="c1" />)
    act(() => { window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: 'c1', signIn: unsigned } })) })
    fireEvent.click(await screen.findByTestId('pwcode-device-start'))
    fireEvent.click(await screen.findByTestId('pwcode-device-cancel'))
    expect(await screen.findByTestId('pwcode-device-said')).toHaveTextContent('Nothing was saved on gpu.')
    expect(asked).toContain('POST /api/chat/pwcode/signin/device/cancel {"machine":"m2"}')
    expect(screen.getByTestId('pwcode-device-start')).toHaveTextContent('Sign pw code in on gpu again')
    expect(screen.queryByTestId('pwcode-device-code')).toBeNull()
  })

  it('picks up a sign-in already waiting from another tab, and says when its code expired', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let now: object = waiting
    routes({ get: () => now })
    render(<PWCodeSignInNotice conversationId="c1" />)
    act(() => { window.dispatchEvent(new CustomEvent(SIGNIN_EVENT, { detail: { conversationId: 'c1', signIn: unsigned } })) })
    expect(await screen.findByTestId('pwcode-device-code')).toHaveTextContent('WXYZ-1234')
    now = { state: 'expired', machine: 'gpu', message: 'The code expired before it was approved. Start the sign-in again for a new one.' }
    await act(async () => { await vi.advanceTimersByTimeAsync(2500) })
    expect(await screen.findByTestId('pwcode-device-said')).toHaveTextContent('The code expired')
    expect(screen.getByTestId('pwcode-device-start')).toHaveTextContent('again')
    vi.useRealTimers()
  })
})
