import { useEffect, useState } from 'react'
import { api, type CloudHome, type LibraryGone } from './api'

// Folders under home on a cloud cluster (docs/MULTI-USER.md, Home folders
// on cloud clusters): home there is on the controller's disks, kept when
// the cluster stops and deleted when it is destroyed. What the server found
// of each cluster is asked once a page load.

const asked = new Map<string, Promise<CloudHome | null>>()

/** What is known of a cluster ('' for the Studio's own), asked once. */
export function cloudHomeOf(cluster: string): Promise<CloudHome | null> {
  let p = asked.get(cluster)
  if (!p) {
    p = api.cloudHome(cluster || undefined).then(c => {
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

/** Each of these clusters as far as it is known, by name. */
export function useCloudHomes(clusters: string[]): Record<string, CloudHome> {
  const [found, setFound] = useState<Record<string, CloudHome>>({})
  // '' is the Studio's own cluster, so the key is the list as JSON.
  const key = JSON.stringify([...new Set(clusters)].sort())
  useEffect(() => {
    let live = true
    for (const c of JSON.parse(key) as string[]) {
      void cloudHomeOf(c).then(h => { if (live && h) setFound(f => ({ ...f, [c]: h })) })
    }
    return () => { live = false }
  }, [key])
  return found
}

/** One cluster, or none while `cluster` is null. */
export function useCloudHome(cluster: string | null): CloudHome | null {
  const all = useCloudHomes(cluster === null ? [] : [cluster])
  return cluster === null ? null : all[cluster] ?? null
}

/** Whether a path there, as written (~/x or absolute), is under home on a
 *  cloud cluster whose home is not itself on shared storage. */
export function underCloudHome(c: CloudHome | null | undefined, path: string | null | undefined): boolean {
  if (!c?.cloud || c.homeShared || !path) return false
  const p = path.trim()
  if (p === '~' || p.startsWith('~/') || p === '$HOME' || p.startsWith('$HOME/')) return true
  const home = (c.home ?? '').replace(/\/+$/, '')
  return !!home && (p === home || p.startsWith(`${home}/`))
}

/** What happens to home on a cloud cluster, in one sentence. */
export const cloudHomeFate = (cluster: string) =>
  `${cluster} is a cloud cluster: home there is kept when the cluster is stopped and started, and deleted when it is destroyed.`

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
  return `${c.cluster} is a cloud cluster: ${p} is on its own disks, which are deleted when the cluster is destroyed.`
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
 *  sentence: "NFS at /shared outlives c1, and home there is deleted when the
 *  cluster is destroyed." '' where there is none. */
export function lastingWhy(c: CloudHome | null | undefined): string {
  const s = (c?.storage ?? []).find(x => x.folder)
  if (!c || !s) return ''
  const kind = s.kind === 'bucket' ? 'A bucket' : s.kind
  return `${kind} at ${s.path} outlives ${c.cluster}, and home there is deleted when the cluster is destroyed.`
}

/** The viewer's libraries whose folder or index is gone from their system,
 *  by id; asked again when `key` (their list) changes. */
export function useLibrariesGone(key: string): Record<string, LibraryGone> {
  const [gone, setGone] = useState<Record<string, LibraryGone>>({})
  useEffect(() => {
    if (!key) { setGone({}); return }
    let live = true
    void api.libraryGone().then(d => {
      if (live) setGone(Object.fromEntries((d.gone ?? []).map(g => [g.id, g])))
    }, () => {})
    return () => { live = false }
  }, [key])
  return gone
}
