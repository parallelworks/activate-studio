import { beforeAll, describe, expect, it } from 'vitest'

// The sidebar's sync row says there is no index where there is none, in
// place of a sync that found nothing to do.
describe('the sync row', () => {
  let syncedLine: (iso: string | null, indexed?: boolean) => string
  beforeAll(async () => { ({ syncedLine } = await import('../src/components/StatusFooter')) }, 60_000)

  it('says Not indexed yet with no index, whenever the last sync was', () => {
    expect(syncedLine(new Date(Date.now() - 2000).toISOString(), false)).toBe('Not indexed yet')
    expect(syncedLine(null, false)).toBe('Not indexed yet')
  })

  it('says when the last sync finished with an index, or before the status says', () => {
    expect(syncedLine(new Date(Date.now() - 120_000).toISOString(), true)).toBe('Synced 2m ago')
    expect(syncedLine(new Date(Date.now() - 120_000).toISOString())).toBe('Synced 2m ago')
    expect(syncedLine(null, true)).toBe('Sync pending')
  })

  it('in the Status panel\'s Libraries card too', async () => {
    const { librariesSummary } = await import('../src/components/StatusPanel')
    const at = new Date(Date.now() - 2000).toISOString()
    expect(librariesSummary([], { indexed: false, lastSweepAt: at } as never).text).toBe('not indexed yet')
    expect(librariesSummary([], { indexed: true, lastSweepAt: at } as never).text).toMatch(/^synced /)
  })
})
