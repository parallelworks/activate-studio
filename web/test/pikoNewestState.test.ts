import { describe, expect, it } from 'vitest'
import { newestState } from '../src/pwcode/newestState'

// newestState: the newer of the feed's newest state frame and the session
// as read decides the mode, model and effort shown.
const key = 'studio\ns1'
const frame = (seq: number, permissionMode: string, more = {}) => ({ key, seq, state: { permissionMode, model: 'm1', effort: 'high', name: 'notes', ...more } })

describe('the state a piko session shows', () => {
  it('takes a frame newer than the read, and the read where it counts the frame or more', () => {
    const live = { permissionMode: 'plan', model: 'm1', effort: 'high' }
    expect(newestState(live, frame(7, 'auto'), key, { lastSeq: 6, permissionMode: 'read-only', model: 'm1', effort: 'high' })?.permissionMode).toBe('auto')
    expect(newestState(live, frame(7, 'auto'), key, { lastSeq: 7, permissionMode: 'auto', model: 'm1', effort: 'high' })?.permissionMode).toBe('auto')
    expect(newestState(live, frame(7, 'auto'), key, { lastSeq: 9, permissionMode: 'accept-edits', model: 'm1', effort: 'high' })?.permissionMode).toBe('accept-edits')
  })

  it('carries the model and effort with the mode, and keeps the rest of the state', () => {
    const got = newestState(null, frame(4, 'auto'), key, { lastSeq: 9, permissionMode: 'auto', model: 'm2', effort: 'low' })
    expect(got).toMatchObject({ permissionMode: 'auto', model: 'm2', effort: 'low', name: 'notes' })
    expect(newestState(null, frame(12, 'auto', { model: 'm3', effort: 'max' }), key, { lastSeq: 9, permissionMode: 'auto', model: 'm2', effort: 'low' }))
      .toMatchObject({ model: 'm3', effort: 'max' })
  })

  it('does not use a frame kept for another session', () => {
    const live = { permissionMode: 'accept-edits', model: 'm1' }
    expect(newestState(live, { ...frame(1000, 'auto'), key: 'studio\ns0' }, key, { lastSeq: 3, permissionMode: 'read-only', model: 'm1' })?.permissionMode).toBe('read-only')
    expect(newestState(live, { ...frame(1000, 'auto'), key: 'studio\ns0' }, key, undefined)).toBe(live)
  })

  it('goes by the frame, or the package, where a read gives no lastSeq', () => {
    const live = { permissionMode: 'accept-edits' }
    expect(newestState(live, frame(4, 'auto'), key, { permissionMode: 'read-only' })?.permissionMode).toBe('auto')
    expect(newestState(live, null, key, { permissionMode: 'read-only' })).toBe(live)
    expect(newestState(null, null, key, undefined)).toBeNull()
  })
})
