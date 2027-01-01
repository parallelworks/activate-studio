import { describe, expect, it } from 'vitest'
import type { PublicLibrary } from '../src/api'
import { libraryAccess, libraryName, readOnlyHint } from '../src/components/LibraryScope'
import { libraryReadOnlyText } from '../src/components/LibrarySwitch'
import { detailsAccess } from '../src/components/LibraryDetails'

// A library whose folder a sync holds (found empty and another than the
// one indexed, or not there at all) is not called Read only: the card, the
// switcher and the Library page's notices say what it is, with the hold's
// sentence (PublicLibrary.heldWhy) where they give a reason.

const caps = { index: true, fullText: true, vectors: false }
const MAIN_WHY = '/home/u/Notes is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Update index to use the folder as it is.'
const DRIVE_WHY = '/media/drive is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is.'
const MAIN: PublicLibrary = { id: 'kb', label: 'My library', primary: true, writable: false, pinned: true, source: true, caps,
  sourceRoot: '/home/u/Notes', empty: '/home/u/Notes', emptyOther: true, heldWhy: MAIN_WHY }
const DRIVE: PublicLibrary = { id: 'drive', label: 'Drive', primary: false, writable: false, pinned: false, source: true, caps,
  sourceRoot: '/media/drive', empty: '/media/drive', emptyOther: true, heldWhy: DRIVE_WHY, writeChoice: { on: true, why: DRIVE_WHY } }
const GONE: PublicLibrary = { ...MAIN, empty: undefined, emptyOther: undefined, heldWhy: undefined, missing: '/home/u/Notes' }

describe('a library whose folder is held', () => {
  it('says Folder empty or Folder not found where it said Read only', () => {
    expect(libraryAccess(MAIN)).toBe('Folder empty')
    expect(libraryAccess(DRIVE)).toBe('Folder empty')
    expect(libraryAccess(GONE)).toBe('Folder not found')
    expect(libraryName(MAIN)).toBe('My library · Folder empty')
  })
  it('a folder found empty where writes go on (which folder it is is not known) stays as it was', () => {
    expect(libraryAccess({ ...DRIVE, writable: true, emptyOther: false, heldWhy: undefined })).toBe('Read and write')
  })
  it('the switcher gives the hold\'s sentence for the main library too', () => {
    expect(readOnlyHint(MAIN)).toBe(MAIN_WHY)
    expect(readOnlyHint(DRIVE)).toBe(DRIVE_WHY)
    expect(readOnlyHint(GONE)).toMatch(/^Its folder, \/home\/u\/Notes, is not there now: .+ or choose another with Change folder\.$/)
  })
  it('the Library page\'s notice on Add and the other changes gives it, not "is read only"', () => {
    expect(libraryReadOnlyText([MAIN, DRIVE], 'drive')).toBe(DRIVE_WHY)
    expect(libraryReadOnlyText([MAIN, DRIVE], 'kb')).toBe(MAIN_WHY)
    expect(libraryReadOnlyText([GONE], 'kb')).toMatch(/^Its folder, \/home\/u\/Notes, is not there now/)
    expect(libraryReadOnlyText([{ ...DRIVE, empty: undefined, emptyOther: undefined, heldWhy: undefined, writeChoice: undefined }], 'drive')).toBe('Drive is read only')
    expect(libraryReadOnlyText([{ ...MAIN, empty: undefined, heldWhy: undefined, readOnlyWhy: 'Only administrators change it.' }], 'kb')).toBe('Only administrators change it.')
  })
  it('Details says folder empty or folder not found after the kind, not read only', () => {
    expect(detailsAccess({ writable: false }, DRIVE)).toBe(', folder empty')
    expect(detailsAccess({ writable: false, missing: '/home/u/Notes' }, MAIN)).toBe(', folder not found')
    expect(detailsAccess({ writable: false }, { ...DRIVE, heldWhy: undefined })).toBe(', read only')
    expect(detailsAccess({ writable: true }, undefined)).toBe(', read and write')
  })
})
