import { mentionSpans } from './mentionScan'

/** The marks a title leaves out of a message, as the chat package's own
 *  title does (ChatProvider's generateTitleFromMessage). */
const MARKS = /[#*_~[\]()]/g

/**
 * A new chat's title from its first message, made as the chat package
 * makes one, but an @[...] link reads as its file's name as the library
 * has it: "@" and the path, without the brackets and the backslashes of
 * the written form. The package's own title took the brackets out of the
 * name too and kept the backslashes, so it named files that are not there.
 */
export function chatTitleFor(content: string): string {
  const text = content.replace(/```[\s\S]*?```/g, '').replace(/`[^`]+`/g, '')
  let out = '', at = 0
  for (const m of mentionSpans(text)) {
    out += text.slice(at, m.start).replace(MARKS, '') + '@' + m.body
    at = m.end
  }
  const cleaned = (out + text.slice(at).replace(MARKS, '')).replace(/\s+/g, ' ').trim()
  if (cleaned.length <= 50) return cleaned
  const truncated = cleaned.substring(0, 50)
  const lastSpace = truncated.lastIndexOf(' ')
  return `${lastSpace > 30 ? truncated.substring(0, lastSpace) : truncated}...`
}
