import { describe, expect, it } from 'vitest'
import { holdUnsaved } from '../src/unsaved'

// The desktop window asks the page, before it shows its own page during a
// Restart, whether text being edited is not saved.
describe('window.__studioUnsaved', () => {
  it('says whether an edit is not saved', () => {
    expect(window.__studioUnsaved?.()).toBe(false)
    const release = holdUnsaved({ path: 'notes/a.md', ask: () => {} })
    expect(window.__studioUnsaved?.()).toBe(true)
    release()
    expect(window.__studioUnsaved?.()).toBe(false)
  })
})
