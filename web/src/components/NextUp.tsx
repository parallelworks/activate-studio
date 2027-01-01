import { useChat } from '@parallelworks/ui/ai'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { currentLibrary, setLibrary } from '../api'
import { buildOpenHash } from '../nav'
import { onSent } from '../pwcode/sessionSent'
import { leaveUnsaved } from '../unsaved'

/**
 * What to type next. When a turn ends, the server reads the tool calls it
 * just stored and offers up to three specific follow-ups: follow the run
 * that was launched, open the file the search cited, run the workflow
 * that was inspected. The first one becomes the composer's placeholder
 * while the box is empty, and Tab fills it in, as in a terminal that
 * completes a command; the others sit as chips above the composer. Typing
 * anything hides them, and a reply that asked a question offers nothing.
 * They are the last reply's alone: sending the next message, or going to
 * another chat, takes them away until that one's come.
 * The composer belongs to the chat package, so this attaches to its
 * textarea from outside, the same way the slash palette does.
 *
 * A file the turn wrote is a chip of its own kind ("open"): a click opens
 * it in the Library viewer, in the library it was written to, and sends
 * nothing. One document written in several formats is one chip, which
 * opens the rendered one and names the rest in its title; past two, the
 * last chip opens the folder the files went to.
 */
interface Suggestion {
  text: string
  why: string
  kind?: 'open'
  path?: string
  lib?: string
  title?: string
  also?: string[]
  folder?: boolean
}

/** A file name cut in its middle to fit max characters, so its end and
 *  extension stay readable: "a-very-long-rep…quarter.pdf". */
export function middleCut(name: string, max = 32): string {
  const chars = [...name]
  if (chars.length <= max) return name
  const dot = name.lastIndexOf('.')
  const ext = dot > 0 && name.length - dot <= 8 ? [...name.slice(dot)].length : 0
  const tail = Math.min(chars.length - 1, ext + Math.max(4, Math.floor((max - ext) / 3)))
  const head = max - 1 - tail
  return chars.slice(0, head).join('') + '…' + chars.slice(chars.length - tail).join('')
}

/** Opens a written file, or the folder of several, in the Library viewer.
 *  A file the chat placed in the main library names no library, so the
 *  main one is chosen when another is open. */
export function openWritten(s: Suggestion): void {
  leaveUnsaved(() => goToWritten(s))
}
function goToWritten(s: Suggestion): void {
  const lib = s.lib || 'kb'
  const cur = currentLibrary()
  if (cur !== 'all' && cur !== lib) setLibrary(lib)
  const hash = s.path ? buildOpenHash({ kind: 'file', target: s.path, ...(s.lib ? { lib: s.lib } : {}) }) : '#view=library'
  if (location.hash === hash) window.dispatchEvent(new HashChangeEvent('hashchange'))
  else location.hash = hash
}

/** The message box of the chat on screen. The piko chats opened last stay
 *  drawn, hidden, each with a box of its own (ChatView). */
const boxOnScreen = (root: HTMLElement): HTMLTextAreaElement | null =>
  [...root.querySelectorAll('textarea')].find(ta => {
    for (let e: HTMLElement | null = ta; e && e !== root; e = e.parentElement) if (e.style.display === 'none') return false
    return true
  }) ?? null

/** No suggestions, the same list where there were none. */
const none = (was: Suggestion[]): Suggestion[] => (was.length ? [] : was)

export function NextUp({ canvas }: { canvas: React.RefObject<HTMLDivElement | null> }) {
  const { currentConversation, isStreaming } = useChat()
  const [items, setItems] = useState<Suggestion[]>([])
  const [empty, setEmpty] = useState(true)
  const [pos, setPos] = useState<{ left: number; bottom: number; width: number } | null>(null)
  const rowRef = useRef<HTMLDivElement>(null)
  const taRef = useRef<HTMLTextAreaElement | null>(null)
  // The box attached to, as state: a chat opened from the list draws a new
  // one, whose placeholder is still its own.
  const [box, setBox] = useState<HTMLTextAreaElement | null>(null)
  // The placeholder put in the box and the box's own, which it gets back.
  const lent = useRef<{ text: string; own: string } | null>(null)
  const seen = useRef<string | null>(null)
  const said = items.filter(s => s.kind !== 'open')
  const opens = items.filter(s => s.kind === 'open')
  const itemsRef = useRef<Suggestion[]>([])
  itemsRef.current = said
  const placeholder = said[0]?.text ?? ''

  const msgs = currentConversation?.messages ?? []
  const last = msgs[msgs.length - 1]
  const convId = currentConversation?.id ?? null
  const lastKey = last ? `${convId}:${last.id}:${last.role}` : null

  useEffect(() => {
    if (isStreaming || !convId || last?.role !== 'assistant') { seen.current = null; setItems(none); return }
    if (seen.current === lastKey) return
    seen.current = lastKey
    setItems(none)
    // An answer that comes after the chat has moved on is not for this one.
    const mine = () => seen.current === lastKey
    fetch(`/api/chat/suggestions?conversation=${encodeURIComponent(convId)}`).then(r => r.json())
      .then(d => {
        if (!mine()) return
        const all: Suggestion[] = Array.isArray(d.suggestions) ? d.suggestions : []
        setItems([...all.filter(s => s.kind !== 'open').slice(0, 3), ...all.filter(s => s.kind === 'open').slice(0, 2)])
      })
      .catch(() => { if (mine()) setItems([]) })
  }, [isStreaming, convId, lastKey, last?.role])

  // A piko session runs its turns itself: what was offered after the last
  // turn the provider saw goes as the session is sent another.
  useEffect(() => convId ? onSent(convId, () => { seen.current = null; setItems(none) }) : undefined, [convId])

  // Sending, or a draft put in the box, changes it with no input event, so
  // what it holds is read again as the chat changes too, and which box is
  // the one on screen.
  const attachRef = useRef<() => void>(() => {})
  useEffect(() => { attachRef.current(); if (taRef.current) setEmpty(!taRef.current.value) })

  const fill = (text: string) => {
    const ta = taRef.current
    if (!ta) return
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(ta, text)
    ta.dispatchEvent(new Event('input', { bubbles: true }))
    ta.focus()
    ta.setSelectionRange(text.length, text.length)
    setItems([])
  }

  // Attach to the composer, follow it across remounts, and own its
  // placeholder only while a suggestion is showing and the box is empty.
  useEffect(() => {
    const root = canvas.current
    if (!root) return
    let detach: (() => void) | null = null
    // Above the whole composer dock, not the box alone: the dock's notices
    // (a Not sent card among them) sit over the box and must stay readable.
    const dockOf = (ta: HTMLTextAreaElement) => ta.closest<HTMLElement>('.chat-composer-dock')
    const place = (ta: HTMLTextAreaElement) => {
      const c = root.getBoundingClientRect(); const t = ta.getBoundingClientRect()
      const dock = dockOf(ta)
      const above = dock ? dock.getBoundingClientRect().top : t.top - 8
      const at = { left: t.left - c.left, bottom: c.bottom - above, width: Math.min(720, Math.max(320, t.width)) }
      setPos(was => (was && was.left === at.left && was.bottom === at.bottom && was.width === at.width ? was : at))
    }
    const attach = () => {
      const ta = boxOnScreen(root)
      if (!ta || ta === taRef.current) { if (ta) { setEmpty(!ta.value); place(ta) } return }
      detach?.()
      taRef.current = ta
      setBox(ta)
      setEmpty(!ta.value)
      place(ta)
      const onInput = () => { setEmpty(!ta.value); place(ta) }
      const onKey = (e: KeyboardEvent) => {
        if (e.key !== 'Tab' || e.shiftKey || ta.value) return
        const first = itemsRef.current[0]
        if (!first) return
        e.preventDefault()
        fill(first.text)
      }
      ta.addEventListener('input', onInput)
      ta.addEventListener('keydown', onKey)
      // The box grows when a long placeholder wraps, after it was placed.
      const sized = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => place(ta))
      sized?.observe(ta)
      // A notice coming or going changes the dock's height, not the box's.
      const dock = dockOf(ta)
      if (dock) sized?.observe(dock)
      detach = () => {
        // A box left, hidden or not, says its own words again.
        if (lent.current && ta.getAttribute('placeholder') === lent.current.text) ta.setAttribute('placeholder', lent.current.own)
        lent.current = null
        ta.removeEventListener('input', onInput); ta.removeEventListener('keydown', onKey); sized?.disconnect(); taRef.current = null
      }
    }
    attachRef.current = attach
    attach()
    const obs = new MutationObserver(attach)
    obs.observe(root, { childList: true, subtree: true })
    const onResize = () => { if (taRef.current) place(taRef.current) }
    window.addEventListener('resize', onResize)
    return () => { attachRef.current = () => {}; obs.disconnect(); detach?.(); window.removeEventListener('resize', onResize) }
  }, [canvas])

  useEffect(() => {
    if (!box || box !== taRef.current) return
    const now = box.getAttribute('placeholder') ?? ''
    // One the box was given since is its own.
    const own = lent.current?.text === now ? lent.current.own : now
    const text = placeholder && empty ? `${placeholder}  (Tab)` : own
    if (text !== now) box.setAttribute('placeholder', text)
    lent.current = text === own ? null : { text, own }
  }, [box, placeholder, empty])

  // The end of the thread leaves them their room (styles.css, --next-up-h), as
  // tall as they are at this width and text size. It stays while they are
  // out of sight (something typed, scrolled up), so the thread does not move.
  const some = items.length > 0
  const drawn = some && empty && !!pos && !isStreaming
  useLayoutEffect(() => {
    const c = canvas.current, row = rowRef.current
    if (!drawn || !c || !row) return
    const size = () => { if (row.offsetHeight) c.style.setProperty('--next-up-h', `${row.offsetHeight}px`) }
    size()
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(size)
    ro?.observe(row)
    return () => ro?.disconnect()
  }, [canvas, drawn])
  useLayoutEffect(() => {
    const c = canvas.current
    if (some) return () => { c?.style.removeProperty('--next-up-h') }
  }, [canvas, some])

  if (!drawn || !pos) return null
  return (
    <div ref={rowRef} className="next-up" style={{ left: pos.left, bottom: pos.bottom, width: pos.width }} role="group" aria-label="Suggested next messages">
      {said.map(s => (
        <button key={s.text} className="next-up-chip" title={`Because ${s.why}`} onMouseDown={e => { e.preventDefault(); fill(s.text) }}>{s.text}</button>
      ))}
      {opens.map(s => (
        <button key={`open:${s.lib ?? ''}:${s.path}:${s.text}`} type="button" className="next-up-chip next-up-open" title={s.title} aria-label={s.title}
          onClick={() => openWritten(s)}>
          {s.folder ? FOLDER : FILE}
          <span>{s.folder ? s.text : middleCut(s.text)}</span>
          {s.also?.length ? <span className="next-up-also" aria-hidden="true">+{s.also.map(a => a.slice(a.lastIndexOf('.') + 1)).join(' ')}</span> : null}
        </button>
      ))}
    </div>
  )
}

const FILE = <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true"><path d="M4 1.8h5l3 3v9.4H4z" /><path d="M9 1.8v3h3" /></svg>
const FOLDER = <svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true"><path d="M1.8 4.2h4.4l1.4 1.6h6.6v7.4H1.8z" /></svg>
