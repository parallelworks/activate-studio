import { textTitle, useTransfers } from '../transfers'
import { mainWritable, useAppConfig } from '../config'

/** What became of the open file's last save, as an upload's row says it:
 *  its library's index catching up, then done. */
export function TextNote({ path }: { path: string }) {
  const t = useTransfers().find(x => x.kind === 'text' && x.dir === path)
  const canSync = mainWritable(useAppConfig())
  if (!t) return null
  return <p className={`text-note${t.indexError ? ' failed' : ''}`} role="status">{textTitle(t, canSync)}</p>
}
