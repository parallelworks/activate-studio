import { afterEach, describe, expect, it } from 'vitest'
import { DEFAULT_START_MODE, firstMessageStart, forgetStarts, modeOf, setDeployedMode, setMachineLimits, setMode, setStart, startModeWithin } from '../src/pwcode/newChatStart'

const ALL = ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan']
const own = (remoteMaxPermissionMode?: string, permissionModes: string[] | undefined = ALL) => setMachineLimits([{ id: 'studio', remoteMaxPermissionMode, permissionModes }])

afterEach(() => { forgetStarts() })

describe('the mode a new piko chat starts in', () => {
  it('is auto where nothing is picked', () => {
    expect(DEFAULT_START_MODE).toBe('auto')
  })

  it('shows auto while the machine\'s limits are not known, and leaves the mode to the server', () => {
    expect(modeOf(null)).toBe('auto')
    expect(firstMessageStart(null)).toEqual({})
    // A pick waits for them too.
    setMode(null, 'bypass-permissions')
    expect(modeOf(null)).toBe('auto')
    expect(firstMessageStart('c1').pwcodeMode).toBeUndefined()
  })

  it.each([
    ['auto', 'auto'],
    ['accept-edits', 'accept-edits'],
    ['read-only', 'read-only'],
    // Bypass stays a mode the person picks, even where the machine takes it.
    ['bypass-permissions', 'auto'],
    // pw code's own ceiling where the machine names none.
    [undefined, 'accept-edits'],
    // A ceiling the Studio does not know allows read-only, as the server holds it.
    ['plan', 'read-only'],
    ['something-new', 'read-only'],
  ])('under a ceiling of %s is %s', (ceiling, want) => {
    own(ceiling)
    expect(modeOf(null)).toBe(want)
    expect(firstMessageStart(null)).toEqual({ pwcodeMode: want })
  })

  it('takes a record of the Studio\'s own machine that names no limits for one not read yet, not for an old piko', () => {
    own('auto')
    setMachineLimits([{ id: 'studio' }])
    expect(modeOf(null)).toBe('auto')
    expect(firstMessageStart(null)).toEqual({})
    setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: null, permissionModes: [] }])
    expect(firstMessageStart(null)).toEqual({})
    // Another machine that names none is an older pw, held by its own rule.
    setMachineLimits([{ id: 'm2' }])
    setStart(null, { machine: { id: 'm2' } })
    expect(modeOf(null)).toBe('accept-edits')
  })

  it('is accept-edits on a piko too old for auto', () => {
    setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: 'bypass-permissions' }])
    expect(modeOf(null)).toBe('accept-edits')
    own('bypass-permissions', ['read-only', 'accept-edits', 'bypass-permissions'])
    expect(modeOf(null)).toBe('accept-edits')
  })

  it('is the one Settings names, held to the ceiling', () => {
    setDeployedMode('read-only')
    own('bypass-permissions')
    expect(modeOf(null)).toBe('read-only')
    setDeployedMode('auto')
    own('accept-edits')
    expect(modeOf(null)).toBe('accept-edits')
    // Settings' plan holds on the Studio's own machine, where the server
    // gives it; another machine starts read-only.
    setDeployedMode('plan')
    expect(modeOf(null)).toBe('plan')
    expect(firstMessageStart(null)).toEqual({})
    setMachineLimits([{ id: 'm2', remoteMaxPermissionMode: 'auto', permissionModes: ALL }])
    setStart(null, { machine: { id: 'm2' } })
    expect(modeOf(null)).toBe('read-only')
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMode: 'read-only', pwcodeMachine: 'm2' })
  })

  it('is the person\'s pick over Settings, bypass too where the machine takes it, held to the ceiling', () => {
    setDeployedMode('read-only')
    own('bypass-permissions')
    setMode(null, 'bypass-permissions')
    expect(modeOf(null)).toBe('bypass-permissions')
    setMode(null, 'accept-edits')
    expect(modeOf(null)).toBe('accept-edits')
    setMode(null, 'auto')
    own('accept-edits')
    expect(modeOf(null)).toBe('accept-edits')
    // Kept for the chat it was picked in, which a new chat does not take.
    expect(firstMessageStart('c7')).toEqual({ pwcodeMode: 'accept-edits' })
    expect(modeOf(null)).toBe('read-only')
  })

  it("is plan where the person picked it on the Studio's own machine, and the first message says so", () => {
    own('auto')
    setMode(null, 'plan')
    expect(modeOf(null)).toBe('plan')
    // It goes with the first message: the server starts the session in plan.
    expect(firstMessageStart('c8')).toEqual({ pwcodeMode: 'plan' })
    // Picked on another machine, which takes no plan from the Studio: read-only.
    setMachineLimits([{ id: 'm2', remoteMaxPermissionMode: 'auto', permissionModes: ALL }])
    setStart(null, { machine: { id: 'm2' } })
    setMode(null, 'plan')
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMode: 'read-only', pwcodeMachine: 'm2' })
  })

  it.each(['read-only', 'plan', 'accept-edits', 'auto'])('is %s where the person picked it and piko is silent at a later listing', (picked) => {
    own('auto')
    setMode(null, picked)
    expect(modeOf(null)).toBe(picked)
    // piko slow for a moment: a listing with neither field.
    setMachineLimits([{ id: 'studio' }])
    expect(modeOf(null)).toBe(picked)
    expect(firstMessageStart('c9')).toEqual({ pwcodeMode: picked })
  })

  it('keeps a pick held to what the machine took when piko is silent at a later listing', () => {
    // An older piko with no auto: auto picked is accept-edits, and stays so.
    own('auto', ['read-only', 'accept-edits', 'bypass-permissions'])
    setMode(null, 'auto')
    expect(modeOf(null)).toBe('accept-edits')
    setMachineLimits([{ id: 'studio' }])
    expect(modeOf(null)).toBe('accept-edits')
    expect(firstMessageStart('c10')).toEqual({ pwcodeMode: 'accept-edits' })
  })

  it('keeps a narrow pick on another machine before its limits are known', () => {
    setStart(null, { machine: { id: 'm2' } })
    setMode(null, 'read-only')
    expect(modeOf(null)).toBe('read-only')
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMode: 'read-only', pwcodeMachine: 'm2' })
    setStart(null, { machine: { id: 'm2' } })
    setMode(null, 'plan')
    expect(firstMessageStart(null)).toMatchObject({ pwcodeMode: 'read-only', pwcodeMachine: 'm2' })
  })

  it('lets bypass wait for the limits, and falls to the default without them', () => {
    own('bypass-permissions')
    setMode(null, 'bypass-permissions')
    expect(modeOf(null)).toBe('bypass-permissions')
    setMachineLimits([{ id: 'studio' }])
    expect(modeOf(null)).toBe('auto')
    expect(firstMessageStart('c11').pwcodeMode).toBeUndefined()
  })

  it('is never wider than asked', () => {
    for (const ceiling of ['read-only', 'accept-edits', 'auto', 'bypass-permissions']) {
      for (const wanted of ['read-only', 'accept-edits', 'auto']) {
        const got = startModeWithin(wanted, { ceiling, accepted: ALL })
        expect(['read-only', 'accept-edits', 'auto'].indexOf(got)).toBeLessThanOrEqual(['read-only', 'accept-edits', 'auto'].indexOf(wanted))
      }
    }
  })
})
