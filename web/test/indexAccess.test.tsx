import { describe, expect, it } from 'vitest'
import { accessGaps, accessLine, bytes } from '../src/components/IndexAccess'

describe('the words for the index’s permissions', () => {
  it('words its counts', () => {
    expect(accessGaps({ folders: 4, open: 0, closed: 2, narrowed: 0, unlisted: 1, examples: ['a'] })).toEqual([
      expect.stringMatching(/2 folders of the index are kept/), expect.stringMatching(/own account cannot open 1 folder of the library.* For example: a\.$/),
    ])
    expect(accessLine(undefined)).toMatch(/no index yet/)
    expect(accessLine({ folders: 1, open: 1, closed: 0, narrowed: 0 })).toMatch(/1 folder of the index’s 1 is open .* closes it\./)
    expect(accessGaps({ folders: 4, open: 0, closed: 0, narrowed: 2, examples: [''] })).toEqual([expect.stringMatching(/2 folders .* keeps no access lists\. For example: the top folder\./)])
  })

  it('words sizes', () => {
    expect(bytes(undefined)).toBe('little')
    expect(bytes(512)).toBe('512 bytes')
    expect(bytes(3 * 1024 * 1024 * 1024)).toBe('3.0 GB')
    expect(bytes(42 * 1024 * 1024)).toBe('42 MB')
  })
})
