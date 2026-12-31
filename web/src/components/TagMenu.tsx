import { ReactElement, useEffect, useId, useState } from 'react'
import { Button, Callout, IconButton, Input, Loader, Popover, PopoverClose, toast } from '@parallelworks/ui'
import { CloseIcon } from '@parallelworks/ui/icons'
import { api } from '../api'
import { useShownPath } from '../libraryPath'
import type { ResultItem } from './ResultsTransfer'
import { layoutSize } from '../shellScroll'

type TagMenuProps = ({
  /** Paths as the open library reads them. */
  paths: string[]
  items?: never
} | {
  /** Items that each name their library, whichever one is open. */
  items: ResultItem[]
  paths?: never
}) & {
  /** Called after each successful apply with the server's path -> tags map,
   *  by `<library>/<path>` for `items`.
   *  The rest of the page hears of it through `ade-tags-changed`. */
  onApplied?: (updated: Record<string, string[]>) => void
} & (
  | {
      /** The button that opens it. Pass `open` and `onOpenChange` to open it
       *  from elsewhere too, such as a row's label button. */
      trigger: ReactElement
      open?: boolean
      onOpenChange?: (open: boolean) => void
      align?: 'start' | 'center' | 'end'
      onClose?: never
    }
  | {
      /** Mounted while open, with no trigger: it opens under the window's
       *  top-right corner, and this runs when it is dismissed. */
      onClose: () => void
      trigger?: never
      open?: never
      onOpenChange?: never
      align?: never
    }
)

/** The labels panel for a set of paths. */
export function TagMenu(props: TagMenuProps) {
  const headId = useId()
  const [corner] = useState(() => ({ clientX: layoutSize().width - 20, clientY: 58 }))
  const panel = <TagPanel paths={props.items ? props.items.map(it => it.path) : props.paths} items={props.items} headId={headId} onApplied={props.onApplied} />
  if (props.trigger) {
    return (
      <Popover
        trigger={props.trigger}
        open={props.open}
        onOpenChange={props.onOpenChange}
        align={props.align}
        initialFocus="popup"
        aria-labelledby={headId}
        className="tag-panel"
      >
        {panel}
      </Popover>
    )
  }
  const { onClose } = props
  // Closing waits for the press that dismissed it to finish, so a caller's
  // own toggle, pressed to close the menu, does not open it again.
  return (
    <Popover
      at={corner}
      open
      onOpenChange={next => { if (!next) setTimeout(onClose) }}
      align="end"
      initialFocus="popup"
      aria-labelledby={headId}
      className="tag-panel"
    >
      {panel}
    </Popover>
  )
}

/** The panel's body, mounted only while it is open, so the labels are read
 *  fresh each time it opens. */
function TagPanel({ paths, items, headId, onApplied }: {
  paths: string[]
  items?: ResultItem[]
  headId: string
  onApplied?: (updated: Record<string, string[]>) => void
}) {
  const shown = useShownPath()
  const [vocab, setVocab] = useState<{ tag: string; count: number }[]>([])
  // Each label on the selection, and how many of the items read carry it.
  const [held, setHeld] = useState<Map<string, number>>(new Map())
  const [input, setInput] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // Kept by the Studio, not on the files: every library but the main one,
  // a folder on this computer that is Read and write included.
  const [keptByStudio, setKeptByStudio] = useState(false)
  const inputId = useId()
  // What is read again when it changes: the items, not the array they are in.
  const asked = JSON.stringify(items ? items.map(it => [it.library, it.path]) : paths)

  useEffect(() => {
    api.tagVocabulary().then(v => setVocab(v.tags)).catch(() => {})
    let live = true
    Promise.all(paths.slice(0, 30).map((p, i) => api.tagsFor(p, false, items?.[i].library).catch(() => ({ own: [] as string[], inherited: [] as string[], stored: undefined }))))
      .then(all => {
        if (!live) return
        const counts = new Map<string, number>()
        for (const t of all) for (const tag of t.own) counts.set(tag, (counts.get(tag) ?? 0) + 1)
        setHeld(counts)
        setKeptByStudio(all.some(t => t.stored === 'studio'))
      })
    return () => { live = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked])

  const apply = async (add: string[], remove: string[]) => {
    setBusy(true)
    setError('')
    try {
      const r = await (items ? api.applyTagsIn(items, add, remove) : api.applyTags(paths, add, remove))
      setHeld(h => {
        const next = new Map(h)
        for (const t of remove) next.delete(t)
        for (const t of add) next.set(t, paths.length)
        return next
      })
      onApplied?.(r.updated ?? {})
      window.dispatchEvent(new Event('ade-tags-changed'))
      toast.success(r.stored === 'studio' ? 'Labels saved.' : 'Applied and re-indexed.')
    } catch (e) {
      setError(String((e as Error).message ?? e))
    } finally {
      setBusy(false)
    }
  }

  const addFromInput = () => {
    const t = input.trim()
    if (t) { void apply([t], []); setInput('') }
  }

  // A label on only some of the items is not done: it stays offered, so the
  // rest can have it. Only the first 30 are read, so past that no label is
  // known to be on all of them.
  const onAll = [...held].filter(([, n]) => n >= paths.length).map(([t]) => t)
  const onSome = [...held].filter(([, n]) => n < paths.length)
  const counted = paths.length <= 30

  return (
    <>
      <div className="tag-pop-head">
        <span className="field-label" id={headId}>Labels for {paths.length === 1 ? (items ? paths[0] : shown(paths[0])).split('/').pop() : `${paths.length} items`}</span>
        {busy && <Loader inline size={12} />}
        <PopoverClose render={<Button variant="secondary" size="sm" />}>Close</PopoverClose>
      </div>
      {keptByStudio && (
        <p className="muted tag-note">Saved in the Studio, not on the files.</p>
      )}
      {paths.length > 1000 && (
        <p className="muted tag-note">Labels apply to the first 1,000 selected items per action.</p>
      )}
      {onAll.length > 0 && (
        <div className="tag-row">
          {onAll.map(t => (
            <span key={t} className="tag-pill on">
              {t}
              <IconButton className="tag-remove" size="xs" icon={<CloseIcon />} label="Remove label" onClick={() => void apply([], [t])} disabled={busy} />
            </span>
          ))}
        </div>
      )}
      {onSome.length > 0 && (
        <>
          <div className="field-label">On some of these items</div>
          <div className="tag-row">
            {onSome.map(([t, n]) => (
              <span key={t} className="tag-pill partial">
                <button className="tag-add-rest" onClick={() => void apply([t], [])} disabled={busy}
                  title="Add this label to all the selected items">
                  {t}{counted && <span className="tag-count"> {n} of {paths.length}</span>}
                </button>
                <IconButton className="tag-remove" size="xs" icon={<CloseIcon />} label="Remove label from all of them" onClick={() => void apply([], [t])} disabled={busy} />
              </span>
            ))}
          </div>
        </>
      )}
      {vocab.filter(v => !held.has(v.tag)).length > 0 && (
        <>
          <div className="field-label">Existing labels</div>
          <div className="tag-row">
            {vocab.filter(v => !held.has(v.tag)).slice(0, 14).map(v => (
              <button key={v.tag} className="tag-pill" onClick={() => void apply([v.tag], [])} disabled={busy}>
                {v.tag} <span className="tag-count">{v.count}</span>
              </button>
            ))}
          </div>
        </>
      )}
      <label className="field-label" htmlFor={inputId}>New label</label>
      <div className="url-row">
        <Input id={inputId} size="sm" value={input} onChange={e => setInput(e.target.value)}
          onKeyDown={e => e.key === 'Enter' && addFromInput()} placeholder="e.g. validated, research, experiment" />
        <Button variant="primary" size="sm" onClick={addFromInput} disabled={busy || !input.trim()}>Add</Button>
      </div>
      {error && <Callout tone="error" size="sm" className="tag-note">{error}</Callout>}
    </>
  )
}
