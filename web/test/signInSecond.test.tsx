import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PlatformSignInPanel } from '../src/components/PlatformSignInPanel'
import { endSecondSignIn } from '../src/pwcode/signInSecond'

const none = { state: 'none', host: 'platform.example' }
const signedIn = { state: 'signed-in', account: 'alex', host: 'platform.example' }
const unsigned = { state: 'signed_out', machine: 'box', machineId: 'studio', message: 'pw code on box is not signed in to ACTIVATE.' }
const code = { state: 'waiting', machine: 'box', url: 'https://platform.example/device', code: 'WXYZ-1234' }

/** The Studio: its own sign-in is approved at once, and now is how pw code
 *  on its machine stands. */
function studio(now: () => object, device: () => object = () => ({ state: 'none' }), first: object = none) {
  let mine = first
  const asked: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (u: string, init?: RequestInit) => {
    const m = init?.method ?? 'GET'
    asked.push(`${m} ${u}`)
    let body: unknown = {}
    if (u === '/api/me/platform-sign-in') { if (m === 'POST') mine = signedIn; body = mine }
    else if (u.startsWith('/api/chat/pwcode/signin/now')) body = now()
    else if (u.startsWith('/api/chat/pwcode/signin/device')) body = m === 'POST' ? code : device()
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return asked
}
const signIn = async () => fireEvent.click(await screen.findByRole('button', { name: 'Sign in with ACTIVATE' }))

beforeEach(() => endSecondSignIn())
afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers() })

describe('pw code\'s sign-in after the Studio\'s', () => {
  it('goes on to it in the same place as step 2 of 2, and says when both are done', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let device: object = { state: 'none' }
    studio(() => ({ signIn: unsigned, device: null, offered: true }), () => device)
    const shown = vi.fn()
    Element.prototype.scrollIntoView = function () { shown(this.textContent) }
    const { rerender } = render(<PlatformSignInPanel key="a" />)
    await signIn()
    const step = await screen.findByTestId('second-sign-in')
    expect(step).toHaveTextContent('Step 2 of 2: sign pw code in on box')
    expect(step).toHaveTextContent('with a sign-in of its own')
    // It may open below the part of the page that shows.
    await waitFor(() => expect(shown).toHaveBeenLastCalledWith(expect.stringContaining('Step 2 of 2')))
    // The page around it may draw the panel anew.
    rerender(<PlatformSignInPanel key="b" />)
    fireEvent.click(await screen.findByTestId('pwcode-device-start'))
    expect(await screen.findByTestId('pwcode-device-code')).toHaveTextContent('WXYZ-1234')
    device = { state: 'done', machine: 'box', user: 'alex' }
    await act(async () => { await vi.advanceTimersByTimeAsync(2500) })
    expect(await screen.findByText('pw code is signed in too')).toBeInTheDocument()
    expect(screen.queryByTestId('second-sign-in')).toBeNull()
  })

  it('is put off with Not now', async () => {
    studio(() => ({ signIn: unsigned, device: null, offered: true }))
    render(<PlatformSignInPanel />)
    await signIn()
    fireEvent.click(await screen.findByRole('button', { name: 'Not now' }))
    expect(screen.queryByTestId('second-sign-in')).toBeNull()
    expect(screen.getByText(/^Signed in as alex/)).toBeInTheDocument()
  })

  it.each([
    ['pw code there is signed in already', { signIn: { state: 'signed_in', machine: 'box', machineId: 'studio' }, device: null, offered: true }],
    ['pw code is off', { signIn: unsigned, device: null, offered: false }],
    ['the machine cannot be reached', { signIn: { state: 'unknown', unreached: true, machine: 'box' }, device: null, offered: true }],
    ['nothing is asked of machines', { signIn: null, device: null, offered: false }],
  ])('is never shown where %s', async (_, now) => {
    const asked = studio(() => now)
    render(<PlatformSignInPanel />)
    await signIn()
    await waitFor(() => expect(asked.some(a => a.includes('/signin/now'))).toBe(true))
    await act(async () => { await new Promise(r => setTimeout(r, 50)) })
    expect(screen.queryByText(/Step 2/)).toBeNull()
    expect(screen.queryByText('pw code is signed in too')).toBeNull()
  })

  it('is not asked for on a page opened by someone signed in before', async () => {
    const asked = studio(() => ({ signIn: unsigned, device: null, offered: true }), undefined, signedIn)
    render(<PlatformSignInPanel />)
    expect(await screen.findByText(/^Signed in as alex/)).toBeInTheDocument()
    expect(screen.queryByTestId('second-sign-in')).toBeNull()
    expect(asked.some(a => a.includes('/signin/now'))).toBe(false)
  })

  it('is there again, with its code, on a page loaded anew while it waits', async () => {
    studio(() => ({ signIn: unsigned, device: code, offered: true }), () => code, signedIn)
    render(<PlatformSignInPanel />)
    expect(await screen.findByTestId('second-sign-in')).toHaveTextContent('WXYZ-1234')
  })
})
