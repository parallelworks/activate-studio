import type { ReactNode } from 'react'
import { Button, toast } from '@parallelworks/ui'
import { api, type BuildNotes } from '../api'
import { plural } from '../plural'

/**
 * The notes under a library built of a folder here (libraries.BuildNotes):
 * the documents its last pass could not read, and the files a cloud storage
 * provider keeps online only, which are indexed by name and not downloaded
 * unless the person chooses Download and read them.
 */
export function buildNotes(id: string, b: BuildNotes, onChanged: () => unknown): ReactNode[] {
  const out: ReactNode[] = []
  if (b.unread) out.push(`${plural(b.unread, 'document')} could not be read; the index log names them.`)
  const set = (download: boolean) => {
    api.setLibraryDownload(id, download).then(
      () => { toast.success(download ? 'Downloading and reading the files kept online only.' : 'Files kept online only are no longer downloaded.'); onChanged() },
      (e: unknown) => toast.error(e instanceof Error ? e.message : String(e)),
    )
  }
  if (b.download) {
    out.push(<span key="online">Files kept online only are downloaded and read. <Button size="sm" variant="ghost" onClick={() => set(false)}>Stop downloading</Button></span>)
  } else if (b.onlineOnly) {
    out.push(
      <span key="online">
        {plural(b.onlineOnly, 'file is', 'files are')} online only: indexed by name, not downloaded.{' '}
        <Button size="sm" variant="ghost" onClick={() => set(true)}>Download and read them</Button>
      </span>,
    )
  }
  return out
}
