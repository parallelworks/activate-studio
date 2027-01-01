import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

// #1260: where the runtime's locale is POSIX (WebKitGTK under LANG=C.UTF-8),
// its default collator is en-US-u-va-posix, in code-point order: case counts
// there, so a search typed in lowercase missed a capitalized label in every
// picker. Node's own collator never does this, so the runtime's default is
// stood in for: asked for no locale, it says POSIX and compares code points.
const { Real } = vi.hoisted(() => {
  const Real = Intl.Collator
  class PosixDefault {
    private readonly posix: boolean
    private readonly real: Intl.Collator
    constructor(locales?: string | string[], options?: Intl.CollatorOptions) {
      this.posix = locales === undefined
      this.real = new Real(this.posix ? 'en-US' : locales, options)
    }
    compare = (a: string, b: string) => this.posix ? (a < b ? -1 : a > b ? 1 : 0) : this.real.compare(a, b)
    resolvedOptions() {
      const o = this.real.resolvedOptions()
      return this.posix ? { ...o, locale: 'en-US-u-va-posix' } : o
    }
  }
  Intl.Collator = PosixDefault as unknown as typeof Intl.Collator
  return { Real }
})

import { Combobox } from '@parallelworks/ui'

afterAll(() => { Intl.Collator = Real })

// The list shows the rows that fit, and jsdom measures everything as zero.
const sizes = ['offsetHeight', 'clientHeight', 'offsetWidth', 'clientWidth'] as const
const rect = Element.prototype.getBoundingClientRect
beforeEach(() => {
  for (const k of sizes) Object.defineProperty(HTMLElement.prototype, k, { configurable: true, get: () => 400 })
  Element.prototype.getBoundingClientRect = () => ({ x: 0, y: 0, top: 0, left: 0, width: 400, height: 400, right: 400, bottom: 400, toJSON() {} }) as DOMRect
})
afterEach(() => {
  Element.prototype.getBoundingClientRect = rect
  for (const k of sizes) delete (HTMLElement.prototype as unknown as Record<string, unknown>)[k]
})

describe('picker search where the locale is POSIX', () => {
  it('stands in for the POSIX collator, case and all', () => {
    expect(new Intl.Collator().resolvedOptions().locale).toBe('en-US-u-va-posix')
    expect(new Intl.Collator(undefined, { sensitivity: 'base' }).compare('Code', 'code')).not.toBe(0)
  })

  it('finds a capitalized label from a search typed in lowercase', async () => {
    render(<Combobox aria-label="Model" value={null} onValueChange={() => {}} items={[
      { label: 'Code Group on cluster-a', items: [{ value: 'org:one', label: 'Shared model' }] },
      { value: 'mock-model', label: 'mock-model' },
    ]} />)
    const u = userEvent.setup()
    const field = screen.getByRole('combobox', { name: 'Model' })
    await u.click(field)
    const listed = async (query: string) => {
      await u.clear(field)
      await u.type(field, query)
      return within(screen.getByRole('listbox')).queryAllByRole('option').map(o => o.textContent)
    }
    // Typed as it is written, the search finds it either way.
    expect(await listed('mock')).toEqual([expect.stringContaining('mock-model')])
    expect(await listed('Code Group')).toEqual([expect.stringContaining('Shared model')])
    // Typed in lowercase, it missed the group under the POSIX collator.
    expect(await listed('code group')).toEqual([expect.stringContaining('Shared model')])
    expect(await listed('shared')).toEqual([expect.stringContaining('Shared model')])
  })
})
