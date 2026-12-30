import { useEffect, useState, type ComponentProps } from 'react'
import { readScope } from '../scope'
import { AUTO_REQUEST } from '../ownRequest'

// Pictures, pages and models in a chat's replies are drawn whenever the chat
// is shown, so every look-up here is the page's own (AUTO_REQUEST): it tries
// no library computer that refused the sign-in. The <img> and <iframe>
// loads cannot carry the header; the server takes an image's
// (Sec-Fetch-Dest) as the page's own too (remote.ActOfRequest).

/** Whether an image's source is a file of the library, drawn by the server. */
export function isLibrarySource(src: unknown): src is string {
  return typeof src === 'string' && src.startsWith('/api/kb/')
}

/** What to say for a library file the server would not send. */
export function goneNote(status: number): string {
  if (status === 404) return 'This file is no longer in the library.'
  if (status === 416) return 'This page is no longer in the file.'
  if (status === 502 || status === 503 || status === 504) return UNREACHABLE
  return 'This file could not be shown.'
}

const UNREACHABLE = 'The library this file is in cannot be reached right now.'
const notFoundSomeDown = (n: number) => n === 1
  ? "This file was not found, and one of this chat's libraries cannot be reached right now."
  : `This file was not found, and ${n} of this chat's libraries cannot be reached right now.`
const SEVERAL = 'More than one library has a file at this path; open the one meant from its link.'
const NOT_YOURS = 'This file is in a library you cannot open here.'

/** Which of the viewer's libraries have a path (GET /api/kb/which). */
type Where = { libraries: { id: string; label: string }[]; unreachable: number; unknown?: boolean }

/** The libraries a reply's file is looked for in when its address names
 *  none: the ones the chat searches, as this browser keeps them. */
function chatLibraries(): string {
  try {
    const s = readScope('chat')
    return s === 'all' ? '' : s.join(',')
  } catch {
    return ''
  }
}

async function whereIs(path: string, library: string): Promise<Where | null> {
  try {
    const r = await fetch(`/api/kb/which?path=${encodeURIComponent(path)}${library ? `&library=${encodeURIComponent(library)}` : ''}`, { headers: AUTO_REQUEST })
    return r.ok ? await r.json() as Where : null
  } catch {
    return null
  }
}

/**
 * Why a library file in a reply did not load, or the address it loads at.
 * An address that names no library is one the model wrote itself or one in
 * a chat from before addresses named their library: when the main library
 * has no such file and exactly one of the chat's libraries does, the file
 * is shown from that one. "No longer in the library" is said only when no
 * library that could be asked has the file.
 */
export async function resolveGone(src: string, status: number): Promise<{ src?: string; note: string }> {
  if (status === 416 || status === 0) return { note: goneNote(status) }
  let u: URL
  try { u = new URL(src, location.href) } catch { return { note: goneNote(status) } }
  const path = u.searchParams.get('path')
  const named = u.searchParams.get('library')
  if (!path || (status !== 404 && status < 500)) return { note: goneNote(status) }
  const where = await whereIs(path, named ?? chatLibraries())
  if (!where) return { note: goneNote(status) }
  if (where.unknown) return { note: named ? NOT_YOURS : goneNote(404) }
  const found = where.libraries
  if (!named && found.length === 1) {
    u.searchParams.set('library', found[0].id)
    return { src: u.pathname + u.search, note: '' }
  }
  if (!named && found.length > 1) return { note: SEVERAL }
  if (found.length > 0) return { note: status >= 500 ? UNREACHABLE : 'This file could not be shown.' }
  // Named, the one library asked is the file's; not named, the file may be
  // gone from the main library and never have been in the one that is down.
  if (where.unreachable > 0) return { note: named ? UNREACHABLE : notFoundSomeDown(where.unreachable) }
  return { note: goneNote(404) }
}

/**
 * A picture of a library file in a chat reply (an image, or a page of a
 * PDF or Office file). A reply outlives the file it shows: once the file
 * is moved, renamed or deleted the picture cannot load, and a short note
 * stands in its place. The server is asked why once, and not again; an
 * address that names no library may be found in another (resolveGone).
 */
export function LibraryImage(props: ComponentProps<'img'>) {
  // Kept with the source it is about: a reply still being written changes
  // its picture's source under the same element.
  const [state, setState] = useState<{ src: string; note: string; shown?: string; asking?: boolean } | null>(null)
  const src = String(props.src ?? '')
  const mine = state?.src === src ? state : null
  if (mine && (mine.asking || mine.note)) return <span className="library-image-gone muted">{mine.note}</span>
  const shown = mine?.shown ?? src
  return (
    <img
      {...props}
      // Bounded and framed in a reply, piko's as the Studio's (styles.css).
      className={[props.className, 'library-image'].filter(Boolean).join(' ')}
      src={shown}
      onError={e => {
        props.onError?.(e)
        setState({ src, note: '', asking: true })
        const say = (status: number) => {
          // A second address that fails is not looked for again.
          const ask: Promise<{ src?: string; note: string }> = mine?.shown ? Promise.resolve({ note: goneNote(status) }) : resolveGone(shown, status)
          void ask.then(r => setState(s => (s?.src === src ? (r.src ? { src, note: '', shown: r.src } : { src, note: r.note }) : s)))
        }
        fetch(shown, { headers: AUTO_REQUEST }).then(r => say(r.ok ? 0 : r.status)).catch(() => say(0))
      }}
    />
  )
}

/**
 * A library HTML page in a frame of its own (the chat's html embed). The
 * frame cannot say that its page did not load, so the page is asked for
 * first; one that is gone gets the same note as a picture.
 */
export function LibraryPageFrame({ src }: { src: string }) {
  const [state, setState] = useState<{ src: string; note: string; shown?: string } | null>(null)
  useEffect(() => {
    let alive = true
    const say = (r: { src?: string; note: string }) => { if (alive) setState({ src, note: r.note, shown: r.src }) }
    fetch(src, { method: 'HEAD', headers: AUTO_REQUEST })
      .then(r => (r.ok ? say({ note: '' }) : resolveGone(src, r.status).then(say)))
      .catch(() => say({ note: '' }))
    return () => { alive = false }
  }, [src])
  if (state?.src !== src) return null
  if (state.note) return <p className="library-image-gone muted pad">{state.note}</p>
  return <iframe sandbox="allow-scripts allow-modals" src={state.shown ?? src} title="sandboxed page" style={{ width: '100%', height: '100%', border: 0 }} />
}

/**
 * The library a 3D model embed's file is in: the one its address names,
 * else the main library when it has the file, else the one of the chat's
 * libraries that has it. null while it is asked, and a note where none can
 * show it.
 */
export function useEmbedLibrary(path: string, lib: string | null): { library: string | null; note: string } {
  const [state, setState] = useState<{ key: string; library: string | null; note: string } | null>(null)
  const key = `${lib ?? ''}\n${path}`
  useEffect(() => {
    if (lib) return
    let alive = true
    const main = `/api/kb/raw?path=${encodeURIComponent(path)}`
    fetch(main, { method: 'HEAD', headers: AUTO_REQUEST })
      .then(async r => {
        if (r.ok) return { library: 'kb', note: '' }
        const g = await resolveGone(main, r.status)
        return g.src ? { library: new URL(g.src, location.href).searchParams.get('library'), note: '' } : { library: null, note: g.note }
      })
      .catch(() => ({ library: 'kb', note: '' }))
      .then(v => { if (alive) setState({ key, ...v }) })
    return () => { alive = false }
  }, [key]) // eslint-disable-line react-hooks/exhaustive-deps
  if (lib) return { library: lib, note: '' }
  return state?.key === key ? { library: state.library, note: state.note } : { library: null, note: '' }
}
