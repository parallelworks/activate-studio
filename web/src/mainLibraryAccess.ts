/** Who may change the main library of a Studio people sign in to, as one
 *  choice over two settings: mainLibraryAdders (who adds new files and
 *  folders) and mainLibraryEditors (who, of those, changes what is there).
 *  write: everyone who signs in; add: everyone adds and administrators
 *  change; admins: read only for everyone else. */
export type MainLibraryAccess = 'write' | 'add' | 'admins'

export interface MainLibrarySettings {
  mainLibraryAdders?: 'everyone' | 'admins'
  mainLibraryEditors?: 'everyone' | 'admins'
}

/** The choice the two settings make; with neither set, write. */
export function mainLibraryAccess(e: MainLibrarySettings): MainLibraryAccess {
  if (e.mainLibraryAdders === 'admins') return 'admins'
  return e.mainLibraryEditors === 'admins' ? 'add' : 'write'
}

/** The two settings a choice saves. */
export function mainLibrarySettings(v: MainLibraryAccess): Required<MainLibrarySettings> {
  if (v === 'admins') return { mainLibraryAdders: 'admins', mainLibraryEditors: 'admins' }
  return { mainLibraryAdders: 'everyone', mainLibraryEditors: v === 'add' ? 'admins' : 'everyone' }
}
