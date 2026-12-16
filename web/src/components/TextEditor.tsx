import { useEffect, useRef, useState } from 'react'
import { Button } from '@parallelworks/ui'
import { CheckIcon } from '@parallelworks/ui/icons'
import type { TextSaved } from '../api'
import { useShownPath } from '../libraryPath'
import { toFile, type TextForm } from '../textFiles'
import { useEditSession } from './EditSession'
import { languageOf, wrapsAtFirst } from '../codeLanguage'
import type { CodeEditor } from '../codeEditor'
import { TextNote } from './TextNote'

export interface OpenText {
  path: string
  text: string
  form: TextForm
  version: string
}

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
const SAVE_KEYS = isMac ? 'Cmd+S' : 'Ctrl+S'
const FIND_KEYS = isMac ? 'Cmd+F' : 'Ctrl+F'

/** The editor's own script, loaded the first time a file is edited. Asked
 *  for as soon as an edit starts, while the file's text is fetched. */
export const loadCodeEditor = () => import('../codeEditor')

/**
 * A text file being edited: a code editor with line numbers, highlighting
 * by the file's kind, and find and replace, with Save and Cancel. Should
 * its script not load, a plain field takes its place. A save names the
 * version the file was opened at, so one made on top of somebody else's
 * change is refused and the person says which is kept.
 */
export function TextEditor({ open, onClose, onSaved, onCopied, other, outside }: {
  open: OpenText
  /** The editor is done: the file's view comes back. */
  onClose: () => void
  /** The file has these bytes now. */
  onSaved: (saved: TextSaved) => void | Promise<void>
  /** The text went into a file of its own beside this one. */
  onCopied: (saved: TextSaved) => void
  /** The same file in another editor (a table as a table), one click away;
   *  changes not saved are asked about first. */
  other?: { label: string; title: string; open: () => void }
  /** Changes seen to the file while it is open here (useEditSession). */
  outside?: number
}) {
  const shown = useShownPath()
  const root = useRef<HTMLDivElement>(null)
  const host = useRef<HTMLDivElement>(null)
  const area = useRef<HTMLTextAreaElement>(null)
  const ed = useRef<CodeEditor | null>(null)
  const language = languageOf(open.path)
  const [wrap, setWrap] = useState(() => wrapsAtFirst(language))
  const [ready, setReady] = useState(false)
  const [plain, setPlain] = useState(false)
  const name = shown(open.path)
  const label = `Text of ${name}`
  const text = () => ed.current?.text() ?? area.current?.value ?? open.text
  const session = useEditSession({
    path: open.path, name, version: open.version, initial: open.text, value: text,
    toFile: t => toFile(t, open.form), root, onClose, onSaved, onCopied, outside,
  })
  const { dirty, busy } = session
  const typedRef = useRef(session.changed)
  typedRef.current = session.changed

  useEffect(() => {
    let gone = false
    let made: CodeEditor | null = null
    loadCodeEditor().then(m => {
      if (gone || !host.current) return
      made = m.makeCodeEditor({ parent: host.current, doc: open.text, language, label, wrap, changed: () => typedRef.current() })
      ed.current = made
      setReady(true)
      made.focus()
    }, () => { if (!gone) setPlain(true) })
    return () => { gone = true; made?.destroy(); ed.current = null }
    // Made once, for the file the editor was opened on (the editor is
    // keyed by its path).
  }, [])
  useEffect(() => { if (plain) area.current?.focus({ preventScroll: true }) }, [plain])
  const toggleWrap = () => { const on = !wrap; setWrap(on); ed.current?.wrap(on) }

  return (
    <div className="viewer text-editor" ref={root}>
      <div className="viewer-head">
        <span className="viewer-path">{name}</span>
        <span className="viewer-meta">
          <span role="status" className="text-editor-state">{busy ? 'Saving…' : dirty ? 'Not saved' : ''}</span>
          {ready && <>
            <Button variant="secondary" size="sm" title={`Find and replace in this file (${FIND_KEYS})`} onClick={() => ed.current?.find()}>Find</Button>
            <Button variant="secondary" size="sm" aria-pressed={wrap} icon={wrap ? <CheckIcon aria-hidden /> : undefined} title={wrap ? 'Long lines wrap. Click to keep each line on one row.' : 'Long lines scroll sideways. Click to wrap them.'} onClick={toggleWrap}>Wrap</Button>
          </>}
          {other && <Button variant="secondary" size="sm" disabled={busy} title={other.title} onClick={() => session.leave(other.open)}>{other.label}</Button>}
          <Button variant="outline" size="sm" disabled={busy} onClick={() => session.leave()}>{dirty ? 'Cancel' : 'Close'}</Button>
          <Button variant="primary" size="sm" loading={busy} disabled={!dirty} title={`Save and show the file. ${SAVE_KEYS} saves and keeps editing.`} onClick={() => session.save(false)}>Save</Button>
        </span>
      </div>
      <TextNote path={open.path} />
      {session.errorLine}
      {plain
        ? (
          <textarea
            ref={area}
            className="text-editor-area"
            aria-label={label}
            defaultValue={open.text}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            autoComplete="off"
            onChange={session.changed}
          />
        )
        : <div ref={host} className="text-editor-code" data-language={language} />}
      {session.dialogs}
    </div>
  )
}

