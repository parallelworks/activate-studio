import { afterEach, describe, expect, it, vi } from 'vitest'

// The Assistant's allocation picker, shown beside an organization's shared
// model (#1228): the allocations AI usage can bill, one it cannot listed
// but not chosen, with why.
describe('the chat adapter lists allocations', () => {
  afterEach(() => vi.unstubAllGlobals())
  it('keeps those that bill AI and marks the ones that cannot', async () => {
    const calls: string[] = []
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      calls.push(url)
      return {
        ok: true,
        json: async () => ({
          allocations: [
            { name: 'lab-ai', total: 500, used: 20, allowed: ['ai'] },
            { name: 'spent', total: 10, used: 10, usable: false, unusableReason: 'budget-spent' },
            { name: 'cpu-only', total: 100, allowed: ['compute'] },
            { name: 'group', total: 0, nonChargeable: true },
            { name: 'any', total: 50 },
          ],
        }),
      }
    }))
    const mod = await import('../src/adapter')
    const adapter = mod.createStudioAdapter()
    const list = await adapter.allocations!.list()
    expect(calls).toEqual(['/api/chat/allocations'])
    expect(list).toEqual([
      { name: 'lab-ai', total: 500, used: 20, disabled: false },
      { name: 'spent', total: 10, used: 10, description: 'Budget used up', disabled: true },
      { name: 'any', total: 50, disabled: false },
    ])
    // The first import of the adapter loads much of the app, slow on a busy full run.
  }, 30_000)
})
