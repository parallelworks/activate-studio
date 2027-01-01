import { describe, expect, it } from 'vitest'
import { revealLabel } from '../src/components/IndexActivity'

describe('the index log button that shows the log in its folder', () => {
  it('names Explorer for a Windows path and the Finder otherwise', () => {
    expect(revealLabel('C:\\Users\\me\\AppData\\Local\\ACTIVATE Studio\\logs\\index.log')).toBe('Show in Explorer')
    expect(revealLabel('D:/studio/logs/index.log')).toBe('Show in Explorer')
    expect(revealLabel('\\\\server\\share\\logs\\index.log')).toBe('Show in Explorer')
    expect(revealLabel('/Users/me/Library/Application Support/ACTIVATE Studio/logs/index.log')).toBe('Show in Finder')
    expect(revealLabel(undefined)).toBe('Show in Finder')
  })
})
