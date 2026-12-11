/**
 * Math as models write it, rewritten as the markdown renderer reads it.
 *
 * Models write \( \) and \[ \] around math, and often single dollars. The
 * renderer's math (remark-math, single-dollar math off) reads only double
 * dollars: CommonMark reads \( as an escaped parenthesis, so the formula
 * showed as text with its backslashes gone. Single-dollar math stays off
 * there because a price is not math; here a single-dollar span counts as
 * math only when it is shaped like math ($x$, not $5 and $10, $HOME/$USER).
 *
 * Each span becomes $$...$$: inline where it was inline, and a display
 * block ($$ on lines of its own) for \[ \]. Code, escaped characters and
 * double-dollar math pass through as written. A formula KaTeX cannot read
 * is shown as its source by the renderer, never dropped.
 *
 * The same function is in @parallelworks/ui's Markdown (the Studio's patch
 * on it, until a release has it); this copy is for the Studio's own
 * markdown views, which render with streamdown directly.
 */

// A line that holds nothing but container markers is a blank line.
const BLANK = /^[ \t>]*\r?$/
// What comes before a line's content: blockquote markers, indentation and a
// list marker.
const PREFIX = /^((?:[ \t]*>)*[ \t]*)((?:[-*+]|\d{1,9}[.)])[ \t]+)?/
const FENCE =
  /^(?:[ \t]*>)*[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)?(?:[ \t]*>)*[ \t]*(`{3,}|~{3,})(.*)$/
const FENCE_CLOSE = /^(?:[ \t]*>)*[ \t]*(`{3,}|~{3,})[ \t]*\r?$/
const ASCII_PUNCTUATION = /[!-/:-@[-`{-~]/
const WORD = /[\p{L}\p{N}]/u

function lineEnd(text: string, from: number): number {
  const at = text.indexOf('\n', from)
  return at < 0 ? text.length : at
}

/** Where the line after the newline at `nl` is blank. */
function blankAfter(text: string, nl: number): boolean {
  return BLANK.test(text.slice(nl + 1, lineEnd(text, nl + 1)))
}

/** The end of a fenced code block opening at `start`, through its closing
 *  fence's line; the end of the text when it is still open. */
function fencedEnd(text: string, start: number, fence: string): number {
  let at = lineEnd(text, start)
  while (at < text.length) {
    const next = lineEnd(text, at + 1)
    const close = text.slice(at + 1, next).match(FENCE_CLOSE)
    const run = close?.[1] ?? ''
    if (run[0] === fence[0] && run.length >= fence.length) return next
    at = next
  }
  return text.length
}

/** The index of `close` (a backslash and one character) after `from`, with
 *  escaped characters stepped over, before any blank line; -1 if none. */
function closeOf(text: string, from: number, close: string): number {
  for (let j = from; j < text.length; j++) {
    const c = text[j]
    if (c === '\\') {
      if (text[j + 1] === close) return j
      j++
    } else if (c === '\n' && blankAfter(text, j)) {
      return -1
    }
  }
  return -1
}

/** A code span opening with the run of `run` backticks at `start` ends
 *  here (after its closing run), or -1 when it does not close before a
 *  blank line, and the backticks are then text. */
function codeSpanEnd(text: string, start: number, run: number): number {
  let j = start + run
  while (j < text.length) {
    const c = text[j]
    if (c === '`') {
      let k = j
      while (text[k] === '`') k++
      if (k - j === run) return k
      j = k
    } else {
      if (c === '\n' && blankAfter(text, j)) return -1
      j++
    }
  }
  return -1
}

/** Where a single-dollar span opening at `start` closes, or -1 when it is
 *  not math: the first dollar after it must close it, with no space before
 *  it and no letter or digit after it, so prices and shell variables stay. */
function dollarClose(text: string, start: number): number {
  for (let j = start + 1; j < text.length; j++) {
    const c = text[j]
    if (c === '\\') {
      j++
    } else if (c === '\n') {
      if (blankAfter(text, j)) return -1
    } else if (c === '$') {
      if (text[j + 1] === '$' || /\s/.test(text[j - 1] ?? '') || WORD.test(text[j + 1] ?? ''))
        return -1
      return j
    }
  }
  return -1
}

/** The next run of exactly `run` dollars from `from`, or -1. */
function runAt(text: string, from: number, run: number): number {
  for (let j = text.indexOf('$', from); j >= 0; j = text.indexOf('$', j)) {
    let k = j
    while (text[k] === '$') k++
    if (k - j === run) return j
    j = k
  }
  return -1
}

/** A math span inline: double dollars, more where the formula itself holds
 *  a run of dollars, on one line (a line opening with $$ and more after it
 *  would be read as the start of a display block), or on the lines it had
 *  when they are kept. */
function inline(body: string, keepLines = false): string {
  const flat = keepLines ? body : body.replace(/[ \t]*\r?\n[ \t]*/g, ' ')
  const longest = Math.max(0, ...(flat.match(/\$+/g) ?? []).map((run) => run.length))
  const fence = '$'.repeat(Math.max(2, longest + 1))
  const pad = flat.startsWith('$') || flat.endsWith('$') ? ' ' : ''
  return fence + pad + flat + pad + fence
}

/** The prefix that keeps a line inside the same blockquote and list item. */
function continuation(line: string): string {
  const m = line.match(PREFIX)
  return (m?.[1] ?? '') + ' '.repeat(m?.[2]?.length ?? 0)
}

/** Whether a span opening at `start` can keep its lines: not when it opens
 *  its line, where $$ and more would start a display block. */
function keepsLines(text: string, start: number, body: string): boolean {
  if (!body.includes('\n')) return true
  const lead = text.slice(text.lastIndexOf('\n', start - 1) + 1, start)
  return PREFIX.exec(lead)?.[0].length !== lead.length
}

export interface NormalizeMathOptions {
  /** Keep every line where it was, for a host that maps rendered positions
   *  back to lines of the source (a task list box that edits its line). A
   *  display block is then rewritten in place when \[ and \] have lines of
   *  their own, inline when it is on one line, and left as written
   *  otherwise; a block still open is left as written. */
  keepLines?: boolean
}

/** Rewrites \( \), \[ \] and math-shaped single-dollar spans as the double
 *  dollar math the markdown renderer reads. */
export function normalizeMath(
  text: string,
  { keepLines = false }: NormalizeMathOptions = {},
): string {
  if (!text || !/\\[([]|\$/.test(text)) return text
  let out = ''
  let i = 0
  // After a display block that closed mid-line, the rest of that line
  // starts a line of its own, without the spaces it had.
  let trimNext = false
  while (i < text.length) {
    const c = text[i]
    if (trimNext) {
      trimNext = false
      if (c === ' ' || c === '\t') {
        i++
        trimNext = true
        continue
      }
    }
    const lineStart = i === 0 || text[i - 1] === '\n'
    if (lineStart) {
      const fence = text.slice(i, lineEnd(text, i)).match(FENCE)
      const run = fence?.[1] ?? ''
      if (run && !(run[0] === '`' && fence?.[2]?.includes('`'))) {
        const end = fencedEnd(text, i, run)
        out += text.slice(i, end)
        i = end
        continue
      }
    }
    if (c === '`') {
      let k = i
      while (text[k] === '`') k++
      const end = codeSpanEnd(text, i, k - i)
      out += text.slice(i, end < 0 ? k : end)
      i = end < 0 ? k : end
      continue
    }
    if (c === '\\') {
      const next = text[i + 1] ?? ''
      if (next === '(') {
        const close = closeOf(text, i + 2, ')')
        const body = close < 0 ? '' : text.slice(i + 2, close)
        if (body.trim() && (!keepLines || keepsLines(text, i, body))) {
          out += inline(body, keepLines)
          i = close + 2
          continue
        }
      } else if (next === '[') {
        const done = keepLines ? displayInPlace(text, i) : display(text, i)
        if (done) {
          out = out.replace(/[ \t]+$/, done.split ? '' : '$&') + done.out
          i = done.end
          trimNext = done.trim
          continue
        }
      }
      // An escaped character, or a backslash before anything else.
      const take = ASCII_PUNCTUATION.test(next) ? 2 : 1
      out += text.slice(i, i + take)
      i += take
      continue
    }
    if (c === '$') {
      let k = i
      while (text[k] === '$') k++
      const run = k - i
      if (run >= 2) {
        // Double-dollar math, inline or display, as written.
        const close = runAt(text, k, run)
        const lead = text.slice(text.lastIndexOf('\n', i - 1) + 1, i)
        const end = close >= 0 ? close + run : BLANK.test(lead) && run === 2 ? text.length : k
        out += text.slice(i, end)
        i = end
        continue
      }
      const prev = text[i - 1] ?? ''
      const next = text[i + 1] ?? ''
      const opens = !!next && !/\s/.test(next) && !WORD.test(prev)
      const close = opens ? dollarClose(text, i) : -1
      const body = close > i + 1 ? text.slice(i + 1, close) : ''
      if (body && (!keepLines || keepsLines(text, i, body))) {
        out += inline(body, keepLines)
        i = close + 1
        continue
      }
      out += c
      i++
      continue
    }
    out += c
    i++
  }
  return out
}

/** \[ \] at `start` as a display block: its own $$ lines, kept inside the
 *  blockquote or list item it is in. Inline in a table row or a heading,
 *  whose line it cannot leave. Null when it is not math (no closing \]
 *  before a blank line, except a block still arriving at the end). */
function display(
  text: string,
  start: number,
): { out: string; end: number; split: boolean; trim: boolean } | null {
  const begin = text.lastIndexOf('\n', start - 1) + 1
  const line = text.slice(begin, lineEnd(text, start))
  const lead = text.slice(begin, start)
  const cont = continuation(line)
  const atBlock = PREFIX.exec(lead)?.[0].length === lead.length
  const close = closeOf(text, start + 2, ']')
  if (close < 0) {
    // Still arriving: the formula so far, as a display block the renderer
    // shows as it fills, once nothing but it is left.
    const rest = text.slice(start + 2)
    if (!atBlock || /\\\]/.test(rest) || /\n[ \t>]*\r?\n/.test(rest)) return null
    const first = rest.length - rest.replace(/^[ \t]*/, '').length
    return {
      out:
        '$$' +
        (rest[first] === '\n' || first === rest.length
          ? rest.slice(first)
          : `\n${cont}${rest.slice(first)}`),
      end: text.length,
      split: false,
      trim: false,
    }
  }
  let body = text.slice(start + 2, close)
  // Mid-sentence, \[1\] is more likely escaped brackets than a formula.
  if (!body.trim() || (!atBlock && !/[\\^_=+<>{}|]/.test(body))) return null
  if (/^[ \t]*(?:>[ \t]*)*(?:\||#{1,6}[ \t])/.test(line)) {
    return { out: inline(body), end: close + 2, split: false, trim: false }
  }
  // Punctuation after the block goes inside it, as in typeset math.
  let end = close + 2
  const after = text.slice(end, lineEnd(text, end))
  const stop = after.match(/^[ \t]*([.,;:]+)[ \t]*\r?$/)
  if (stop) {
    body = body.replace(/[ \t]+$/, '') + stop[1]
    end += after.length - (after.endsWith('\r') ? 1 : 0)
  }
  const lines = body.split('\n')
  const first = lines[0] ?? ''
  let out = atBlock ? '$$' : `\n${cont}$$`
  if (lines.length === 1) {
    out += `\n${cont}${first.trim()}\n${cont}$$`
  } else {
    if (first.trim()) out += `\n${cont}${first.trim()}`
    for (const middle of lines.slice(1, -1)) out += `\n${middle}`
    const last = lines[lines.length - 1] ?? ''
    out += BLANK.test(last) ? `\n${last}$$` : `\n${last.replace(/[ \t]+$/, '')}\n${cont}$$`
  }
  const restOfLine = text.slice(end, lineEnd(text, end))
  const more = !BLANK.test(restOfLine)
  if (more) out += `\n${cont}`
  return { out, end, split: !atBlock, trim: more }
}

/** \[ \] at `start` with every line kept: $$ in place of \[ and \] where
 *  each has a line of its own, inline where the block is on one line. */
function displayInPlace(
  text: string,
  start: number,
): { out: string; end: number; split: boolean; trim: boolean } | null {
  const begin = text.lastIndexOf('\n', start - 1) + 1
  const lead = text.slice(begin, start)
  const atBlock = PREFIX.exec(lead)?.[0].length === lead.length
  const close = closeOf(text, start + 2, ']')
  if (close < 0) return null
  const body = text.slice(start + 2, close)
  if (!body.trim() || (!atBlock && !/[\\^_=+<>{}|]/.test(body))) return null
  const end = close + 2
  if (!body.includes('\n')) return { out: inline(body), end, split: false, trim: false }
  const lines = body.split('\n')
  const ownLines =
    atBlock &&
    !(lines[0] ?? '').trim() &&
    BLANK.test(lines[lines.length - 1] ?? '') &&
    BLANK.test(text.slice(end, lineEnd(text, end)))
  return ownLines ? { out: `$$${body}$$`, end, split: false, trim: false } : null
}
