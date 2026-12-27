import { render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { UpdatesStatus } from '../src/api'
import { UpdateProgress } from '../src/components/UpdatesSection'
import { holdUnsaved } from '../src/unsaved'
import { RENEW_MS } from '../src/updateHold'
import type { UpdateFlow } from '../src/updateFlow'

const WINDOWS = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0'
const LINUX = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko)'
type W = { webkit?: unknown }

const fetched = vi.fn(async (_u: string, _i?: RequestInit) => new Response('{}'))
const leases = () => fetched.mock.calls.filter(c => c[0] === '/api/updates/held').map(c => c[1]?.method)

function inWindow(ua: string, handler = true) {
  vi.stubGlobal('navigator', { ...navigator, userAgent: ua })
  ;(window as unknown as W).webkit = handler ? { messageHandlers: { studioShell: { postMessage: async () => true } } } : undefined
}
const hold = () => holdUnsaved({ path: 'notes/plan.md', ask: then => then() })

beforeEach(() => { vi.stubGlobal('fetch', fetched) })
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); fetched.mockClear(); delete (window as unknown as W).webkit })

// On Windows the window quits for an update, which would end text not
// saved in it; the page holds the install with a lease the server lets run
// out (server-go/internal/updates/held.go), renewed while the text is there.
describe('the app window holding an update for text not saved', () => {
  it('takes a lease as text is held, renews it every minute and when shown again, and drops it once saved or discarded', () => {
    vi.useFakeTimers()
    inWindow(WINDOWS)
    const release = hold()
    expect(leases()).toEqual(['PUT'])
    vi.advanceTimersByTime(RENEW_MS)
    expect(leases()).toEqual(['PUT', 'PUT'])
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    expect(leases()).toEqual(['PUT', 'PUT', 'PUT'])
    release()
    expect(leases()).toEqual(['PUT', 'PUT', 'PUT', 'DELETE'])
    vi.advanceTimersByTime(3 * RENEW_MS)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(leases()).toHaveLength(4)
  })

  it('keeps one lease through a second hold, and renews within the 3 minutes the server gives it', () => {
    vi.useFakeTimers()
    inWindow(WINDOWS)
    const first = hold()
    const second = hold()
    vi.advanceTimersByTime(RENEW_MS)
    expect(leases()).toEqual(['PUT', 'PUT'])
    expect(RENEW_MS).toBeLessThanOrEqual(60_000)
    first()
    expect(leases()).toEqual(['PUT', 'PUT'])
    second()
    expect(leases()).toEqual(['PUT', 'PUT', 'DELETE'])
  })

  it('sends nothing outside Windows or outside the app\'s window', () => {
    inWindow(LINUX)
    hold()()
    inWindow(WINDOWS, false)
    hold()()
    expect(leases()).toEqual([])
  })
})

function flow(over: Partial<UpdatesStatus>): UpdateFlow {
  const status = {
    mode: 'app', current: { version: 'v1.140', builtAt: null }, policy: { check: true, install: 'manual', channel: 'stable' },
    latest: { version: 'v1.141', publishedAt: null, notes: '', url: '' }, available: true, canInstall: true, reason: null,
    state: 'installing', progress: null, error: null, checkedAt: null, previous: null, ...over,
  } as unknown as UpdatesStatus
  return { status, none: false, readError: '', busy: null, error: '', failed: false, rollbackFailed: false, waiting: null }
}

describe('what a person sees while the install waits', () => {
  it('names the file in the window that holds it, and the window elsewhere', () => {
    inWindow(WINDOWS)
    const release = hold()
    const { unmount } = render(<UpdateProgress flow={flow({ heldForText: true })} />)
    expect(screen.getByRole('status')).toHaveTextContent('Version v1.141 is ready. The app closes to install it once your changes to plan.md are saved or discarded.')
    expect(screen.queryByText(/Installing version/)).toBeNull()
    unmount()
    release()
    inWindow(LINUX, false)
    render(<UpdateProgress flow={flow({ heldForText: true })} />)
    expect(screen.getByRole('status')).toHaveTextContent('Version v1.141 is ready. It installs once the changes open in the app\'s window are saved or discarded.')
  })

  it('says installing as before when nothing holds it', () => {
    render(<UpdateProgress flow={flow({})} />)
    expect(screen.getByText('Installing version v1.141')).toBeInTheDocument()
  })
})
