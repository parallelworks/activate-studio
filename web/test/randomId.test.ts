import { describe, expect, it } from 'vitest'
import { webcrypto } from 'node:crypto'
import { installRandomUUID } from '../src/randomId'

const v4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

// A page at a plain http address that is not localhost is no secure
// context: its crypto has getRandomValues and no randomUUID.
function insecureCrypto(): Crypto {
  return { getRandomValues: <T extends ArrayBufferView | null>(a: T) => webcrypto.getRandomValues(a as never) as T } as unknown as Crypto
}

describe('crypto.randomUUID on a page that is not a secure context', () => {
  it('is given, as version 4 UUIDs from getRandomValues, each one new', () => {
    const c = insecureCrypto()
    installRandomUUID(c)
    expect(typeof c.randomUUID).toBe('function')
    const seen = new Set<string>()
    for (let i = 0; i < 2000; i++) {
      const id = c.randomUUID()
      expect(id).toMatch(v4)
      seen.add(id)
    }
    expect(seen.size).toBe(2000)
  })

  it("leaves the browser's own where there is one", () => {
    const own = () => '00000000-0000-4000-8000-000000000000' as const
    const c = { ...insecureCrypto(), randomUUID: own } as unknown as Crypto
    installRandomUUID(c)
    expect(c.randomUUID).toBe(own)
  })

  it('does nothing where there is no crypto at all', () => {
    expect(() => installRandomUUID(undefined)).not.toThrow()
  })
})
