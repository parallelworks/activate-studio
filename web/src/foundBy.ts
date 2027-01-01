import type { SearchHit } from './api'

/** How a search found a hit: its words, name, folder or meaning. */
export type HitKind = SearchHit['mode']

/** Each way, as a hit's badge names it. */
export const MODE_LABEL: Record<HitKind, string> = {
  fts: 'words',
  vector: 'meaning',
  name: 'name',
  path: 'folder',
}

/** Every way a hit was found, for its badge's tooltip: the badge names the
 *  most exact one. */
export function foundBy(h: { mode?: HitKind; kinds?: HitKind[] }): string {
  const what: Record<HitKind, string> = { fts: 'its words', name: 'its name', path: 'a folder it is in', vector: 'its meaning' }
  const kinds = h.kinds?.length ? h.kinds : h.mode ? [h.mode] : []
  const parts = kinds.map(k => what[k])
  return `Found by ${parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}` : parts[0]}`
}

/** What the opened file's find bar starts with: the words searched for,
 *  when the file was found by its words. A file found only by its meaning,
 *  name or folder need not hold those words, and a find bar reading "No
 *  matches" over it says the search was wrong. */
export function findFor(h: { mode?: HitKind; kinds?: HitKind[] }, words: string): string | undefined {
  const kinds = h.kinds?.length ? h.kinds : h.mode ? [h.mode] : []
  return kinds.includes('fts') && words.trim() ? words : undefined
}
