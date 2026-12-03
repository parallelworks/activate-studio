import { useEffect, useState } from 'react'
import { Button, Popover, PopoverClose, Radio, RadioGroup } from '@parallelworks/ui'
import { useAppConfig } from '../config'
import { libraryLabel } from '../libraryLabel'

/** A place a chat is saved, as GET and POST /api/chat/conversations/{id}/save give it. */
export interface ChatDest {
  library: string
  label: string
  /** The transcript's path in the library, under chat-sessions/. */
  path: string
  /** The person's own space, closed to other accounts. */
  space: boolean
  /** The main library of a Studio others sign in to. */
  shared: boolean
  /** Who can read the copy there, in a sentence; "" where it is the person's alone on a Studio of one. */
  readers?: string
  /** Saving again replaces the copy there; false where the person may only add files. */
  replaces?: boolean
}

/** The routes' answer: the place chosen (or the default) and every place the person may choose. */
export interface ChatSave extends ChatDest {
  choices?: ChatDest[]
}

async function call(id: string, method: 'GET' | 'POST', library?: string): Promise<ChatSave> {
  const init: RequestInit = { method }
  if (method === 'POST' && library) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify({ library })
  }
  const r = await fetch(`/api/chat/conversations/${encodeURIComponent(id)}/save`, init)
  const body = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(typeof body?.error === 'string' ? body.error : `the Studio answered ${r.status}`)
  return body as ChatSave
}

/** A place's name as people read it everywhere: the library's own, marked
 *  as the shared main library, a bucket's or a machine's, where the
 *  Studio lists it; else the place's name, marked shared where it is the
 *  main library of a Studio others sign in to. */
function useDestName(): (d: ChatDest) => string {
  const { libraries, signIn } = useAppConfig()
  return d => {
    const lib = libraries?.find(l => l.id === d.library)
    return lib ? libraryLabel(lib, signIn) : libraryLabel({ label: d.label, primary: d.shared }, d.shared)
  }
}

/** A message as one sentence, ending with one period. */
const sentence = (m: string) => m.replace(/[.\s]*$/, '.')

/** Who can read the saved copy, in a sentence. */
export function readersNote(d: ChatDest): string {
  if (d.readers !== undefined) return d.readers
  if (d.space) return 'Only you can read it there.'
  if (d.shared) return 'Everyone who uses this Studio can read it there.'
  return ''
}

/** What saving again does there, in a sentence. */
export function againNote(d: ChatDest): string {
  return d.replaces === false
    ? 'A copy saved there before stays; only an administrator can replace it.'
    : 'Saving again replaces the copy.'
}

/**
 * Save to library: chats are not added to a library on their own, so this
 * saves a copy of the open one as Markdown in chat-sessions/ of a library
 * the person chooses: their own library by default, the shared main
 * library (which everyone who uses the Studio can read), or another they
 * may write in. The popover says where, and who can read it there, before
 * anything is written.
 */
export function SaveChatButton({ conversationId }: { conversationId: string }) {
  const [open, setOpen] = useState(false)
  const nameOf = useDestName()
  const [where, setWhere] = useState<ChatSave | null>(null)
  const [choice, setChoice] = useState('')
  const [saved, setSaved] = useState<ChatDest | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (!open) return
    let live = true
    setWhere(null); setSaved(null); setError('')
    call(conversationId, 'GET')
      .then(d => { if (live) { setWhere(d); setChoice(d.library) } })
      .catch(e => { if (live) setError(`Cannot save this chat: ${sentence((e as Error).message)}`) })
    return () => { live = false }
  }, [open, conversationId])

  const choices = where ? (where.choices?.length ? where.choices : [where]) : []
  const dest = choices.find(d => d.library === choice) ?? choices[0] ?? null

  const save = async () => {
    if (!dest) return
    setBusy(true); setError('')
    try {
      setSaved(await call(conversationId, 'POST', dest.library))
    } catch (e) {
      setError(`Not saved: ${sentence((e as Error).message)}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      title="Save this chat to a library"
      align="end"
      initialFocus="popup"
      className="scope-menu save-chat-menu"
      trigger={
        <button className="scope-btn" title="Save a copy of this chat to a library">
          <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4"><path d="M2.5 2.5h8.5l2.5 2.5v8.5h-11z"/><path d="M5 2.5v3.5h5V2.5M5 13.5V9.5h6v4"/></svg>
          <span className="persona-label">Save</span>
        </button>
      }
    >
      <div className="save-chat-body" aria-live="polite">
        {saved ? (
          <p>Saved to {nameOf(saved)} as <code>{saved.path}</code>. {readersNote(saved)}</p>
        ) : dest ? (
          <>
            {choices.length > 1 && (
              <RadioGroup className="save-chat-places" aria-label="Save to" value={dest.library} onValueChange={v => setChoice(String(v))}>
                {choices.map(d => (
                  <label key={d.library} className="save-chat-place">
                    <Radio value={d.library} aria-label={nameOf(d)} />
                    <span>
                      <span className="save-chat-place-name">{nameOf(d)}</span>
                      {readersNote(d) && <span className="save-chat-place-note muted">{readersNote(d)}</span>}
                    </span>
                  </label>
                ))}
              </RadioGroup>
            )}
            <p>Saves a copy of this chat to {nameOf(dest)} as <code>{dest.path}</code>.{choices.length > 1 ? '' : ` ${readersNote(dest)}`}</p>
            <p className="muted">Chats are not added to a library unless you save them. {againNote(dest)}</p>
          </>
        ) : !error ? <p className="muted">Finding where it goes…</p> : null}
        {error && <p role="alert">{error}</p>}
      </div>
      <div className="scope-menu-foot">
        {saved || !dest
          ? <span />
          : <Button size="sm" disabled={busy} onClick={() => void save()}>{busy ? 'Saving…' : 'Save'}</Button>}
        <PopoverClose render={<Button variant="secondary" size="sm" />}>{saved ? 'Done' : 'Cancel'}</PopoverClose>
      </div>
    </Popover>
  )
}
