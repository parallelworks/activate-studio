/**
 * How a message names a file with @[...], read the same way here and by the
 * server (server-go/internal/chat/mentionscan.go), with one table of cases
 * for both (server-go/internal/chat/testdata/mentions.json).
 *
 * A body may hold brackets that balance, at any depth, as a name is written
 * and as a person types one: @[o'neil's [draft] (v2).txt]. A bracket that
 * does not balance is written with a backslash before it, @[a\]b.txt], and
 * a backslash stands doubled before a bracket, before another backslash and
 * at the end. A backslash before anything else is itself.
 *
 * A token that does not end by this reading, one that meets a newline or
 * another "@[" first, holds more than 500 characters as written or runs to
 * the end of the text, is read to its first "]", as every token was before.
 * So a lone "[" in an earlier message does not take in the next token, and a
 * token without brackets or backslashes reads as it did.
 */

export const MENTION_MOST = 500

/** A token read to its first "]", the reading before brackets balanced. */
const FIRST = /^@\[([^\]\n]{1,500})\]/

/** One token of a text: where it starts and ends, and its body as the
 *  person meant it, the backslashes of the written form taken off. */
export interface MentionSpan { start: number; end: number; body: string }

/** The token at text[at], which starts with "@[", with its brackets
 *  balanced and its escapes taken off; null where it does not end so. */
function balanced(text: string, at: number): MentionSpan | null {
  let body = '', depth = 0, n = 0
  for (let k = at + 2; k < text.length && n <= MENTION_MOST;) {
    const c = text[k]
    if (c === '\n') return null
    if (c === '@' && text[k + 1] === '[') return null
    if (c === '\\' && k + 1 < text.length && '[]\\'.includes(text[k + 1])) {
      body += text[k + 1]
      k += 2
      n += 2
      continue
    }
    if (c === ']' && depth === 0) return n === 0 || n > MENTION_MOST ? null : { start: at, end: k + 1, body }
    if (c === '[') depth++
    else if (c === ']') depth--
    const ch = String.fromCodePoint(text.codePointAt(k)!)
    body += ch
    k += ch.length
    n++
  }
  return null
}

/** The text's tokens, in order. */
export function mentionSpans(text: string): MentionSpan[] {
  const out: MentionSpan[] = []
  for (let i = 0; i < text.length;) {
    const at = text.indexOf('@[', i)
    if (at < 0) break
    const s = balanced(text, at)
    if (s) { out.push(s); i = s.end; continue }
    const m = FIRST.exec(text.slice(at))
    if (m) { out.push({ start: at, end: at + m[0].length, body: m[1] }); i = at + m[0].length; continue }
    i = at + 1
  }
  return out
}

/** A body as a token writes it: brackets that balance as they are, the
 *  others, and the "[" of an "@[", with a backslash before them, and a
 *  backslash doubled where it would read as one that escapes. */
export function mentionWritten(body: string): string {
  const escape = new Set<number>()
  const open: number[] = []
  for (let i = 0; i < body.length; i++) {
    if (body[i] === '[') {
      if (body[i - 1] === '@') escape.add(i)
      else open.push(i)
    } else if (body[i] === ']') {
      if (open.length) open.pop()
      else escape.add(i)
    }
  }
  for (const i of open) escape.add(i)
  let out = ''
  for (let i = 0; i < body.length; i++) {
    const c = body[i]
    if (c === '\\' && (i + 1 === body.length || '[]\\'.includes(body[i + 1]))) out += '\\\\'
    else if (escape.has(i)) out += `\\${c}`
    else out += c
  }
  return out
}
