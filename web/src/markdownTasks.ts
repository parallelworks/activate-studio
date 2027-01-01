/**
 * A Markdown task list item's box ticked or unticked in the file's text:
 * the `[ ]` or `[x]` of the item that starts at `line` and `column` (as
 * the Markdown parser counts them, from 1) and nothing else. Null when
 * that line holds no box, or one that already reads `done`: the text is
 * not what was shown.
 */
export function toggleTask(content: string, line: number, column: number, done: boolean): string | null {
  const bom = content.startsWith('﻿')
  const s = bom ? content.slice(1) : content
  const breaks = /\r\n|\r|\n/g
  let start = 0
  for (let n = 1; n < line; n++) {
    const m = breaks.exec(s)
    if (!m) return null
    start = m.index + m[0].length
  }
  breaks.lastIndex = start
  const end = breaks.exec(s)?.index ?? s.length
  const text = s.slice(start, end)
  // The item's marker where the parser says it starts, or else the first
  // item with a box on the line (a tab counts as more than one column).
  const from = Math.max(0, column - 1)
  let at = from
  let hit = /^((?:[-*+]|\d{1,9}[.)])[ \t]+)\[([ xX])\]/.exec(text.slice(from))
  if (!hit) {
    at = 0
    hit = /^((?:[ \t]*>)*[ \t]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)+)\[([ xX])\]/.exec(text)
  }
  if (!hit || (hit[2] !== ' ') === done) return null
  const box = start + at + hit[1].length + 1
  return (bom ? '﻿' : '') + s.slice(0, box) + (done ? 'x' : ' ') + s.slice(box + 1)
}
