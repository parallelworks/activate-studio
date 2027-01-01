import { type ReactNode, type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Button, Callout, Modal } from '@parallelworks/ui'
import { api, type TextSaved } from '../api'
import { copyName, NO_BASE, textBytes, TextConflict, TEXT_MAX } from '../textFiles'
import { holdUnsaved } from '../unsaved'

/**
 * Saving a file being edited, as the text editor and the table editor do:
 * a save names the version the file was opened at, so one made on top of
 * somebody else's change is refused and the person says which is kept
 * (theirs, mine over it, or mine as a copy beside it). While there are
 * changes not saved, leaving asks first. Ctrl+S or Cmd+S saves and keeps
 * editing.
 */
export function useEditSession(o: {
  path: string
  /** Shown in the dialogs. */
  name: string
  version: string
  /** What the editor holds when opened, in the form `value` gives. */
  initial: string
  /** What the editor holds now. */
  value: () => string
  /** The file's bytes for a value. */
  toFile: (value: string) => string
  /** The editor's outermost element: Ctrl+S is not taken from a page where it is hidden. */
  root: RefObject<HTMLElement | null>
  onClose: () => void
  onSaved: (saved: TextSaved) => void | Promise<void>
  onCopied: (saved: TextSaved) => void
  /** Counts the changes seen to the file while it is open here (the
   *  viewer follows it): each one is looked at, and one that is not this
   *  editor's own save is said in a line, the value kept. */
  outside?: number
}) {
  const opts = useRef(o)
  opts.current = o
  // The file's version and value as last opened or saved here.
  const base = useRef({ version: o.version, value: o.initial })
  const [dirty, setDirty] = useState(false)
  const [busy, setBusy] = useState(false)
  const working = useRef(false)
  const [error, setError] = useState('')
  // Leaving asked: `stay` where the person keeps editing; `page` where the
  // page itself goes (leavePage).
  const [leaving, setLeaving] = useState<{ then: () => void; stay?: () => void; page?: boolean } | null>(null)
  const [conflict, setConflict] = useState<{ state: 'changed' | 'missing'; version?: string; stay: boolean; then?: () => void } | null>(null)
  const { path } = o

  // The file changed, or went, after it was opened here: said until a
  // save settles it.
  const [elsewhere, setElsewhere] = useState<'changed' | 'missing' | null>(null)
  const outside = o.outside ?? 0
  useEffect(() => {
    if (!outside) return
    let live = true
    api.textFile(path, true).then(
      t => { if (live) setElsewhere(t.version === base.current.version ? null : 'changed') },
      e => { if (live && (e as { status?: number })?.status === 404) setElsewhere('missing') },
    )
    return () => { live = false }
  }, [outside, path])

  /** The editor's value changed. */
  const changed = () => { setDirty(opts.current.value() !== base.current.value); setError('') }

  // Nothing is in the way of leaving any more, at once: what is run next
  // may look before the next render.
  const release = useRef<() => void>(() => {})
  // Whether the text is held: the browser's own question on leaving stands
  // down at once when it is saved or dropped, so a reload or move asked for
  // right after does not meet it.
  const holding = useRef(false)
  useLayoutEffect(() => {
    if (!dirty) return
    const drop = holdUnsaved({ path, ask: (then, o) => setLeaving({ then, stay: o?.stay, page: o?.page }) })
    holding.current = true
    release.current = () => { holding.current = false; drop() }
    return () => release.current()
  }, [dirty, path])
  useEffect(() => {
    if (!dirty) return
    const stop = (e: BeforeUnloadEvent) => { if (!holding.current) return; e.preventDefault(); e.returnValue = '' }
    window.addEventListener('beforeunload', stop)
    return () => window.removeEventListener('beforeunload', stop)
  }, [dirty])

  /** The person keeps editing: whatever asked is told. */
  const stayHere = () => {
    const stay = leaving?.stay
    setLeaving(null)
    stay?.()
  }

  const close = (then?: () => void) => {
    release.current()
    setLeaving(null)
    setConflict(null)
    opts.current.onClose()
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

  /** Save over `version` of the file. `stay` keeps the editor open. With
   *  `held`, a change made elsewhere keeps editing and `held` is told,
   *  rather than going on to `then` once it is settled. */
  const put = async (version: string, stay: boolean, then?: () => void, held?: () => void) => {
    const { value, toFile, onSaved, onClose } = opts.current
    const now = value()
    const bytes = toFile(now)
    if (textBytes(bytes) > TEXT_MAX) throw new Error('This is more than 1 MB of text, the most a file edited here may hold. Nothing was saved.')
    let r: TextSaved
    try {
      r = await api.saveText(path, bytes, version)
    } catch (e) {
      if (!(e instanceof TextConflict)) throw e
      setLeaving(null)
      if (held) { stay = true; then = undefined; held() }
      if (e.state === 'exists') {
        // Made again since it went: what is there now is what would be
        // written over.
        const there = await api.textFile(path)
        setConflict({ state: 'changed', version: there.version, stay, then })
      } else setConflict({ state: e.state, version: e.version, stay, then })
      return
    }
    base.current = { version: r.version, value: now }
    setElsewhere(null)
    setConflict(null)
    setLeaving(null)
    const more = opts.current.value() !== now
    if (!more) release.current()
    setDirty(more)
    await onSaved(r)
    // More was typed while it saved: that is not saved yet, so the page
    // stays, as with Keep editing.
    if (more) { held?.(); return }
    if (!stay) onClose()
    then?.()
  }
  const save = (stay: boolean, then?: () => void, held?: () => void) => {
    if (opts.current.value() === base.current.value) { if (!stay) close(then); return }
    void work(() => put(base.current.version, stay, then, held))
  }
  const overwrite = () => {
    const c = conflict
    if (c) void work(() => put(c.state === 'missing' ? NO_BASE : c.version ?? base.current.version, c.stay, c.then))
  }
  const saveCopy = () => {
    const c = conflict
    if (!c) return
    void work(async () => {
      const { value, toFile, onCopied } = opts.current
      for (let n = 1; ; n++) {
        try {
          const r = await api.saveText(copyName(path, n), toFile(value()), NO_BASE)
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
  /** Leave the editor and then `then`: asked first while there are changes. */
  const leave = (then: () => void = () => {}) => { if (dirty) setLeaving({ then }); else close(then) }

  const saveRef = useRef(save)
  saveRef.current = save
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 's') return
      // Not from another page, where the Library is there but hidden.
      if (opts.current.root.current?.closest('.view.hidden')) return
      e.preventDefault()
      saveRef.current(true)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const name = o.name
  const dialogs: ReactNode = (
    <>
      <Modal
        open={leaving !== null && !conflict}
        onClose={stayHere}
        alert
        size="sm"
        title="Save your changes?"
        description={name}
        footer={
          <>
            <Button variant="ghost" size="sm" disabled={busy} onClick={stayHere}>Keep editing</Button>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => close(leaving?.then)}>Discard</Button>
            <Button variant="primary" size="sm" loading={busy} onClick={() => save(false, leaving?.then, leaving?.page ? leaving.stay : undefined)}>Save</Button>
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
    </>
  )

  /** The error line under the header, when no dialog shows it, and the
   *  line that says the file changed elsewhere. */
  const errorLine = (
    <>
      {error && !conflict && !leaving && <Callout tone="error" size="sm" className="text-editor-error">{error}</Callout>}
      {elsewhere && (
        <p role="status" className="text-editor-elsewhere">
          {elsewhere === 'missing' ? 'This file was moved or deleted after you opened it.' : 'This file was changed elsewhere after you opened it.'}
          {' '}{dirty ? 'Your changes are kept; Save asks which to keep.' : 'Close shows it as it is now.'}
        </p>
      )}
    </>
  )

  return { dirty, busy, changed, save, leave, close, dialogs, errorLine }
}
