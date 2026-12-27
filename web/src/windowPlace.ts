/**
 * Where the page is, for the app's window on Windows. An update there is put
 * in place once the server has exited for it and the window has quit, with
 * no word from the page, so the page tells the window its place as it moves,
 * as Reopen on Linux and macOS gives it at the moment it is asked
 * (nativeShell.reopenApp). The window holds it in memory only and writes it
 * as it quits for the update; the window that opens after opens there, for
 * the same person only (lastLocation.takeReopenPlace).
 *
 * The page moves by pushState and replaceState as well as by its hash, and
 * those fire no event, so both are followed. Nothing is told until the page
 * knows who it is for; a page that loads clears what the window held, which
 * may have been someone else's, and signing out clears it.
 */
import { pagePerson } from './keptByPerson'
import { reopenPlaceOf } from './lastLocation'
import { tellPlace } from './nativeShell'

/** The last place told, so a move that changes nothing tells nothing. */
let told: string | null = null

function tell(place: string, by: string): void {
  const key = `${place}\n${by}`
  if (key === told) return
  told = key
  tellPlace(place, by)
}

/** Tells the window where the page is now, once the page knows who for. */
export function tellWindowPlace(): void {
  const by = pagePerson()
  if (by === undefined) return
  tell(reopenPlaceOf(location.hash), by)
}

/** The person signs out: the window holds no place of theirs. */
export function forgetWindowPlace(): void { tell('', '') }

const FOLLOWED = Symbol.for('studio.windowPlace.followed')

/** As the page loads: clears what the window held, then tells each move. */
export function tellWindowPlaceChanges(): void {
  told = null
  forgetWindowPlace()
  window.addEventListener('hashchange', tellWindowPlace)
  window.addEventListener('popstate', tellWindowPlace)
  const h = history as History & { [FOLLOWED]?: true }
  if (h[FOLLOWED]) return
  h[FOLLOWED] = true
  for (const k of ['pushState', 'replaceState'] as const) {
    const own = h[k]
    h[k] = function (this: History, ...args: Parameters<History['pushState']>) {
      own.apply(this, args)
      tellWindowPlace()
    }
  }
}
