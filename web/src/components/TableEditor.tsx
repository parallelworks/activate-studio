import { useMemo, useRef, useState } from 'react'
import { ActionMenu, Button, IconButton, type MenuEntry, menuDivider } from '@parallelworks/ui'
import { ChevronDownIcon, RedoIcon, UndoIcon } from '@parallelworks/ui/icons'
import type { TextSaved } from '../api'
import { useShownPath } from '../libraryPath'
import { type CsvDoc, deleteCols, deleteRows, insertCols, insertRows, setCells, widthOf, writeCsv } from '../csvDoc'
import { delimiterName, sheetOf } from './CsvTable'
import { useEditSession } from './EditSession'
import { type GridControl, type GridEditing, type GridSelection, SheetGrid } from './SheetGrid'
import { TextNote } from './TextNote'

/** A CSV or TSV file opened in the table editor, as read (csvDoc.ts). */
export interface OpenTable {
  path: string
  version: string
  /** The file's text as it was opened. */
  content: string
  doc: CsvDoc
}

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
const MOD = isMac ? 'Cmd' : 'Ctrl'
/** How a value is changed, on a touch screen or with a mouse. */
const HOW = typeof matchMedia !== 'undefined' && matchMedia('(pointer: coarse)').matches
  ? 'Tap a cell twice, or the bar above, to change a value; Rows and Columns add and delete.'
  : 'Type or double-click to change a value; the right button, or Rows and Columns, add and delete.'
/** Undo goes back this many changes. */
const UNDO_MAX = 200

/**
 * A CSV or TSV file edited as a table, in the spreadsheet grid: values
 * changed in place, rows and columns added and taken out, a block pasted
 * from a spreadsheet, with undo and redo. It saves as the text editor does
 * (EditSession.tsx), and writes the file back as it was wherever nothing
 * changed (csvDoc.ts). The text editor is one click away.
 */
export function TableEditor({ open, onClose, onSaved, onCopied, onAsText, outside }: {
  open: OpenTable
  onClose: () => void
  onSaved: (saved: TextSaved) => void | Promise<void>
  onCopied: (saved: TextSaved) => void
  /** The same file in the text editor. */
  onAsText: () => void
  /** Changes seen to the file while it is open here (useEditSession). */
  outside?: number
}) {
  const shown = useShownPath()
  const root = useRef<HTMLDivElement>(null)
  const name = shown(open.path)
  const suffix = open.path.slice(open.path.lastIndexOf('.')).toLowerCase()
  const now = useRef(open.doc)
  const [doc, setDoc] = useState(open.doc)
  const past = useRef<CsvDoc[]>([])
  const future = useRef<CsvDoc[]>([])
  const session = useEditSession({
    path: open.path, name, version: open.version, initial: open.content, value: () => writeCsv(now.current),
    toFile: v => v, root, onClose, onSaved, onCopied, outside,
  })
  const { dirty, busy } = session

  const show = (d: CsvDoc) => { now.current = d; setDoc(d); session.changed() }
  /** A change, which undo takes back. */
  const apply = (next: CsvDoc) => {
    if (next === now.current) return
    past.current.push(now.current)
    if (past.current.length > UNDO_MAX) past.current.shift()
    future.current = []
    show(next)
  }
  const undo = () => {
    const d = past.current.pop()
    if (!d) return
    future.current.push(now.current)
    show(d)
  }
  const redo = () => {
    const d = future.current.pop()
    if (!d) return
    past.current.push(now.current)
    show(d)
  }

  // A file with no rows shows one empty cell to start in.
  const rows = useMemo(() => doc.rows.length ? doc.rows.map(r => r.cells) : [['']], [doc])
  const data = useMemo(() => ({ ...sheetOf(rows, suffix), frozenRows: 1 }), [rows, suffix])
  const width = Math.max(1, widthOf(doc))

  const actions = (at: GridSelection, grid: GridControl): MenuEntry[] => {
    const n = at.rows.length
    const first = at.rows[0] ?? 0
    const last = Math.max(...at.rows, first)
    const cols = at.c2 - at.c1 + 1
    const every = at.c1 === 0 && at.c2 >= width - 1
    const s = (k: number, one: string, many: string) => k > 1 ? many.replace('#', String(k)) : one
    return [
      { label: s(n, 'Insert row above', 'Insert # rows above'), onClick: () => { apply(insertRows(now.current, first, n)); grid.select(first, at.c) } },
      { label: s(n, 'Insert row below', 'Insert # rows below'), onClick: () => { apply(insertRows(now.current, last + 1, n)); grid.select(last + 1, at.c) } },
      {
        label: s(n, 'Delete row', 'Delete # rows'), destructive: true,
        onClick: () => {
          apply(deleteRows(now.current, at.rows))
          grid.select(Math.max(0, Math.min(first, now.current.rows.length - 1)), at.c)
        },
      },
      menuDivider,
      { label: s(cols, 'Insert column left', 'Insert # columns left'), onClick: () => { apply(insertCols(now.current, at.c1, cols)); grid.select(at.r, at.c1) } },
      { label: s(cols, 'Insert column right', 'Insert # columns right'), onClick: () => { apply(insertCols(now.current, at.c2 + 1, cols)); grid.select(at.r, at.c2 + 1) } },
      { label: 'Rename column', description: 'Its name in the first row', onClick: () => grid.editCell(0, at.c) },
      {
        label: s(cols, 'Delete column', 'Delete # columns'), destructive: true,
        disabled: every, disabledReason: 'A table keeps at least one column.',
        onClick: () => { apply(deleteCols(now.current, at.c1, at.c2)); grid.select(at.r, Math.max(0, Math.min(at.c1, widthOf(now.current) - 1))) },
      },
    ]
  }

  const edit: GridEditing = {
    set: changes => apply(setCells(now.current, changes)),
    undo,
    redo,
    actions,
    tools: (at, grid) => {
      const items = actions(at, grid)
      const cut = items.indexOf(menuDivider)
      return (
        <>
          <IconButton variant="secondary" size="sm" icon={<UndoIcon />} label={`Undo (${MOD}+Z)`} disabled={!past.current.length} onClick={undo} />
          <IconButton variant="secondary" size="sm" icon={<RedoIcon />} label={`Redo (${MOD}+Shift+Z)`} disabled={!future.current.length} onClick={redo} />
          <ActionMenu label="Rows" items={items.slice(0, cut)} align="start"
            trigger={<Button variant="secondary" size="sm">Rows <ChevronDownIcon aria-hidden /></Button>} />
          <ActionMenu label="Columns" items={items.slice(cut + 1)} align="start"
            trigger={<Button variant="secondary" size="sm">Columns <ChevronDownIcon aria-hidden /></Button>} />
        </>
      )
    },
  }

  const body = Math.max(0, doc.rows.length - 1)
  return (
    <div className="viewer table-editor" ref={root}>
      <div className="viewer-head">
        <span className="viewer-path">{name}</span>
        <span className="viewer-meta">
          <span role="status" className="text-editor-state">{busy ? 'Saving…' : dirty ? 'Not saved' : ''}</span>
          <Button variant="secondary" size="sm" disabled={busy} title="Edit this file's text instead" onClick={() => session.leave(onAsText)}>Edit as text</Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => session.leave()}>{dirty ? 'Cancel' : 'Close'}</Button>
          <Button variant="primary" size="sm" loading={busy} disabled={!dirty} title={`Save and show the file. ${MOD}+S saves and keeps editing.`} onClick={() => session.save(false)}>Save</Button>
        </span>
      </div>
      <TextNote path={open.path} />
      {session.errorLine}
      <div className="table-editor-grid">
        <SheetGrid
          data={data}
          label={`Table ${name}`}
          sortable
          edit={edit}
          resetOn={open.path}
          note={`${body.toLocaleString()} ${body === 1 ? 'row' : 'rows'} under the header, ${width} ${width === 1 ? 'column' : 'columns'}, ${delimiterName(doc.delim)} separated. ${HOW}`}
        />
      </div>
      {session.dialogs}
    </div>
  )
}
