import { useEffect, useState } from 'react'
import { Button, Callout, Loader, Modal, Textarea, toast } from '@parallelworks/ui'
import { api, type LibraryLinksState } from '../api'
import { IndexGroup } from './IndexGroup'

/**
 * Links of the main library that lead outside it (GET /api/index/links), for
 * administrators: the folders links may lead to, and the links this Studio
 * does not open, each with its path.
 */

const errText = (e: unknown) => String((e as Error)?.message ?? e)

export function LibraryLinks({ main }: {
  /** The main library's name, as every page calls it. */
  main: string
}) {
  const [links, setLinks] = useState<LibraryLinksState | null>(null)
  const [error, setError] = useState('')
  const [text, setText] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')
  useEffect(() => {
    api.libraryLinks().then(l => {
      // A server without this route answers something else.
      if (!Array.isArray(l?.refused)) throw new Error('This server does not list links.')
      setLinks(l)
    }).catch(e => setError(errText(e)))
  }, [])
  const save = async () => {
    setSaving(true); setSaveError('')
    try {
      // One a line: a folder's name may hold a comma.
      setLinks(await api.saveLibraryLinks((text ?? '').split('\n').map(s => s.trim()).filter(Boolean)))
      setText(null)
      toast.success('Saved. The index follows in the background.')
    } catch (e) { setSaveError(errText(e)) } finally { setSaving(false) }
  }
  const n = links?.count ?? 0
  return (
    <IndexGroup title="Links that lead outside the library"
      help={links && !links.held ? `Links in ${main} are followed wherever they lead, apart from the Studio's own files.`
        : `A link in ${main} opens when what it leads to is in the library, or in a folder named here.`}
      actions={links?.held && <Button variant="secondary" size="sm" onClick={() => { setSaveError(''); setText(links.folders.join('\n')) }}>Change…</Button>}>
      {error && <Callout tone="error">{error}</Callout>}
      {!links ? !error && <Loader inline size={16} label="Looking for links…" /> : (
        <>
          {links.held && (
            <dl className="leave-out-lists">
              <dt>Folders links may lead to</dt>
              <dd>{links.folders.length ? links.folders.map(f => <div key={f}><code>{f}</code></div>) : <span className="muted">none</span>}</dd>
            </dl>
          )}
          {n === 0 ? <p className="ix-note">No link in the index leads to a place that is not opened.</p> : (
            <details className="lib-links">
              <summary>{n === 1 ? '1 link is not opened' : `${n.toLocaleString()} links are not opened`}</summary>
              <ul>
                {links.refused.map(l => (
                  <li key={l.path}>
                    <code>{l.path}</code> leads to <code>{l.target}</code>
                    {l.own && <span className="muted"> (the Studio's own files, which are never opened)</span>}
                  </li>
                ))}
              </ul>
              {n > links.refused.length && <p className="ix-note">The first {links.refused.length} are shown.</p>}
            </details>
          )}
        </>
      )}
      <Modal open={text !== null} onClose={() => setText(null)} size="md" title="Folders links may lead to"
        description={`Everyone who can read ${main} can read what its links lead to in these folders.`}
        footer={(
          <>
            <Button variant="secondary" onClick={() => setText(null)}>Cancel</Button>
            <Button variant="primary" loading={saving} onClick={() => void save()}>Save</Button>
          </>
        )}>
        <div className="leave-out-edit">
          <Textarea label="Folders" mono rows={6} spellCheck={false} value={text ?? ''} onChange={e => setText(e.target.value)}
            placeholder="/data/reference" description="Whole paths on the Studio's host, one a line. Each includes the folders in it." />
          {saveError && <Callout tone="error" live>{saveError}</Callout>}
        </div>
      </Modal>
    </IndexGroup>
  )
}
