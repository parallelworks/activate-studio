/**
 * Why a shell command failed, read from piko's result for the step. piko
 * gives a command's result as its output, then "STDERR:" and what it wrote
 * there, then piko's own notes in brackets, then "Exit code: N" last.
 * piko keeps the first 100 KB of each stream and says "[output truncated]"
 * (or "[stderr truncated]") in front of one it cut; a result over 50 KB it
 * cuts in its middle and ends with a notice after the exit code. The words
 * are those of piko's source and of pw v8.6.0.
 *
 * The reason is the exit code, then the last lines of what the command
 * wrote to STDERR, or of its output where it wrote nothing there. A stream
 * piko kept only the start of gives no lines: its last lines are not the
 * command's.
 */

import { KEPT } from './stepFailed'

export interface CommandFailure {
  /** The exit code, or null where the Studio kept only the start of the
   *  result and the code with its end is gone. */
  code: number | null
  /** The last lines that help, the last one last; none where there are none
   *  to give. */
  lines: string[]
}

const LINES = 5
const NOTICE = /\n\n\.\.\. output truncated to \d+KB \.\.\.\n\n(?:Full output saved to: [^\n]*\nUse ReadFile with offset\/limit to inspect it\.|Use a narrower tool call to inspect the omitted content\.)$/
const EXIT = /(?:^|\n)Exit code: (-?\d+)$/
const NOTE = /(?:^|\n)\((?:OS sandbox selected: |This command ran outside the sandbox: |piko's OS sandbox may have refused this command\.)[^\n]*\)$/
const STDERR = /(?:^|\n)(\[stderr truncated\]\n)?STDERR:\n/g

/** The last lines of `text` that are not empty at its end. */
function lastLines(text: string): string[] {
  const lines = text.replace(/\s+$/, '').split('\n')
  return lines.length === 1 && lines[0] === '' ? [] : lines.slice(-LINES)
}

/** Why the failed command with this result failed; null where its result
 *  is not a command's that piko ran (a refusal, another harness's words). */
export function commandFailure(result: string): CommandFailure | null {
  let body = result.replace(NOTICE, '')
  const exit = EXIT.exec(body)
  if (!exit) return Array.from(result).length >= KEPT ? { code: null, lines: [] } : null
  body = body.slice(0, exit.index)
  for (let note = NOTE.exec(body); note; note = NOTE.exec(body)) body = body.slice(0, note.index)
  let out = body
  let err: string | null = null
  let errCut = false
  for (const m of body.matchAll(STDERR)) {
    out = body.slice(0, m.index)
    err = body.slice(m.index + m[0].length)
    errCut = !!m[1]
  }
  const outCut = out.startsWith('[output truncated]\n')
  const errLines = err !== null && !errCut ? lastLines(err) : []
  return { code: Number(exit[1]), lines: errLines.length ? errLines : outCut ? [] : lastLines(out) }
}
