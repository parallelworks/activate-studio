import { formatDateTime } from '@parallelworks/ui'

/** A message as the page reads the chat (GET /api/chat/conversations/:id). */
type Shown = {
  id?: unknown; role?: unknown; content?: unknown; error?: unknown; parentId?: unknown
  attachments?: readonly { filename?: unknown }[]
  unsent?: unknown; sentAgainAs?: unknown; dismissed?: unknown
}

/**
 * The messages a copy of the chat leaves out, by id, as the saved
 * transcript does (server-go conversations.notSaid): one of the person's
 * that was not sent whose copy the chat holds (its Retry sent it at the end
 * of the chat), one put away with Dismiss, and what answers either.
 */
export function notSaid(messages: readonly Shown[]): Set<string> {
  const ids = new Set(messages.map(m => m.id))
  const out = new Set<string>()
  for (const m of messages) {
    if (m.role !== 'user' || m.unsent !== true || typeof m.id !== 'string') continue
    if (m.dismissed === true || (typeof m.sentAgainAs === 'string' && m.sentAgainAs !== '' && ids.has(m.sentAgainAs))) out.add(m.id)
  }
  for (const m of messages) {
    if (m.role === 'assistant' && typeof m.id === 'string' && typeof m.parentId === 'string' && out.has(m.parentId)) out.add(m.id)
  }
  return out
}

/**
 * A chat as Markdown for its menu's Download: as the ui writes it (title,
 * start, each message of the person's and the assistant's, its files and
 * its error), less what was not said (notSaid). A message of the person's
 * not sent, and not sent again, is headed "User (not sent)", so it does
 * not read as something the model was given, with no error line: the
 * chat's words for it are about its Retry.
 */
export function chatMarkdown(c: { title?: string | null; createdAt?: string | null; messages?: readonly Shown[] }): string {
  const messages = c.messages ?? []
  const out = notSaid(messages)
  const lines = [`# ${c.title?.trim() || 'Conversation'}`]
  if (c.createdAt) {
    const started = formatDateTime(c.createdAt)
    if (started) lines.push('', `> Started ${started}`)
  }
  for (const m of messages) {
    if ((m.role !== 'user' && m.role !== 'assistant') || (typeof m.id === 'string' && out.has(m.id))) continue
    const content = typeof m.content === 'string' ? m.content.trim() : ''
    const files = m.attachments ?? []
    const notSent = m.role === 'user' && m.unsent === true
    const error = !notSent && typeof m.error === 'string' ? m.error : ''
    if (!content && !files.length && !error) continue
    lines.push('', m.role === 'user' ? (notSent ? '## User (not sent)' : '## User') : '## Assistant', '')
    if (content) lines.push(content)
    for (const f of files) lines.push(`> Attached: ${String(f.filename ?? '')}`)
    if (error) lines.push(`> Error: ${error}`)
  }
  lines.push('')
  return lines.join('\n')
}

/** The file a chat downloads as, as the ui names it. */
export function chatFilename(title: string | null | undefined): string {
  return `${(title ?? '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64) || 'conversation'}.md`
}

/** Downloads text as a Markdown file, as the ui does. */
export function downloadText(filename: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/markdown;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}
