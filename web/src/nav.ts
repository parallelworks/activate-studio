import type { Display } from './App'

/**
 * The library's location in the URL hash: #open=file:<path> for a file,
 * #open=workflow_dag:<name> for a DAG, with an optional &q=<query> after
 * a file so a link can land on a match. Paths are percent-encoded except
 * for their slashes, which keeps the hash readable.
 */
export function parseOpenHash(hash: string): Display | null {
  const m = /^#open=(file|workflow_dag):(.+?)(?:&q=([^&]*))?(?:&lib=([a-z0-9_-]+))?$/.exec(hash)
  if (!m) return null
  const target = decoded(m[2])
  if (target === null || !nameable(target)) return null
  if (m[1] === 'workflow_dag') return { kind: 'workflow_dag', target }
  const d: Display = { kind: 'file', target }
  const q = m[3] ? decoded(m[3]) : null
  if (q) d.q = q
  // Which library the path belongs to; absent means the primary.
  if (m[4]) d.lib = m[4]
  return d
}

function decoded(s: string): string | null {
  try { return decodeURIComponent(s) } catch { return null }
}

/** Whether a link's path could name a file: no control characters, and no
 *  bytes that were not text. A link made from something that is no path,
 *  such as an image's address read as base64, opened the viewer on garbage. */
export function nameable(path: string): boolean {
  // eslint-disable-next-line no-control-regex
  return !/[\u0000-\u001f\u007f-\u009f\ufffd]/.test(path)
}

/** A path as a link's hash holds it: percent-encoded but for "/", and the
 *  parentheses too, which encodeURIComponent leaves, so a link in a message
 *  ends where its path does (Markdown's and the Studio's readers). A query
 *  after it is written the same way. */
export function hashPath(path: string): string {
  return hashPart(path).replace(/%2F/gi, '/')
}

/** A part of a link's hash, percent-encoded with its parentheses. */
function hashPart(s: string): string {
  return encodeURIComponent(s).replace(/[()]/g, c => (c === '(' ? '%28' : '%29'))
}

export function buildOpenHash(display: Display): string {
  const base = `#open=${display.kind}:${hashPath(display.target)}`
  if (display.kind !== 'file') return base
  const q = display.q ? `&q=${hashPart(display.q)}` : ''
  const lib = display.lib && display.lib !== 'kb' ? `&lib=${display.lib}` : ''
  return base + q + lib
}

/** The event revealFolder sends, which the app takes to the Library page. */
export const REVEAL_FOLDER = 'ade-reveal-folder'

/** Opens a folder of a library in the Library page, chosen in the tree;
 *  path '' is the library's own top. A dialog open over the page closes. */
export function revealFolder(library: string, path: string): void {
  window.dispatchEvent(new CustomEvent<{ library: string; path: string }>(REVEAL_FOLDER, { detail: { library, path } }))
}
