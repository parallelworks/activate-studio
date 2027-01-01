/**
 * Voice mode's way into the chat: what the person says goes into the open
 * chat as their message, through the same path a typed message takes, and
 * the reply that the chat's engine writes there comes back for the voice to
 * tell.
 *
 * Two engines answer chats, each with its own composer: the Studio's
 * assistant (the chat package's provider, ChatView's VoiceChatAnswerer)
 * and pw code (a session's own composer, PWCodeSession). Each one in view
 * registers an Answerer here for its chat; a request goes to the one that
 * has the open chat, a pw code session's first. A new chat whose first
 * message pw code takes is sent by the Studio's composer and answered in
 * pw code's session: the reply is read from whichever answers the chat by
 * then.
 */

/** A message as both engines' chats keep it. */
export interface AnswerMessage { role: string; content?: string | null; parts?: readonly { kind: string; text?: string }[] | null }

export interface Answerer {
  /** The chat it answers in; null for a new chat not yet made. */
  conversationId: string | null
  /** A reply is being written. */
  busy: boolean
  /** The chat's messages, oldest first. */
  messages: AnswerMessage[]
  /** Sends text as the person's message. */
  send: (text: string) => void
  /** Stops the reply being written. */
  stop: () => void
}

type Kind = 'studio' | 'pwcode'
const answerers = new Map<Kind, Answerer>()
const listeners = new Set<() => void>()

/** Registers (or, with null, removes) the answerer of a kind. The values
 *  are read when needed, so a component sets them on every render. */
export function setAnswerer(kind: Kind, a: Answerer | null) {
  const before = answerers.get(kind)
  if (a) answerers.set(kind, a)
  else answerers.delete(kind)
  // Listeners hear of a chat opened or left, not of each render.
  if (!!before !== !!a || before?.conversationId !== a?.conversationId) for (const fn of listeners) fn()
}

/** Removes a's registration, where it is still the one for its kind: a
 *  chat being hidden must not remove the one being shown. */
export function releaseAnswerer(kind: Kind, a: Answerer | null | undefined) {
  if (a && answerers.get(kind) === a) setAnswerer(kind, null)
}

/** The answerer for the open chat: a pw code session shown for it, else
 *  the Studio's composer. */
export function currentAnswerer(): Answerer | null {
  const pw = answerers.get('pwcode'), studio = answerers.get('studio')
  if (pw && (!studio || !studio.conversationId || pw.conversationId === studio.conversationId)) return pw
  return studio ?? pw ?? null
}

/** The open chat's id, as the answerers know it. */
export function openConversation(): string | null {
  return currentAnswerer()?.conversationId ?? null
}

export function onAnswerers(fn: () => void): () => void {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}

const POLL_MS = 250
/** How long a finished reply stays unchanged before it is taken as the
 *  whole reply: an engine's tool steps can leave it quiet for a moment. */
const SETTLE_MS = 1500
/** How long a reply may take. pw code's longer tasks run for minutes. */
export const ANSWER_LIMIT_MS = 20 * 60 * 1000

function textOf(m: AnswerMessage): string {
  const c = typeof m.content === 'string' ? m.content.trim() : ''
  if (c) return c
  return (m.parts ?? []).filter(p => p.kind === 'text' && p.text).map(p => p.text!.trim()).join('\n\n').trim()
}

/** The reply to the last message of the person's whose text is `sent`
 *  (else to their last message): the last of the assistant's text after
 *  it, where an engine wrote one message for each step. */
export function replyTo(messages: AnswerMessage[], sent: string): string | null {
  let at = -1
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].role !== 'user') continue
    if (at < 0) at = i
    if (textOf(messages[i]) === sent.trim()) { at = i; break }
  }
  if (at < 0) return null
  const texts = messages.slice(at + 1).filter(m => m.role === 'assistant').map(textOf).filter(Boolean)
  return texts.length ? texts[texts.length - 1] : null
}

const sleep = (ms: number, signal: AbortSignal) => new Promise<void>((resolve, reject) => {
  const t = window.setTimeout(resolve, ms)
  signal.addEventListener('abort', () => { window.clearTimeout(t); reject(new DOMException('stopped', 'AbortError')) }, { once: true })
})

/**
 * Sends text into the open chat as the person's message and resolves with
 * the reply's text once it is written. A reply already being written is
 * waited for first. Aborting stops the reply.
 */
export async function askChat(text: string, signal: AbortSignal, limitMs = ANSWER_LIMIT_MS): Promise<string> {
  const t0 = Date.now()
  const over = () => Date.now() - t0 > limitMs
  let a = currentAnswerer()
  if (!a) throw new Error('No chat is open to ask in.')
  while (a.busy) {
    if (over()) throw new Error('The chat was busy with another reply.')
    await sleep(POLL_MS, signal)
    a = currentAnswerer() ?? a
  }
  const before = a.messages.length
  a.send(text)
  const stop = () => currentAnswerer()?.stop()
  signal.addEventListener('abort', stop, { once: true })
  try {
    let seenBusy = false
    let last: string | null = null
    let since = Date.now()
    for (;;) {
      await sleep(POLL_MS, signal)
      const now = currentAnswerer()
      if (!now) throw new Error('The chat was closed.')
      if (now.busy) { seenBusy = true; since = Date.now(); continue }
      const sent = now.messages.length > before || now !== a
      const reply = sent ? replyTo(now.messages, text) : null
      if (reply !== last) { last = reply; since = Date.now() }
      // A reply is whole once nothing writes it and it has not changed for
      // a moment; one that never started counts only after a while.
      if (reply && Date.now() - since >= SETTLE_MS && (seenBusy || Date.now() - t0 > 4000)) return reply
      if (over()) throw new Error(reply ? 'The reply was still changing.' : 'No reply came in the chat.')
    }
  } finally {
    signal.removeEventListener('abort', stop)
  }
}

/** The longest answer the voice is given; the rest stays in the chat. */
export const SPOKEN_LIMIT = 1800

/**
 * A reply as words to be spoken: Markdown's marks, links, code and tables
 * taken out, with a note of what is left on screen.
 */
export function speakable(md: string, limit = SPOKEN_LIMIT): string {
  let s = md.replace(/\r\n/g, '\n')
  let code = 0, tables = 0
  s = s.replace(/```[\s\S]*?(```|$)/g, () => { code++; return '\n' })
  s = s.replace(/(^\|.*\|[ \t]*$\n?){2,}/gm, () => { tables++; return '\n' })
  s = s.replace(/!\[[^\]]*\]\([^)]*\)/g, '')
  s = s.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
  s = s.replace(/<[^>\n]+>/g, '')
  s = s.replace(/`([^`]+)`/g, '$1')
  s = s.replace(/^\s{0,3}#{1,6}\s+(.*)$/gm, '$1.')
  s = s.replace(/^\s*>\s?/gm, '')
  s = s.replace(/^\s*(?:[-*+]|\d+[.)])\s+(.*)$/gm, (_, item: string) => /[.!?:;]$/.test(item.trim()) ? item : `${item}.`)
  s = s.replace(/(\*\*|__)(.+?)\1/g, '$2').replace(/(^|[^*\w])[*_]([^*_\n]+)[*_](?=[^*\w]|$)/g, '$1$2')
  s = s.replace(/\[\^?\d+\]/g, '')
  s = s.replace(/https?:\/\/\S+/g, 'a link')
  s = s.replace(/^-{3,}$/gm, '')
  s = s.replace(/\.{2,}(?=\s|$)/g, '.').replace(/[ \t]+/g, ' ').replace(/ ([.,;:!?])/g, '$1').replace(/\n{2,}/g, '\n').trim()
  const notes: string[] = []
  if (code) notes.push(code === 1 ? 'a code block' : `${code} code blocks`)
  if (tables) notes.push(tables === 1 ? 'a table' : `${tables} tables`)
  let cut = false
  if (s.length > limit) {
    const end = s.lastIndexOf('.', limit)
    s = s.slice(0, end > limit / 2 ? end + 1 : limit).trim()
    cut = true
  }
  if (notes.length) s += `\n(The chat also shows ${notes.join(' and ')}.)`
  if (cut) s += '\n(The answer goes on in the chat.)'
  return s
}

/** The most of the chat the voice is told when it starts. */
const CONTEXT_CHARS = 2400
const TURN_CHARS = 400

/**
 * The voice's standing instructions: it is the speaking side of the chat's
 * assistant, and what the chat holds so far.
 */
export function voiceInstructions(messages: AnswerMessage[]): string {
  const lines: string[] = []
  let used = 0
  for (let i = messages.length - 1; i >= 0 && used < CONTEXT_CHARS; i--) {
    const m = messages[i]
    if (m.role !== 'user' && m.role !== 'assistant') continue
    let t = speakable(textOf(m), TURN_CHARS).replace(/\n+/g, ' ')
    if (!t) continue
    if (t.length > TURN_CHARS) t = `${t.slice(0, TURN_CHARS)}...`
    lines.unshift(`${m.role === 'user' ? 'User' : 'Assistant'}: ${t}`)
    used += t.length
  }
  const base = 'You are the voice of the Studio assistant in the chat the user has open on screen. The assistant does the '
    + 'work: it searches their libraries and files, runs tools and writes its answers in the chat. For every question or '
    + 'request beyond small talk, call ask_assistant straight away with the request, say in a few words that you are on it, '
    + 'and keep talking with the user while it works. When its result comes, tell them what it found in one to three '
    + 'plain sentences and say the full answer is in the chat. Never answer such questions yourself from memory'
  return lines.length ? `${base}. The chat so far, the latest last: ${lines.join(' / ')}` : base
}
