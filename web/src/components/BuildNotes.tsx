import type { ReactNode } from 'react'
import { Button, toast } from '@parallelworks/ui'
import { api, type BuildNotes, type PagesNotRead, type UnreadFile } from '../api'
import { plural } from '../plural'

/**
 * The notes under a library built of a folder here (libraries.BuildNotes):
 * the documents its last pass could not read, one click from a list of
 * them, those it read whose text did not reach the index, and, for a folder of a cloud storage provider, whether the files it
 * keeps online only are downloaded and read. They are indexed by name
 * either way; the switch is there whether or not any is online only now.
 */
export function buildNotes(id: string, b: BuildNotes, onChanged: () => unknown): ReactNode[] {
  const out: ReactNode[] = []
  if (b.unread) out.push(<UnreadFiles key="unread" count={b.unread} files={b.unreadFiles ?? []} />)
  if (b.notIndexed) out.push(<span key="not-indexed">{notIndexedLine(b.notIndexed)}</span>)
  if (b.pagesNotRead?.documents) out.push(<PagesNotReadNote key="pages-not-read" count={b.pagesNotRead} />)
  const set = (download: boolean) => {
    api.setLibraryDownload(id, download).then(
      () => { toast.success(download ? 'Downloading and reading the files kept online only.' : 'Files kept online only are no longer downloaded.'); onChanged() },
      (e: unknown) => toast.error(e instanceof Error ? e.message : String(e)),
    )
  }
  if (b.download) {
    out.push(<span key="online">Files kept online only are downloaded and read. <Button size="sm" variant="ghost" onClick={() => set(false)}>Stop downloading</Button></span>)
  } else if (b.onlineOnly || b.cloud) {
    out.push(
      <span key="online">
        {b.onlineOnly
          ? `${plural(b.onlineOnly, 'file is', 'files are')} online only: indexed by name, not downloaded.`
          : 'Files kept online only are indexed by name, not downloaded.'}{' '}
        <Button size="sm" variant="ghost" onClick={() => set(true)}>Download and read them</Button>
      </span>,
    )
  }
  return out
}

/** Documents that were read but whose text is not in the index (a folder
 *  left out of it): a pass that read nothing it should have says so. */
export function notIndexedLine(count: number): string {
  return `${plural(count, 'document was', 'documents were')} read, but ${count === 1 ? 'its' : 'their'} text is not in the index; the index log says why.`
}

/** "N documents could not be read", opening to each one's path and why;
 *  past the first 50, how many more the index log names. */
export function UnreadFiles({ count, files, noun = 'document' }: { count: number; files: UnreadFile[]; noun?: string }) {
  const line = `${plural(count, noun)} could not be read`
  if (!files.length) return <span>{line}; the index log names them.</span>
  const more = count - files.length
  return (
    <details className="lib-unread">
      <summary>{line}</summary>
      <ul aria-label={`${plural(count, noun)} not read`}>
        {files.map(f => <li key={f.path}><span className="lib-unread-path">{f.path}</span>: {f.reason}</li>)}
      </ul>
      {more > 0 && <p>And {more.toLocaleString()} more; the index log names them.</p>}
    </details>
  )
}

/** "2 scanned documents were read in part: 300 pages not read",
 *  opening to each one's path and which pages; their pages not read are
 *  not in search or in what the assistant reads. */
export function PagesNotReadNote({ count }: { count: PagesNotRead }) {
  const line = `${plural(count.documents, 'scanned document was', 'scanned documents were')} read in part: ${plural(count.pages, 'page')} not read`
  const files = count.files ?? []
  const more = count.documents - files.length
  return (
    <details className="lib-unread" data-testid="pages-not-read">
      <summary>{line}</summary>
      <p>Search and the assistant have the pages that were read.</p>
      {files.length > 0 && (
        <ul aria-label="Documents read in part">
          {files.map(f => <li key={f.path}><span className="lib-unread-path">{f.path}</span>: {f.said}</li>)}
        </ul>
      )}
      {more > 0 && <p>And {more.toLocaleString()} more.</p>}
    </details>
  )
}
