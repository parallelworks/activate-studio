import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Button, Callout, Modal } from '@parallelworks/ui'
import { CheckIcon } from '@parallelworks/ui/icons'
import { api, type TextSaved } from '../api'
import { useShownPath } from '../libraryPath'
import { copyName, NO_BASE, textBytes, TextConflict, TEXT_MAX, toFile, type TextForm } from '../textFiles'
import { holdUnsaved } from '../unsaved'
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
export function TextEditor({ open, onClose, onSaved, onCopied, outside = 0 }: {
  open: OpenText
  /** Counts the changes seen to the file while it is open here (the
   *  viewer follows it): each one is looked at, and one that is not this
   *  editor's own save is said in a line, the text typed kept. */
  outside?: number
  /** The editor is done: the file's view comes back. */
  onClose: () => void
  /** The file has these bytes now. */
  onSaved: (saved: TextSaved) => void | Promise<void>
  /** The text went into a file of its own beside this one. */
  onCopied: (saved: TextSaved) => void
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
  // The file's version and text as last opened or saved here.
  const base = useRef({ version: open.version, text: open.text })
  const [dirty, setDirty] = useState(false)
  const [busy, setBusy] = useState(false)
  const working = useRef(false)
  const [error, setError] = useState('')
  const [leaving, setLeaving] = useState<{ then: () => void } | null>(null)
  // The file changed, or went, after it was opened here: said until a
  // save settles it.
  const [elsewhere, setElsewhere] = useState<'changed' | 'missing' | null>(null)
  useEffect(() => {
    if (!outside) return
    let live = true
    api.textFile(open.path).then(
      t => { if (live) setElsewhere(t.version === base.current.version ? null : 'changed') },
      e => { if (live && (e as { status?: number })?.status === 404) setElsewhere('missing') },
    )
    return () => { live = false }
  }, [outside, open.path])
  const [conflict, setConflict] = useState<{ state: 'changed' | 'missing'; version?: string; stay: boolean; then?: () => void } | null>(null)

  const text = () => ed.current?.text() ?? area.current?.value ?? base.current.text
  const typed = () => { setDirty(text() !== base.current.text); setError('') }
  const typedRef = useRef(typed)
  typedRef.current = typed

  const name = shown(open.path)
  const label = `Text of ${name}`
  useEffect(() => {
    let gone = false
    let made: CodeEditor | null = null
    loadCodeEditor().then(m => {
      if (gone || !host.current) return
      made = m.makeCodeEditor({ parent: host.current, doc: base.current.text, language, label, wrap, changed: () => typedRef.current() })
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

  // Nothing is in the way of leaving any more, at once: what is run next
  // may look before the next render.
  const release = useRef<() => void>(() => {})
  useLayoutEffect(() => {
    if (!dirty) return
    release.current = holdUnsaved({ path: open.path, ask: then => setLeaving({ then }) })
    return () => release.current()
  }, [dirty, open.path])
  useEffect(() => {
    if (!dirty) return
    const stop = (e: BeforeUnloadEvent) => { e.preventDefault(); e.returnValue = '' }
    window.addEventListener('beforeunload', stop)
    return () => window.removeEventListener('beforeunload', stop)
  }, [dirty])

  const close = (then?: () => void) => {
    release.current()
    setLeaving(null)
    setConflict(null)
    onClose()
    then?.()
  }

  /** One thing at a time, with its error shown. */
  const work = async (run: () => Promise<void>) => {
    if (working.current) return
    working.current = true
    setBusy(true)
    setError('')
    try { await run() } catch (e) {
      setError(String((e as Error).message ?? e))
    } finally {
      working.current = false
      setBusy(false)
    }
  }

  /** Save over `version` of the file. `stay` keeps the editor open. */
  const put = async (version: string, stay: boolean, then?: () => void) => {
    const now = text()
    const bytes = toFile(now, open.form)
    if (textBytes(bytes) > TEXT_MAX) throw new Error('This is more than 1 MB of text, the most a file edited here may hold. Nothing was saved.')
    let r: TextSaved
    try {
      r = await api.saveText(open.path, bytes, version)
    } catch (e) {
      if (!(e instanceof TextConflict)) throw e
      setLeaving(null)
      if (e.state === 'exists') {
        // Made again since it went: what is there now is what would be
        // written over.
        const there = await api.textFile(open.path)
        setConflict({ state: 'changed', version: there.version, stay, then })
      } else setConflict({ state: e.state, version: e.version, stay, then })
      return
    }
    base.current = { version: r.version, text: now }
    setElsewhere(null)
    setConflict(null)
    setLeaving(null)
    const more = text() !== now
    if (!more) release.current()
    setDirty(more)
    await onSaved(r)
    if (more) return
    if (!stay) onClose()
    then?.()
  }
  const save = (stay: boolean, then?: () => void) => {
    if (text() === base.current.text) { if (!stay) close(then); return }
    void work(() => put(base.current.version, stay, then))
  }
  const overwrite = () => {
    const c = conflict
    if (c) void work(() => put(c.state === 'missing' ? NO_BASE : c.version ?? base.current.version, c.stay, c.then))
  }
  const saveCopy = () => {
    const c = conflict
    if (!c) return
    void work(async () => {
      for (let n = 1; ; n++) {
        try {
          const r = await api.saveText(copyName(open.path, n), toFile(text(), open.form), NO_BASE)
          release.current()
          onCopied(r)
          close(c.then)
          return
        } catch (e) {
          if (!(e instanceof TextConflict) || e.state !== 'exists' || n >= 50) throw e
        }
      }
    })
  }

  const saveRef = useRef(save)
  saveRef.current = save
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 's') return
      // Not from another page, where the Library is there but hidden.
      if (root.current?.closest('.view.hidden')) return
      e.preventDefault()
      saveRef.current(true)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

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
          <Button variant="outline" size="sm" disabled={busy} onClick={() => { if (dirty) setLeaving({ then: () => {} }); else close() }}>{dirty ? 'Cancel' : 'Close'}</Button>
          <Button variant="primary" size="sm" loading={busy} disabled={!dirty} title={`Save and show the file. ${SAVE_KEYS} saves and keeps editing.`} onClick={() => save(false)}>Save</Button>
        </span>
      </div>
      <TextNote path={open.path} />
      {error && !conflict && !leaving && <Callout tone="error" size="sm" className="text-editor-error">{error}</Callout>}
      {elsewhere && (
        <p role="status" className="text-editor-elsewhere">
          {elsewhere === 'missing' ? 'This file was moved or deleted after you opened it.' : 'This file was changed elsewhere after you opened it.'}
          {' '}{dirty ? 'Your text is kept; Save asks which to keep.' : 'Close shows it as it is now.'}
        </p>
      )}
      {plain
        ? (
          <textarea
            ref={area}
            className="text-editor-area"
            aria-label={label}
            defaultValue={base.current.text}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            autoComplete="off"
            onChange={typed}
          />
        )
        : <div ref={host} className="text-editor-code" data-language={language} />}
      <Modal
        open={leaving !== null && !conflict}
        onClose={() => setLeaving(null)}
        alert
        size="sm"
        title="Save your changes?"
        description={name}
        footer={
          <>
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setLeaving(null)}>Keep editing</Button>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => close(leaving?.then)}>Discard</Button>
            <Button variant="primary" size="sm" loading={busy} onClick={() => save(false, leaving?.then)}>Save</Button>
          </>
        }
      >
        <p className="text-editor-ask">They are not saved yet.</p>
        {error && <Callout tone="error" size="sm">{error}</Callout>}
      </Modal>
      <Modal
        open={conflict !== null}
        onClose={() => { if (!busy) setConflict(null) }}
        alert
        size="md"
        title={conflict?.state === 'missing' ? 'This file was moved or deleted after you opened it' : 'This file changed after you opened it'}
        description={name}
        footer={
          <div className="text-editor-choices">
            <Button variant="ghost" size="sm" disabled={busy} onClick={() => setConflict(null)}>Keep editing</Button>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => close(conflict?.then)}>{conflict?.state === 'missing' ? 'Discard mine' : 'Keep theirs'}</Button>
            <Button variant="outline" size="sm" disabled={busy} onClick={overwrite}>{conflict?.state === 'missing' ? 'Make it again' : 'Overwrite'}</Button>
            <Button variant="primary" size="sm" disabled={busy} loading={busy} onClick={saveCopy}>Save mine as a copy</Button>
          </div>
        }
      >
        <p className="text-editor-ask">
          {conflict?.state === 'missing'
            ? 'Nothing was saved. Save what you have as a copy beside it, make the file again with what you have, or discard it.'
            : 'Nothing was saved, so what is there now is not lost. Save what you have as a copy beside it, keep what is there and discard yours, or overwrite it with yours.'}
        </p>
        {error && <Callout tone="error" size="sm">{error}</Callout>}
      </Modal>
    </div>
  )
}

