import type { IndexAccess, IndexAccessReport } from '../api'

/**
 * The words for the main library's index built so that each of its folders
 * opens to the same accounts as the folder it is of (index/access.go), which
 * the shared library's card offers as Who can open it (LibraryOpens).
 */

const n = (k: number, one: string, many = `${one}s`) => `${k.toLocaleString('en-US')} ${k === 1 ? one : many}`

/** What a check found, in a line. */
export function accessLine(r: IndexAccessReport | undefined): string {
  if (!r) return 'There is no index yet. It is built with the library’s permissions.'
  if (r.open === 0) return `None of the index’s ${n(r.folders, 'folder')} is open to an account its own folder in the library is closed to.`
  return `${n(r.open, 'folder')} of the index’s ${r.folders.toLocaleString('en-US')} ${r.open === 1 ? 'is' : 'are'} open to accounts the library’s own folder is closed to. Building it closes ${r.open === 1 ? 'it' : 'them'}.`
}

/** The folders whose access could not be carried over in full. */
export function accessGaps(r: IndexAccessReport | undefined): string[] {
  if (!r) return []
  const eg = r.examples?.length ? ` For example: ${r.examples.map(e => e || 'the top folder').join(', ')}.` : ''
  const out: string[] = []
  if (r.closed > 0) out.push(`${n(r.closed, 'folder')} of the index ${r.closed === 1 ? 'is' : 'are'} kept to the Studio’s account, since who may open the library’s own folder could not be read, or its access list is longer than the index’s file system takes.`)
  if (r.unlisted) out.push(`The Studio’s own account cannot open ${n(r.unlisted, 'folder')} of the library, so it cannot read ${r.unlisted === 1 ? 'it' : 'them'} again. ${r.unlisted === 1 ? 'It opens' : 'They open'} in the index once the Studio’s account is let in.`)
  if (r.narrowed > 0) out.push(`${n(r.narrowed, 'folder')} of the index let in fewer accounts than the library’s own, since the index’s file system keeps no access lists.`)
  if (out.length) out[out.length - 1] += eg
  return out
}

/** Bytes in words. */
export function bytes(b: number | undefined): string {
  if (!b) return 'little'
  const units = ['bytes', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (b >= 1024 && i < units.length - 1) { b /= 1024; i++ }
  return `${i === 0 ? b : b.toFixed(b < 10 ? 1 : 0)} ${units[i]}`
}

/** How this Studio is restarted, to use a choice saved: by itself, or by
 *  hand as the server says (the apps and the workflow's run loop restart it
 *  themselves; a workflow run from a container is started again there, a
 *  server started otherwise is stopped and started again). */
export function restartHow(restarts: boolean | undefined, by?: RestartBy): string {
  if (restarts) return 'The Studio restarts by itself once the index is built.'
  return `Restart the Studio to use it: ${restartByHand(by)}.`
}

/** How the server said it is restarted by hand (app.RestartBy). */
export type RestartBy = 'workflow' | 'server' | ''

/** The steps that restart it by hand, in a clause. */
export const restartByHand = (by?: RestartBy) => by === 'workflow' ? 'stop it and start it again from its workflow' : 'stop its server and start it again'

/** Until the next start: what is in use, and that nothing is synced. */
export function untilRestart(on: boolean, restarts: boolean | undefined, by?: RestartBy): string {
  return `${on ? 'It is on' : 'It is off'} from the next start. Until then the index in use stays as it is, closed to other accounts, and is not synced, so changes to the library are not in search. ${restartHow(restarts, by)}`
}

/** notKnownText says why it is not known, what was closed, and the way on. */
export function notKnownText(info: IndexAccess): string {
  const closed = info.closed?.length ? ` ${info.closed.length === 1 ? 'The index at' : 'The indexes at'} ${info.closed.join(', ')} ${info.closed.length === 1 ? 'is' : 'are'} closed to other accounts until then.` : ''
  const unread = info.unread ? ' As the setting itself cannot be read, an index in the folder chosen for it may be left: remove it by hand.' : ''
  return `Whether the shared library follows its folders’ permissions cannot be read, so only administrators can open it, and its index is not built or synced. Turning it off builds the index again without them and opens the library to everyone who signs in, as before.${closed}${unread} ${info.unknown ?? ''}`.trim()
}

/** otherText says a choice made for another main folder leaves it off here. */
export function otherText(o: { root: string; tree?: string }): string {
  return `The setting was made for ${o.root}, the main folder before, so it is off for this one.${o.tree ? ` That folder’s index at ${o.tree} stays closed to other accounts until it is the main folder again, or until you remove it.` : ''}`
}

/** offBuilds: turning it off builds the plain index, as it does where the
 *  one in use follows the permissions, or where which one is not known. */
export const offBuilds = (info: IndexAccess) => !!info.inUse || info.state === 'notKnown'

export const NEEDS_PLACE = 'With the folders’ permissions the index has a folder of its own, apart from the Studio’s other data. The index in use stays where it is until the new one is in use.'

export const MODES_ONLY = 'The library’s file system does not say whether its folders have access lists, so their modes are used as they are. If folders there are closed by a list, the index can let in people they do not. Check that before you use this.'
