import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type CloudHome, type LibraryGone, type MovePlan } from './api'
import { onLastSearch, onReached, tellAnswered } from './lastSearch'
import { tellLibrariesLooked, type LibrariesKnown } from './libraryState'
import { useWatch } from './live'

// Folders under home on a cloud cluster (docs/MULTI-USER.md, Home folders
// on cloud clusters): home there is on the cluster's own disks, which can be
// lost when its nodes are replaced or it is destroyed. What the server found
// of each cluster is asked once a page load.

const asked = new Map<string, Promise<CloudHome | null>>()

/** What is known of a cluster ('' for the Studio's own), asked once. The
 *  page asks by itself; `person` is the person's Try again, which asks anew
 *  and may try a system that refused the sign-in. */
export function cloudHomeOf(cluster: string, person = false): Promise<CloudHome | null> {
  if (person) asked.delete(cluster)
  let p = asked.get(cluster)
  if (!p) {
    p = api.cloudHome(cluster || undefined, !person).then(c => {
      // A cluster that could not be reached is asked again next time.
      if (c.error) asked.delete(cluster)
      return c
    }, () => { asked.delete(cluster); return null })
    asked.set(cluster, p)
  }
  return p
}

/** Forgets what was found (tests). */
export function forgetCloudHomes() { asked.clear() }

/** Each of these clusters as far as it is known, by name. One that could
 *  not be asked is asked again, by the page, once a library answers again
 *  (onReached), and as the person when `again` goes up (a Try again). */
export function useCloudHomes(clusters: string[], again = 0): Record<string, CloudHome> {
  const [found, setFound] = useState<Record<string, CloudHome>>({})
  const [reached, setReached] = useState(0)
  useEffect(() => onReached(() => setReached(n => n + 1)), [])
  const askedAgain = useRef(again)
  // '' is the Studio's own cluster, so the key is the list as JSON.
  const key = JSON.stringify([...new Set(clusters)].sort())
  useEffect(() => {
    let live = true
    const person = again !== askedAgain.current
    askedAgain.current = again
    for (const c of JSON.parse(key) as string[]) {
      void cloudHomeOf(c, person).then(h => { if (live && h) setFound(f => ({ ...f, [c]: h })) })
    }
    return () => { live = false }
  }, [key, again, reached])
  return found
}

/** One cluster, or none while `cluster` is null. */
export function useCloudHome(cluster: string | null, again = 0): CloudHome | null {
  const all = useCloudHomes(cluster === null ? [] : [cluster], again)
  return cluster === null ? null : all[cluster] ?? null
}

/** When what is on a cloud cluster's own disks can be lost. */
const LOST = 'and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed.'

/** Whether a path there, as written (~/x or absolute), is under home on a
 *  cloud cluster whose home is not itself on shared storage. */
export function underCloudHome(c: CloudHome | null | undefined, path: string | null | undefined): boolean {
  if (!c?.cloud || c.homeShared || !path) return false
  const p = path.trim()
  if (p === '~' || p.startsWith('~/') || p === '$HOME' || p.startsWith('$HOME/')) return true
  const home = (c.home ?? '').replace(/\/+$/, '')
  return !!home && (p === home || p.startsWith(`${home}/`))
}

/** The folder My library goes in by default on a cluster: the viewer's in
 *  /shared there, or one under home. '' until it has come (asked false), and
 *  where it could not be told. */
export function useMyFolder(cluster: string | null, again = 0): { folder: string; asked: boolean } {
  const [got, setGot] = useState<{ cluster: string; folder: string } | null>(null)
  useEffect(() => {
    if (cluster === null) return
    let live = true
    const told = (folder: string) => { if (live) setGot({ cluster, folder }) }
    // The page's own ask, but after a Try again (`again` up), the person's.
    api.spaceFolder(cluster, again === 0).then(d => told(d.folder ?? ''), () => told(''))
    return () => { live = false }
  }, [cluster, again])
  return got && got.cluster === cluster ? { folder: got.folder, asked: true } : { folder: '', asked: false }
}

/** What can happen to home on a cloud cluster, in one sentence. */
export const cloudHomeFate = (cluster: string) =>
  `${cluster} is a cloud cluster: home there is on its own disks ${LOST}`

/** What happens on a cloud cluster to a folder there, as written, that is
 *  not on storage that outlives the cluster, in one sentence: home's fate,
 *  or the cluster's own disks'. '' where it outlives the cluster, or the
 *  cluster is not a cloud cluster. */
export function clusterDiskFate(c: CloudHome | null | undefined, path: string | null | undefined): string {
  const p = path?.trim() ?? ''
  if (!c?.cloud || !p) return ''
  if (underCloudHome(c, p)) return cloudHomeFate(c.cluster)
  if (!p.startsWith('/')) return ''
  const home = (c.home ?? '').replace(/\/+$/, '')
  if (home && (p === home || p.startsWith(`${home}/`))) return ''
  const under = (dir: string) => { const d = dir.replace(/\/+$/, ''); return !d || p === d || p.startsWith(`${d}/`) }
  if ((c.storage ?? []).some(s => under(s.path))) return ''
  return `${c.cluster} is a cloud cluster: ${p} is on its own disks ${LOST}`
}

/** A folder of the viewer's own on storage that outlives a cloud cluster,
 *  for a folder named `name` there; '' where there is none. */
export function storageFolderFor(c: CloudHome | null | undefined, name: string): string {
  const s = (c?.storage ?? []).find(x => x.folder)
  return s?.folder && name ? `${s.folder.replace(/\/+$/, '')}/${name}` : ''
}

/** The storage that outlives the cluster, to suggest; '' where there is none. */
export function attachedStorage(c: CloudHome | null | undefined): string {
  const s = c?.storage ?? []
  if (!s.length) return ''
  const first = s.find(x => x.folder) ?? s[0]
  return `${first.kind === 'bucket' ? 'A bucket' : first.kind} is mounted at ${first.path}${first.folder ? `, where ${first.folder} is yours` : ''}.`
}

/** The storage a default folder is on, and why it is used there, in one
 *  sentence: "NFS at /shared outlives c1, and home there can be lost when its
 *  nodes are replaced, as for maintenance." '' where there is none. */
export function lastingWhy(c: CloudHome | null | undefined): string {
  const s = (c?.storage ?? []).find(x => x.folder)
  if (!c || !s) return ''
  const kind = s.kind === 'bucket' ? 'A bucket' : s.kind
  return `${kind} at ${s.path} outlives ${c.cluster}, and home there can be lost when its nodes are replaced, as for maintenance.`
}

/** Where each of these libraries would move to, off a home that can be lost,
 *  by id; asked again when `ids` changes. */
export function useMovePlans(ids: string[]): Record<string, MovePlan> {
  const [plans, setPlans] = useState<Record<string, MovePlan>>({})
  const key = JSON.stringify([...ids].sort())
  // Those that could not be asked (their computer refused the sign-in, or
  // did not answer) are asked again once that library answers (onReached):
  // a Check on its card that passed, a search there, a folder opened.
  const failed = useRef(new Set<string>())
  const ask = useRef<(id: string) => void>(() => {})
  useEffect(() => {
    let live = true
    failed.current = new Set()
    setPlans(p => (Object.keys(p).length ? {} : p))
    ask.current = (id: string) => {
      failed.current.delete(id)
      void api.movePlan(id, true).then(p => { if (live && p.index) setPlans(all => ({ ...all, [id]: p })) }, () => { if (live) failed.current.add(id) })
    }
    for (const id of JSON.parse(key) as string[]) ask.current(id)
    return () => { live = false }
  }, [key])
  useEffect(() => onReached(reached => { for (const id of reached) if (failed.current.has(id)) ask.current(id) }), [])
  return plans
}

/** How often what the Studio knows is read, as the status panel does. */
const KNOWN_MS = 10_000

/** A window looked at again asks at most this often. */
const LOOK_AGAIN_MS = 5_000

/**
 * The viewer's libraries (`libs`) whose folder or index is gone from their
 * system, or there and not readable now, by id. Each ask looks again
 * (fresh): when `active` (the page is shown) turns true, when the list
 * changes, after `again(id)` (a Check that passed on its card), after a
 * search of one of them that went through or failed, and when the window
 * is looked at again while the page is shown. Never on a timer. A system
 * that could not be asked (the sign-in refused, no answer) is tried again
 * only for what the person did (see ask). A search of a library that went
 * through read its index, so whatever said its index is gone or cannot
 * be read goes at once, before the answer. Once the Studio knows a system
 * is reached again, whatever got there (GET /api/user-libraries/known, which
 * asks none), its cards stop saying it is not, with no ask of their own,
 * and once it knows that one is not reached, they say so;
 * `known` is given each reading. `checking` has the libraries whose Check is
 * under way, pressed on any page, also one reloaded since; as one ends, what
 * it found is asked for, and `checked` is told.
 */
export function useLibrariesGone(libs: readonly { id: string; builtAt?: string | null }[], active = true, known?: (k: LibrariesKnown) => void, checked?: () => void): { gone: Record<string, LibraryGone>; checking: readonly string[]; again: (id?: string) => void } {
  const [gone, setGone] = useState<Record<string, LibraryGone>>({})
  const goneNow = useRef<Record<string, LibraryGone>>({})
  const [checking, setChecking] = useState<readonly string[]>([])
  const checkingNow = useRef<readonly string[]>([])
  const key = libs.map(l => `${l.id}\n${l.builtAt ?? ''}`).join('\n\n')
  const ids = useRef(new Set<string>())
  ids.current = new Set(libs.map(l => l.id))
  const shown = useRef(active)
  shown.current = active
  // Only the answer to the last ask is taken, so an older one that comes
  // after it does not bring back what it no longer says.
  const asks = useRef(0)
  const lastAt = useRef(0)
  // A system that could not be asked (its sign-in refused, no answer) is
  // asked again only for what the person did: try names libraries whose
  // Check passed or whose search went through. Every other ask, Settings
  // opened among them, leaves such a system alone and says so on its cards
  // (the server keeps which they are), as each try to sign in there may
  // count against the account.
  const ask = useCallback((also: { try?: readonly string[] } = {}) => {
    if (!ids.current.size) { asks.current++; setGone({}); return }
    const n = ++asks.current
    lastAt.current = Date.now()
    void api.libraryGone(true, also).then(d => {
      if (n === asks.current) {
        const next: Record<string, LibraryGone> = Object.fromEntries((d.gone ?? []).map(g => [g.id, g]))
        // A card that said its computer could not be asked, or its index was
        // gone, and now does not (a Check that passed, an index put back):
        // the Library tree lists again what it could not list there.
        tellAnswered(Object.keys(goneNow.current).filter(id => !next[id]))
        goneNow.current = next
        setGone(next)
      }
      tellLibrariesLooked()
    }, () => {})
  }, [])
  useEffect(() => {
    if (active) ask({})
  }, [key, active, ask])
  useEffect(() => () => { asks.current++ }, [])
  // The cards that said their system could not be reached and took what is
  // known since: a look at their indexes may still be under way there.
  const back = useRef(new Set<string>())
  useWatch<Partial<LibrariesKnown>>('/api/user-libraries/known', KNOWN_MS, active && libs.length > 0, k => {
    if (!k.gone) return
    known?.({ gone: k.gone, unasked: k.unasked ?? [], lastSearch: k.lastSearch })
    const under = k.checking ?? []
    const over = checkingNow.current.some(id => !under.includes(id))
    if (over || under.length !== checkingNow.current.length) setChecking(under)
    checkingNow.current = under
    if (over) { ask(); checked?.() }
    const now = new Map(k.gone.map(g => [g.id, g]))
    const was = goneNow.current
    const reached = Object.keys(was).filter(id => was[id].unreached && !now.get(id)?.unreached)
    for (const id of reached) back.current.add(id)
    const next = { ...was }
    for (const id of back.current) {
      const g = now.get(id)
      if (g) next[id] = g
      else delete next[id]
      if (g || !k.unasked?.includes(id)) back.current.delete(id)
    }
    // Refused or not answering, whatever found it (a search or a copy
    // elsewhere, a Check whose page was reloaded): said as Status says it.
    for (const g of k.gone) if (g.unreached && ids.current.has(g.id) && !was[g.id]?.unreached) next[g.id] = g
    if (JSON.stringify(next) === JSON.stringify(was)) return
    goneNow.current = next
    setGone(next)
    tellAnswered(reached.filter(id => !next[id]))
  })
  useEffect(() => {
    const searched = onLastSearch(last => {
      const mine = Object.keys(last).filter(id => ids.current.has(id))
      if (!mine.length) return
      // null: it went through; partial: it went through with a folder left out.
      const read = new Set(mine.filter(id => last[id] === null || last[id]?.partial))
      if (read.size) setGone(g => indexRead(g, read))
      ask({ try: [...read] })
    })
    const looked = () => {
      if (shown.current && document.visibilityState !== 'hidden' && Date.now() - lastAt.current >= LOOK_AGAIN_MS) ask({})
    }
    window.addEventListener('focus', looked)
    document.addEventListener('visibilitychange', looked)
    return () => { searched(); window.removeEventListener('focus', looked); document.removeEventListener('visibilitychange', looked) }
  }, [ask])
  return { gone, checking, again: useCallback((id?: string) => ask(id ? { try: [id] } : {}), [ask]) }
}

/** gone without what it said of the indexes of the libraries in read, which
 *  a search has just read, nor that their computer could not be reached:
 *  one left with only that goes. */
function indexRead(gone: Record<string, LibraryGone>, read: Set<string>): Record<string, LibraryGone> {
  const out: Record<string, LibraryGone> = {}
  for (const [id, g] of Object.entries(gone)) {
    if (!read.has(id)) out[id] = g
    else if (g.unreached) continue
    else if (g.folderGone || g.folderUnread) out[id] = { ...g, indexGone: false, indexUnread: false }
  }
  return out
}
