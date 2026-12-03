import { toast } from '@parallelworks/ui'
import { api } from './api'

/**
 * Download from the Library's right-click menu. A file downloads as itself.
 * A folder downloads as a zip of what the Library shows in it, after the
 * server has said what the zip holds, so a folder too large to zip, or one
 * with no files, is a notice and not a saved file holding the error.
 */

/** What a folder's zip holds, as the server counts it. */
export interface FolderZip { name: string; files: number; bytes: number }

function sizeText(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`
  if (n < 1024 ** 3) return `${(n / 1024 / 1024).toFixed(1)} MB`
  return `${(n / 1024 ** 3).toFixed(2)} GB`
}

/** The notice when a folder's zip starts. */
export function zipNotice(z: FolderZip): string {
  return `Downloading ${z.name}: ${z.files} ${z.files === 1 ? 'file' : 'files'}, ${sizeText(z.bytes)}.`
}

/** Marks a link the page made to save a file the Studio has already
 *  answered for, which guardApiLinks lets through. */
const CHECKED = 'data-studio-save'

/** Starts a download of a path on the Studio by a link with a download
 *  attribute. A browser keeps it with its downloads, the macOS window saves
 *  it to Downloads, and the Linux and Windows window fetches it into
 *  Downloads and reports where it went. */
export function saveFromStudio(url: string, name: string): void {
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.setAttribute(CHECKED, '')
  document.body.appendChild(a)
  a.click()
  a.remove()
}

/** The largest download held in the page before it is saved; a larger one
 *  is left to the browser, which streams it to disk. Every file from
 *  another system is under this (the Studio's 50 MB limit). */
export const IN_PAGE_MAX = 64 * 1024 * 1024

/** What the Studio said went wrong, from its JSON error or its status. */
async function refusal(res: Response): Promise<string> {
  const text = await res.text().catch(() => '')
  try {
    const body = JSON.parse(text) as { error?: unknown; detail?: unknown }
    const why = typeof body.error === 'string' ? body.error : typeof body.detail === 'string' ? body.detail : ''
    if (why) return why
  } catch { /* not JSON */ }
  return `the Studio answered ${res.status}`
}

export interface SaveOptions {
  /** Opens Transfers to copy the file, offered when the Studio says it is
   *  too large to download (413). */
  copyWithTransfers?: (() => void) | undefined
}

/**
 * Downloads a file from the Studio without leaving the app: the Studio is
 * asked first, so a refusal (a file over the size limit, one moved or
 * deleted, a library that is not reachable) is a notice in place, never a
 * page of JSON in the app's window, which an installed app has no Back
 * button to leave. A file the page can hold is saved from what it fetched;
 * a larger one is fetched again by the browser, which streams it.
 * Answers whether it saved.
 */
export async function saveChecked(url: string, name: string, opts: SaveOptions = {}): Promise<boolean> {
  const stop = new AbortController()
  let res: Response
  try {
    res = await fetch(url, { signal: stop.signal, credentials: 'same-origin' })
  } catch (e) {
    toast.error(`Could not download ${name}: ${(e as Error).message}`)
    return false
  }
  if (!res.ok) {
    const why = await refusal(res)
    const copy = res.status === 413 ? opts.copyWithTransfers : undefined
    toast.error(`Could not download ${name}: ${why}`, copy ? { action: { label: 'Copy with Transfers', onClick: copy }, timeout: false } : undefined)
    return false
  }
  const length = res.headers.get('Content-Length')
  if (length !== null && Number(length) <= IN_PAGE_MAX) {
    let blob: Blob
    try {
      blob = await res.blob()
    } catch (e) {
      toast.error(`Could not download ${name}: ${(e as Error).message}`)
      return false
    }
    const href = URL.createObjectURL(blob)
    saveFromStudio(href, name)
    setTimeout(() => URL.revokeObjectURL(href), 60_000)
    return true
  }
  stop.abort()
  saveFromStudio(url, name)
  return true
}

/** Downloads a library file, or a folder as a zip. shown is the path as
 *  the person reads it (libraryPath.ts), which messages name it by. */
export async function downloadPath(path: string, isDir: boolean, shown = path, opts: SaveOptions = {}): Promise<void> {
  const name = shown.split('/').filter(Boolean).pop() || 'library'
  if (!isDir) {
    await saveChecked(api.downloadUrl(path), name, opts)
    return
  }
  const url = `${api.downloadUrl(path)}&folder=1`
  const zip = await listed(name, () => fetch(`${url}&check=1`), opts)
  if (!zip) return
  if (!zip.files) {
    toast.error(`${name} has no files to download.`)
    return
  }
  saveFromStudio(url, zip.name)
  toast.success(zipNotice(zip))
}

/** What the Studio said a download would hold, or null after a notice of
 *  why it will not: one over the size limit (413) offers Transfers. */
async function listed<T extends FolderZip>(name: string, ask: () => Promise<Response>, opts: SaveOptions): Promise<T | null> {
  let res: Response
  try {
    res = await ask()
  } catch (e) {
    toast.error(`Could not download ${name}: ${(e as Error).message}`)
    return null
  }
  if (!res.ok) {
    const copy = res.status === 413 ? opts.copyWithTransfers : undefined
    const text = `Could not download ${name}: ${await refusal(res)}`
    if (copy) toast.error(text, { action: { label: 'Copy with Transfers', onClick: copy }, timeout: false })
    else toast.error(text)
    return null
  }
  const body = await res.json().catch(() => null) as T | null
  if (!body) toast.error(`Could not download ${name}: the Studio's answer could not be read`)
  return body
}

/** What a download of picked items holds: an id to download the zip by,
 *  or, for one file alone, file, which downloads as itself. */
interface PickedZip extends FolderZip { id?: string; file?: boolean }

/**
 * Downloads what is picked in the Library: one file as itself, anything
 * else (a folder, or several items) as one zip the Studio streams, after
 * it has said what the zip holds. The Studio reads each item as the person
 * reads it, and refuses a zip over its limits, which offers Transfers.
 */
export async function downloadItems(paths: string[], shown: (path: string) => string, opts: SaveOptions = {}): Promise<void> {
  if (!paths.length) return
  const one = shown(paths[0]).split('/').filter(Boolean).pop() || 'library'
  const name = paths.length === 1 ? one : `${paths.length} items`
  const zip = await listed<PickedZip>(name, () => api.listDownload(paths), opts)
  if (!zip) return
  if (zip.file) {
    await saveChecked(api.downloadUrl(paths[0]), one, opts)
    return
  }
  if (!zip.files || !zip.id) {
    toast.error(paths.length === 1 ? `${name} has no files to download.` : 'The items picked have no files to download.')
    return
  }
  saveFromStudio(`/api/kb/download-items/${encodeURIComponent(zip.id)}`, zip.name)
  toast.success(zipNotice(zip))
}

/** The name a link to the Studio saves under: its download attribute, the
 *  file its path query names, else its last segment. */
function linkName(a: HTMLAnchorElement, u: URL): string {
  const named = a.getAttribute('download')
  if (named) return named
  const path = u.searchParams.get('path')
  const last = (path ?? u.pathname).split('/').filter(Boolean).pop()
  return last ? decodeURIComponent(last) : 'download'
}

/**
 * Keeps the app on its page when a link to the Studio's API is followed
 * in it: a download, an original, an export, from the app or from a
 * package's component. The link runs as saveChecked, so an error is a
 * notice and the file is saved where it comes. A link that opens in
 * another tab or window, or one a component or the desktop window has
 * already taken, is left alone. Returns a function that stops it.
 */
export function guardApiLinks(): () => void {
  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const a = (e.target as Element | null)?.closest?.('a[href]') as HTMLAnchorElement | null
    if (!a || a.hasAttribute(CHECKED)) return
    const target = a.getAttribute('target')
    if (target && target !== '_self') return
    let u: URL
    try { u = new URL(a.href, location.href) } catch { return }
    if (u.origin !== location.origin || !u.pathname.startsWith('/api/')) return
    e.preventDefault()
    void saveChecked(u.href, linkName(a, u))
  }
  // After the page's own handlers and the desktop window's, which take a
  // link first and mark it handled.
  window.addEventListener('click', onClick)
  return () => window.removeEventListener('click', onClick)
}
