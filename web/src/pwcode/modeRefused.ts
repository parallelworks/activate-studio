/**
 * A step piko refused because of the chat's own permission mode, read from
 * the step's result in piko's words: piko gives these refusals no code. The
 * words are the same in piko 0.9.0 (pw v8.3.0) through 0.18.1, and pw v8.6.0
 * sends them as the result: "<tool> is not available in read-only mode",
 * "<tool> is not available in plan mode", "plan mode only allows edits to
 * plan files (...)" and "read-only mode allows only non-mutating shell
 * commands (...)" (or plan), each after "Error: ".
 * server-go chat, moderefused.go, reads the same words.
 */
const REFUSED = /^Error: (?:\S+ is not available in (read-only|plan) mode|(read-only|plan) mode allows only non-mutating shell commands|(plan) mode only allows edits to plan files)/

export type RefusingMode = 'read-only' | 'plan'

/** The mode that refused a step with this result, or null. */
export function modeRefused(result: string | undefined): RefusingMode | null {
  const g = result ? REFUSED.exec(result) : null
  return g ? ((g[1] ?? g[2] ?? g[3]) as RefusingMode) : null
}
