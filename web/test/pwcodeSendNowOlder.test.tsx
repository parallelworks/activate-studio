import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { pwCode } from '../src/pwcode/api'
import { describeError } from '../src/pwcode/describeError'
import { sendNowProps, useSendNowProps } from '../src/pwcode/session/sendNow'
import { noteMachineName } from '../src/pwcode/session/sendNowSupport'

// The client takes the page's fetch as it loads.
vi.hoisted(() => {
  const real = globalThis.fetch
  const current = ((...a: Parameters<typeof fetch>) => (globalThis.fetch === current ? real(...a) : globalThis.fetch(...a))) as typeof fetch
  globalThis.fetch = current
})

afterEach(() => { vi.unstubAllGlobals() })

const problem = (status: number, body: object) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/problem+json' } })
const machineAnswers = (status: number, body: object) => vi.stubGlobal('fetch', vi.fn(async () => problem(status, body)))
const offer = { available: true, sending: false, send: async () => {} }
const TOO_OLD = 'piko on cluster-a is too old for Send now. It reads your message after its current step.'

// A machine whose piko predates Send now has no route for it: it answers 404.
it('says in a sentence that piko on the machine is too old for Send now, and offers it there no more', async () => {
  noteMachineName('m1', 'cluster-a')
  const { result } = renderHook(() => useSendNowProps(offer, 'm1'))
  expect(result.current.onSendQueuedNow).toBeDefined()
  machineAnswers(404, { title: 'Not Found', status: 404, detail: 'no such route', code: 'not_found' })
  let refusal: unknown
  await act(async () => { refusal = await pwCode.sendDirectionNow('m1', 's1') })
  expect(describeError(refusal)).toBe(TOO_OLD)
  expect(result.current.onSendQueuedNow).toBeUndefined()
  // A subagent on that machine is not offered it either, and says the same.
  expect(sendNowProps(offer, 'm1').onSendQueuedNow).toBeUndefined()
  expect(describeError(await pwCode.sendSubagentDirectionNow('m1', 's1', 'a1'))).toBe(TOO_OLD)
  // Another machine still is.
  expect(sendNowProps(offer, 'm2').onSendQueuedNow).toBeDefined()
})

it('reads a session that is gone as gone, not as an old piko', async () => {
  machineAnswers(404, { title: 'Session not found', status: 404, detail: 'session s1 not found', code: 'session_not_found' })
  expect(describeError(await pwCode.sendDirectionNow('m3', 's1'))).toBe('session s1 not found')
  expect(sendNowProps(offer, 'm3').onSendQueuedNow).toBeDefined()
})
