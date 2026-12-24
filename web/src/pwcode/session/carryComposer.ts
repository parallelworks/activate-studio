// A chat that becomes a piko chat: its first message goes in the Studio's own
// thread, whose box has the keyboard, and the piko session's view takes its
// place once the session is linked. That box goes with the thread, so focus
// fell to the page and what was typed meanwhile went nowhere. Here the box's
// text and its focus are carried to the session's box, with what was typed
// on the page in between, unless the person put the focus elsewhere first
// (a menu, another field, a selection): then only the text goes over.

import { readDraft } from '@parallelworks/ui/ai'
import { useEffect, useLayoutEffect } from 'react'
import { catchPageKeys, onThePage, putInBox, type PageKeys } from '../../chat/keepBox'

/** How long a carry lasts: it waits for the session's box, and keeps the
 *  keyboard there while the session starts, as the box is drawn again and
 *  turns disabled for a moment, which drops focus to the page. */
const CARRY_MS = 10000

/** Where ui's ChatInput keeps a box's unsent text: the start screen's under
 *  "new", a chat thread's under its id (its chatDraft; only readDraft is
 *  exported). */
const draftOf = (box: string | null) => `aiChatDraft:${box ?? 'new'}`

interface Carry {
  conversationId: string
  /** The Studio box's text, not yet in the session's box. */
  text: string
  /** The keyboard was the Studio box's: the session's box gets it, unless
   *  the person puts it elsewhere meanwhile. */
  focused: boolean
  /** What is typed on the page, where it reaches nothing. */
  keys: PageKeys
  /** The boxes the text came from (null: the start screen's), whose stored
   *  drafts go once it has landed, so that a New chat, or the thread shown
   *  again, does not open with it. A carry that runs out leaves them. */
  from: Set<string | null>
  until: number
  timer: ReturnType<typeof setTimeout>
}

let carry: Carry | null = null

/** Chats this page made, by when: the start screen becomes one of these
 *  as its first message makes it. */
const made = new Map<string, number>()

/** A chat was made here (the adapter's create): the start screen that
 *  sent its first message becomes it. */
export function chatMade(conversationId: string): void {
  made.set(conversationId, Date.now())
}

/** Whether the start screen became this chat just now: one made here
 *  within a carry's time, taken once. A chat opened from the list is
 *  none: the start screen's box, which may hold the words of a message
 *  that failed (ui's ChatInput puts those back where they were sent from),
 *  stays as it is. */
function becameFromStart(conversationId: string): boolean {
  const at = made.get(conversationId)
  made.delete(conversationId)
  return at !== undefined && Date.now() - at <= CARRY_MS
}

function drop() {
  if (!carry) return
  carry.keys.stop()
  clearTimeout(carry.timer)
  carry = null
}

/** The text each box of the Studio's (by its chat; null: the start screen)
 *  last held while ui's ChatInput had it stored as that box's draft. */
const stored = new Map<string | null, string>()

/** Notes what the box holds where it is stored as its draft: as it is
 *  typed, and as a key is pressed or the pointer goes down in it, before
 *  that sends it. Text the composer does not store (over its length limit,
 *  or with no storage to put it in) is never noted. */
function noteStored(from: string | null): void {
  const kept = readDraft(from ?? undefined)
  if (!kept) return
  for (const b of document.querySelectorAll<HTMLTextAreaElement>('.chat-canvas textarea')) {
    if (b.value === kept) { stored.set(from, kept); return }
  }
}

/** What a box of the Studio's holds unsent as it goes. ui's ChatInput stores
 *  a box's text as it is typed (draftOf) and lets it go the moment the box
 *  sends, before the box is drawn empty; the session view may come in that
 *  same render, and the thread go with its box still showing the message.
 *  That message is the chat's now, on its way (steered into the running
 *  reply, or sent after it), and it does not come back into a box: it is
 *  text that was stored, and whose draft went with the box still holding
 *  it. Words that were not sent ui puts back in the box, and stores again;
 *  words it never stored (too long, or no storage) stay. */
function unsent(box: HTMLTextAreaElement | undefined, from: string | null): string {
  const text = box?.value ?? ''
  return text && !readDraft(from ?? undefined) && stored.get(from) === text ? '' : text
}

/** Called as a box of the Studio's for a chat goes (still drawn): keeps what
 *  it holds, and whether it had the keyboard, for the chat's piko session
 *  view, and what is typed on the page until that view's box has it. The
 *  start screen and then the chat's thread may each go: the second adds to
 *  the first, and keeps its keyboard where the thread's box is gone already. */
export function carryFromStudioBox(conversationId: string, from: string | null = conversationId, canvas: ParentNode = document): void {
  // The box with the keyboard, else the last drawn: a canvas can hold more than one.
  const a = document.activeElement
  const boxes = [...canvas.querySelectorAll<HTMLTextAreaElement>('.chat-canvas textarea')]
  const box = boxes.find(b => b === a) ?? boxes[boxes.length - 1]
  const had = carry && carry.conversationId === conversationId && Date.now() < carry.until ? carry : null
  const v = unsent(box, from)
  if (had) {
    // The thread's box may hold the start screen's text already, brought on
    // by the composer itself (ui's ChatInput puts what was typed after Send
    // into the new chat's box): then it is that text, not more of it. A box
    // that goes again was drawn again with what it held, and the person may
    // have sent it from there: what it holds now is all of it.
    had.text = had.from.has(from) || v.startsWith(had.text) ? v : had.text + v
    had.focused = had.focused && (box ? a === box || onThePage() : onThePage())
    had.from.add(from)
    return
  }
  drop()
  carry = {
    conversationId,
    text: v,
    focused: !!box && a === box,
    // The Studio's own boxes for the chat, and the session's, are the swap's,
    // not the person's choice.
    keys: catchPageKeys({ ours: el => !!el.closest('.pwcode-session') || el.matches('.chat-canvas textarea') }),
    from: new Set([from]),
    until: Date.now() + CARRY_MS,
    timer: setTimeout(drop, CARRY_MS),
  }
}

/** Lands a carry for this chat in its session view's box once that box is
 *  drawn and enabled: the keyboard first, where it was the Studio box's and
 *  is still on the page, then the text. Kept while the carry lasts, so a box
 *  drawn again gets the keyboard back and what was typed on the page.
 *  True once there is nothing more to do. */
export function landCarry(conversationId: string | undefined, pane: HTMLElement | null): boolean {
  const c = carry
  if (!c || !conversationId || c.conversationId !== conversationId) return true
  if (Date.now() > c.until) { drop(); return true }
  if (!pane) return false
  const boxes = [...pane.querySelectorAll<HTMLTextAreaElement>('textarea:not([disabled])')]
  const box = boxes[boxes.length - 1]
  if (!box) return false
  if (c.focused && !c.keys.moved && onThePage()) box.focus()
  putInBox(box, c.text + c.keys.take())
  c.text = ''
  for (const f of c.from) {
    try { localStorage.removeItem(draftOf(f)) } catch { /* no storage */ }
  }
  c.from.clear()
  return false
}

/** The session view's side: lands a carry for its chat as it opens. */
export function useCarriedComposer(conversationId: string | undefined, pane: { current: HTMLElement | null }): void {
  useEffect(() => {
    if (!conversationId || carry?.conversationId !== conversationId) return
    let timer = 0
    const tick = () => {
      if (landCarry(conversationId, pane.current)) return
      timer = window.setTimeout(tick, 50)
    }
    tick()
    return () => window.clearTimeout(timer)
  }, [conversationId, pane])
}

/** Drawn beside the Studio's thread for a chat, or beside a new chat's start
 *  screen (conversationId null): as it goes while that chat, or the chat the
 *  start screen became, is open (its piko session's view takes over), the
 *  carry is made, before the box goes. `open` reads the chat open now. */
export function CarryOnLeave({ conversationId, open }: { conversationId: string | null; open: () => string | null }): null {
  useEffect(() => {
    const note = (e: Event) => {
      if (e.target instanceof Element && e.target.closest('.chat-canvas')) noteStored(conversationId)
    }
    // Typing is noted after the composer stores it, a key or the pointer
    // before the composer can send.
    document.addEventListener('input', note)
    document.addEventListener('change', note)
    document.addEventListener('keydown', note, true)
    document.addEventListener('pointerdown', note, true)
    return () => {
      document.removeEventListener('input', note)
      document.removeEventListener('change', note)
      document.removeEventListener('keydown', note, true)
      document.removeEventListener('pointerdown', note, true)
    }
  }, [conversationId])
  useLayoutEffect(() => () => {
    const now = open()
    if (!now) return
    if (conversationId === null ? becameFromStart(now) : now === conversationId) carryFromStudioBox(now, conversationId)
  }, [conversationId, open])
  return null
}

/** For tests. */
export function forgetCarry(): void { drop(); made.clear(); stored.clear() }
