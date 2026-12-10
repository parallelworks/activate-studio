import { Callout, CopyButton } from '@parallelworks/ui'
import type { IndexSettingsInfo } from '../api'

type Note = NonNullable<IndexSettingsInfo['location']['cloudHome']>

const KB = 'Knowledge Base Directory'

/** The Studio's own data is under home on the cloud cluster it runs on,
 *  which can lose it: what is there, and how to move it to the account's
 *  folder under /shared (docs/DEPLOY.md, Where the Studio keeps its data). */
export function StudioUnderHome({ note }: { note: Note }) {
  const kb = note.moves.find(m => m.field === KB)
  const data = note.moves.some(m => m.field !== KB)
  const what = data
    ? `The Studio's settings, chats and libraries${kb ? `, and its knowledge base (${kb.from}),` : ''} are`
    : `The Studio's knowledge base (${kb?.from}) is`
  return (
    <Callout tone="warning" size="sm" title="Under home on a cloud cluster">
      <div className="ix-moves">
        <p>
          {what} under home on the cloud cluster it runs on. Home there is on the cluster&apos;s own disks, and can be lost
          when its nodes are replaced, as for maintenance, and when the cluster is destroyed.
        </p>
        {note.storage ? (
          <>
            <p>To move {data && !kb ? 'them' : kb && !data ? 'it' : 'all of it'} to <code>{note.storage}</code>, on shared storage:</p>
            <ol>
              <li>Stop the Studio: run its workflow with <strong>Session Method</strong> set to Cleanup.</li>
              <li>
                Copy {note.moves.length > 1 ? 'each folder' : 'the folder'}, in a terminal on the cluster:
                {note.moves.map(m => {
                  const cp = `mkdir -p -m 700 ${m.to} && cp -a ${m.from}/. ${m.to}/`
                  return <p key={m.field} className="ix-path"><code>{cp}</code><CopyButton text={cp} label="the command" size="xs" /></p>
                })}
              </li>
              <li>
                Launch the workflow with {note.moves.map((m, i) => (
                  <span key={m.field}>{i > 0 && ' and '}<strong>{m.field}</strong> set to <code>{m.to}</code></span>
                ))}. Once the Studio runs from there, delete the old {note.moves.length > 1 ? 'folders' : 'folder'}.
              </li>
            </ol>
          </>
        ) : <p>To keep {kb && !data ? 'it' : 'them'}, mount shared storage on the cluster at <code>/shared</code>. This page then says how to move there.</p>}
      </div>
    </Callout>
  )
}
