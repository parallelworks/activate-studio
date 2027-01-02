import { withLibrary } from './api'
import { failure } from './requestErrors'
import { OWN_REQUEST } from './ownRequest'

/**
 * The remaining pages of a long scanned document, read when a person asks
 * (GET, POST and DELETE /api/pages/read, server-go/internal/kb/pagesread.go):
 * the Studio reads one file at a time, a few pages at a time, at a low
 * priority, and adds their text to the file's indexed text.
 */

/** What the reader does with one file. */
export interface PagesState {
  /** The file waits or is read; reading: it is read now. */
  asked: boolean
  reading: boolean
  /** How many files are read before it. */
  ahead: number
  /** Pages read since it was asked, and pages left, once a batch has said. */
  read?: number
  left?: number
  /** Why the reader waits: 'battery', 'building'. */
  waiting?: string
  /** This computer's pace, 0 before any page. */
  secondsPerPage: number
  /** How its last ask ended, where that is kept. */
  ended?: { why: string; failed?: number; again?: number; at: string }
}

export interface PagesReadAnswer {
  state: PagesState
  /** The person may ask for the pages (the right to have the library indexed), and why not. */
  may: boolean
  mayWhy: string | null
  /** Why the pages cannot be read now, with where to change it (OCR off, no tesseract); null where they can. */
  off?: string | null
  /** The pages a press would read: those of the page and time limits, and failed ones. */
  readable: number
}

/** The path the file view follows of a file. */
export const pagesReadPath = (path: string) => withLibrary(`/api/pages/read?path=${encodeURIComponent(path)}`)

async function send(method: 'POST' | 'DELETE', path: string): Promise<PagesReadAnswer> {
  const url = withLibrary(`/api/pages/read?path=${encodeURIComponent(path)}`, method)
  const res = await fetch(url, method === 'POST'
    ? { method, headers: { ...OWN_REQUEST, 'Content-Type': 'application/json' }, body: JSON.stringify({ failed: true }) }
    : { method, headers: OWN_REQUEST })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw failure(res.status, data, url)
  return data as PagesReadAnswer
}

/** A person's press: the remaining pages, and each failed page once more. */
export const askPages = (path: string) => send('POST', path)
/** Stop: what was read is kept. */
export const stopPages = (path: string) => send('DELETE', path)

/** About how long n pages take at a pace, in words; '' before any pace. */
export function pagesTime(n: number, secondsPerPage: number): string {
  if (!(secondsPerPage > 0) || n <= 0) return ''
  const s = n * secondsPerPage
  if (s < 90) return 'about a minute'
  const m = Math.round(s / 60)
  if (m < 90) return `about ${m} minutes`
  const h = Math.round(m / 6) / 10
  return `about ${h} hours`
}

/** What the file view says of the reader's state, '' for nothing. */
export function pagesSaid(s: PagesState): string {
  if (s.asked) {
    if (s.waiting === 'battery') return 'Waiting while this computer runs on battery.'
    if (s.waiting === 'building') return 'Waiting while the library builds.'
    if (!s.reading) return s.ahead > 0 ? `Waiting for ${s.ahead === 1 ? 'one file' : `${s.ahead} files`} to be read first.` : 'Starting to read the remaining pages.'
    if (s.left === undefined) return 'Reading the remaining pages.'
    const time = pagesTime(s.left, s.secondsPerPage)
    return `Reading the remaining pages: ${s.read ?? 0} read, ${s.left} left${time ? `, ${time}` : ''}.`
  }
  const e = s.ended
  if (!e) return ''
  const why = e.why.charAt(0).toUpperCase() + e.why.slice(1)
  const n = e.again ?? 0
  if (n > 0) return `${why}. ${n === 1 ? 'One page' : `${n} pages`} failed again; a new press tries ${n === 1 ? 'it' : 'them'} once more.`
  return `${why}.`
}
