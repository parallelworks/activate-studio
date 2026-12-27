import { Button, Callout, ProgressBar } from '@parallelworks/ui'
import { dismissTransfer, restartedIndexing, textTitle, type Transfer, useTransfers } from '../transfers'
import { useShownPath } from '../libraryPath'
import { mainWritable, useAppConfig } from '../config'

function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MB`
  return `${(n / 1024 ** 3).toFixed(2)} GB`
}

const VERB = {
  upload: { doing: 'Uploading to', did: 'added to', label: 'Upload progress' },
  move: { doing: 'Moving into', did: 'moved to', label: 'Move progress' },
  copy: { doing: 'Copying into', did: 'copied to', label: 'Copy progress' },
  delete: { doing: 'Deleting', did: 'deleted', label: 'Delete progress' },
  text: { doing: 'Saving', did: 'saved', label: 'Index progress' },
}

/** `shown` reads a folder's path as a person does: in All libraries, its
 *  library's name in place of the id ("My library/uploads", not "kb/uploads"). */
function title(t: Transfer, shown: (p: string) => string = p => p, canSync = false): string {
  const kind = t.kind ?? 'upload'
  if (kind === 'text') return `${shown(t.dir)}: ${textTitle(t, canSync)}`
  if (t.restarted) {
    const at = t.lookIn ? shown(t.lookIn) : 'root'
    return `The Studio restarted while this ran. Look in ${at} ${kind === 'delete' ? 'to see what is left' : 'to see whether it finished'}.`
  }
  const where = kind === 'delete' ? '' : ` ${t.dir ? shown(t.dir) : 'root'}`
  const count = `${t.done} / ${t.total}`
  if (t.phase === 'queued') return `Waiting to upload ${t.total} ${t.total === 1 ? 'item' : 'items'} to${where}`
  if (t.phase === 'done') {
    if (t.cancelled) return `Cancelled: ${t.done} of ${t.total} had already been added to${where}`
    const indexed = t.indexMs ? `, indexed in ${(t.indexMs / 1000).toFixed(1)}s` : t.reindexing ? '; search finds them once the library\'s index catches up' : ''
    return `${t.done} of ${t.total} ${VERB[kind].did}${where}${indexed}`
  }
  if (t.phase === 'indexing') {
    return kind === 'delete' ? 'Updating the index…' : `Indexing ${t.done} ${t.done === 1 ? 'item' : 'items'} in${where}…`
  }
  const sizes = t.totalBytes ? ` (${fmtBytes(t.bytes)} of ${fmtBytes(t.totalBytes)})` : ''
  return `${VERB[kind].doing}${where}: ${count}${sizes}`
}

/** Bytes drive the bar while uploading, so one large file still moves;
 *  indexing has no count to report, so it runs indeterminate. */
function amount(t: Transfer): number | null {
  if (t.phase === 'indexing') return null
  if (t.phase === 'queued') return 0
  return (t.totalBytes ? t.bytes / t.totalBytes : t.done / Math.max(t.total, 1)) * 100
}

export function TransferPanel({ openFile }: {
  /** The file open beside the tree, whose own saves it says itself. */
  openFile?: string | null
}) {
  const all = useTransfers()
  const transfers = all.filter(t => t.kind !== 'text' || t.dir !== openFile)
  const shown = useShownPath()
  const canSync = mainWritable(useAppConfig())
  if (!transfers.length) return null
  return (
    <div className="upload-panels">
      {transfers.map(t => {
        const sending = t.phase === 'uploading' || t.phase === 'queued'
        return (
          <div className="upload-panel" key={t.id}>
            <div className="upload-panel-head">
              <span>{title(t, shown, canSync)}</span>
              {sending && t.cancel && <Button variant="ghost" size="sm" onClick={t.cancel}>cancel</Button>}
              {t.phase === 'done' && <Button variant="ghost" size="sm" onClick={() => dismissTransfer(t.id)}>dismiss</Button>}
            </div>
            {!t.restarted && <ProgressBar className="upload-progress" aria-label={VERB[t.kind ?? 'upload'].label} value={amount(t)} />}
            {t.phase !== 'done' && t.current && <div className="upload-current">{shown(t.current)}</div>}
            {t.indexError && t.kind !== 'text' && (
              <Callout tone="error" size="sm" className="upload-failed">
                {t.kind === 'upload' ? `Uploaded, but indexing failed, so these files are not searchable yet: ${t.indexError}` : t.indexError}
              </Callout>
            )}
            {t.indexRestarted && t.kind !== 'text' && (
              <Callout tone="info" size="sm" className="upload-note">{restartedIndexing(t.indexRestarted, canSync)}</Callout>
            )}
            {t.failed.length > 0 && (
              <Callout tone="error" size="sm" className="upload-failed">
                {t.failed.length} failed: {t.failed.slice(0, 3).map(f => `${shown(f.name)} (${f.error})`).join(', ')}{t.failed.length > 3 ? '…' : ''}
              </Callout>
            )}
          </div>
        )
      })}
    </div>
  )
}
