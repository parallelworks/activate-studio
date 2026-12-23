import type { ComponentProps } from 'react'
import { defaultRehypePlugins, type Streamdown } from 'streamdown'

type Plugins = NonNullable<ComponentProps<typeof Streamdown>['rehypePlugins']>

/**
 * Images in Markdown whose address is this Studio's own make no request.
 *
 * An answer, a task's text or a library file is text the Studio did not
 * write, and an image in it is fetched as soon as it is drawn, by the
 * browser, signed in as the person. With an address of the Studio (written
 * out, or relative: /x, x, ./x, ../x, //host, \\host) that is a GET of the
 * Studio signed in as the person, which the text's author chose. rehype-harden blocked a relative one until 1.1.12 (v1.235);
 * this blocks it again, wherever it comes from, and draws the same
 * "[Image blocked: …]" in its place. Any other address, and data: images,
 * are rehype-harden's to judge.
 *
 * Two kinds the Studio itself tells a model to write still show, told apart
 * by their address alone: /api/kb/raw?path= and /api/kb/pdf-page?path= (a
 * library file, or a page of one, read and drawn by LibraryImage) and
 * /?embed= (a live viewer, drawn by EmbedFrame in a frame of its own; its
 * address names what to show, the Studio's page loads it).
 *
 * The same code is in the ui package, through the repository's patch
 * (dist/components/ownOriginImages.js), for its Markdown: the chat's answers,
 * piko's, approvals and file previews. It runs after rehype-raw and
 * rehype-sanitize, so it sees raw HTML as the page would, and just before
 * rehype-harden.
 */

type HastNode = { type: string; tagName?: string; properties?: Record<string, unknown>; children?: HastNode[] }

/** rehype-harden's own look for a blocked image (its DEFAULT_BLOCKED_IMAGE_CLASS). */
const BLOCKED_CLASS = 'inline-block bg-gray-200 dark:bg-gray-700 text-gray-600 dark:text-gray-400 px-3 py-1 rounded text-sm'

/** Whether the browser would ask this Studio for an address: one with no
 *  scheme (relative, or //host, \\host), or one it reads against the page as
 *  of its own origin (written out, or its scheme with one slash or none, as
 *  `http:/x` on an http page). One it cannot read asks nothing, and is
 *  blocked as well. */
export function asksTheStudio(raw: string): boolean {
  // As the URL parser reads it: leading and trailing spaces and controls
  // dropped, tabs and newlines anywhere.
  const s = raw.replace(/^[\u0000-\u0020]+|[\u0000-\u0020]+$/g, '').replace(/[\t\n\r]/g, '')
  if (!/^[a-z][a-z0-9+.-]*:/i.test(s)) return true
  const origin = typeof location === 'undefined' ? null : location.origin
  try {
    return new URL(s, typeof location === 'undefined' ? undefined : location.href).origin === origin
  } catch {
    return true
  }
}

/** A library file, a page of one, or a live viewer: the Studio's own. */
export function studiosOwnImage(raw: string): boolean {
  if (typeof location === 'undefined') return false
  let u: URL
  try {
    u = new URL(raw, location.href)
  } catch {
    return false
  }
  if (u.origin !== location.origin) return false
  if (u.pathname === '/api/kb/raw' || u.pathname === '/api/kb/pdf-page') return u.searchParams.has('path')
  return u.pathname === '/' && u.searchParams.has('embed')
}

function blocked(raw: unknown): boolean {
  return typeof raw === 'string' && asksTheStudio(raw) && !studiosOwnImage(raw)
}

/** The addresses in a srcset, as hast keeps it (a list) or as written. */
function srcSetUrls(v: unknown): string[] {
  const list = Array.isArray(v) ? v.map(String) : typeof v === 'string' ? v.split(',') : []
  return list.map(c => c.trim().split(/\s+/)[0]).filter(Boolean)
}

/** The properties that load an address when the element is drawn. */
const LOADS: Record<string, string[]> = {
  img: ['src'],
  source: ['src'],
  video: ['src', 'poster'],
  audio: ['src'],
  track: ['src'],
  input: ['src'],
  embed: ['src'],
  iframe: ['src'],
  object: ['data'],
  image: ['href', 'xLinkHref'],
  feImage: ['href', 'xLinkHref'],
}

function walk(node: HastNode): void {
  const kids = node.children
  if (!kids) return
  for (let i = 0; i < kids.length; i++) {
    const n = kids[i]
    if (n.type === 'element' && n.tagName && n.properties) {
      const p = n.properties
      const srcSetBlocked = 'srcSet' in p && srcSetUrls(p.srcSet).some(blocked)
      // An image left with nothing it may load reads as blocked.
      if (n.tagName === 'img' && (blocked(p.src) || (srcSetBlocked && typeof p.src !== 'string'))) {
        const alt = typeof p.alt === 'string' && p.alt ? p.alt : 'No description'
        kids[i] = { type: 'element', tagName: 'span', properties: { className: BLOCKED_CLASS.split(' ') }, children: [{ type: 'text', value: `[Image blocked: ${alt}]` } as HastNode] }
        continue
      }
      for (const key of LOADS[n.tagName] ?? []) if (blocked(p[key])) delete p[key]
      if ((n.tagName === 'img' || n.tagName === 'source') && srcSetBlocked) delete p.srcSet
    }
    walk(n)
  }
}

export function rehypeOwnOriginImages() {
  return (tree: HastNode) => { walk(tree) }
}

/** Streamdown's own rehype plugins, with this one just before rehype-harden. */
export function withOwnOriginImages(plugins: Record<string, Plugins[number]> = defaultRehypePlugins, before: Plugins = []): Plugins {
  return Object.entries(plugins).flatMap(([name, plugin]) => name === 'harden' ? [...before, rehypeOwnOriginImages, plugin] : [plugin])
}

/** What every Markdown the Studio draws itself is given. */
export const markdownRehypePlugins = withOwnOriginImages()
