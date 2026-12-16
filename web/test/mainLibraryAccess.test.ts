import { describe, expect, it } from 'vitest'
import { mainLibraryAccess, mainLibrarySettings, type MainLibraryAccess } from '../src/mainLibraryAccess'

describe('who may change the main library', () => {
  it('is everyone who signs in by default', () => {
    expect(mainLibraryAccess({})).toBe('write')
    expect(mainLibraryAccess({ mainLibraryAdders: 'everyone', mainLibraryEditors: 'everyone' })).toBe('write')
  })
  it('is adding only where the administrators alone change it', () => {
    expect(mainLibraryAccess({ mainLibraryEditors: 'admins' })).toBe('add')
  })
  it('is read only where the administrators alone add, whatever editors says', () => {
    expect(mainLibraryAccess({ mainLibraryAdders: 'admins' })).toBe('admins')
    expect(mainLibraryAccess({ mainLibraryAdders: 'admins', mainLibraryEditors: 'everyone' })).toBe('admins')
  })
  it('saves each choice as the two settings that read back as it', () => {
    for (const v of ['write', 'add', 'admins'] as MainLibraryAccess[]) {
      expect(mainLibraryAccess(mainLibrarySettings(v))).toBe(v)
    }
    expect(mainLibrarySettings('add')).toEqual({ mainLibraryAdders: 'everyone', mainLibraryEditors: 'admins' })
  })
})
