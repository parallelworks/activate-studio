import { resultNotRun } from '@parallelworks/ui/ai/headless'
import './stepFailed.css'

/**
 * Whether a piko step failed, read from its result in piko's words. piko
 * sends no flag for a call of its own tools that failed (isError stays
 * false on the wire, and the session's history has none), so the words
 * are the record. pw v8.6.0 and piko's source give, for a call that failed:
 *
 * - "Error executing <tool>: <why>" where the tool ended with an error:
 *   wrong arguments, a folder that is not there, permission denied, a full
 *   or read-only file system.
 * - "Error: <why>" where piko did not run it: an edit whose old text is not
 *   in the file, a refusal, an unknown tool.
 * - Bash: a line "Exit code: N" for a command that ended with an error, the
 *   last one, or followed only by the notice piko puts after a result it
 *   cut to its limit (50 KB: its head, "... N bytes omitted ...", its tail,
 *   then "... output truncated to 50KB ..." and where the whole is saved).
 * - WebFetch: "Error fetching URL: ..." or "HTTP 404: ...".
 * - GrepSearch: "ripgrep error (exit N): ...".
 *
 * A command's own output is given as it printed it, so it can begin with
 * the word Error and still have gone through. piko's own words for a Bash
 * call it did not run are one line with no line end, and a command's
 * lines end with one: that tells them apart. ReadFile numbers each line,
 * WebFetch puts "HTTP 200" first, so a file or page that begins with Error
 * never reads as a failure.
 *
 * server-go chat, stepfailed.go, reads the same words.
 */
const EXECUTING = /^Error executing \S+: /
const EXIT_CODE = /(?:^|\n)Exit code: -?\d+(?:\n\n\.\.\. output truncated to \d+KB \.\.\.\n\n(?:Full output saved to: [^\n]*\nUse ReadFile with offset\/limit to inspect it\.|Use a narrower tool call to inspect the omitted content\.))?$/

/** The Studio keeps 4,000 characters of a step's result in a chat
 *  (server-go chat, keptResult): of a shell command, its start and its end
 *  now, and before only its start, so a command saved before may have lost
 *  its exit code, its last line. */
export const KEPT = 4000

export function pikoStepFailed(name: string, result: string): boolean {
  switch (name) {
    case 'Bash':
      if (EXIT_CODE.test(result)) return true
      return !result.includes('\n') && (result.startsWith('Error:') || EXECUTING.test(result))
    case 'WebFetch': {
      if (result.startsWith('Error ')) return true
      const status = /^HTTP (\d+)/.exec(result)
      return !!status && Number(status[1]) >= 400
    }
    case 'GrepSearch':
      if (result.startsWith('ripgrep error (exit ')) return true
  }
  return result.startsWith('Error:') || EXECUTING.test(result)
}

/** piko's own tools, whose results are read by the words above. */
const PIKO_TOOLS = new Set(['Bash', 'BashOutput', 'EditFile', 'GlobSearch', 'GrepSearch', 'KillShell', 'Monitor', 'NotebookEdit',
  'NotebookRead', 'NotebookRun', 'ReadFile', 'ReadVideo', 'WebFetch', 'WriteFile'])

interface Step { kind?: string; name?: string; status?: string; result?: string }

/**
 * The status piko's words give a finished step, where it differs from the
 * one it has: a step piko's words say failed is failed, and a Bash step
 * whose command printed a line beginning with Error, and went through, is
 * done, unless the result may have been cut, which can leave out its exit
 * code: the status it has was given from the whole. Words that stand for
 * something else (a call the person declined, a stop) keep the status they
 * have. null where nothing changes.
 */
export function stepOutcome(p: Step): 'ok' | 'error' | null {
  if (p.kind !== 'tool_call' || !p.name || typeof p.result !== 'string' || resultNotRun(p.result)) return null
  if (p.status === 'ok' && (PIKO_TOOLS.has(p.name) || EXECUTING.test(p.result)) && pikoStepFailed(p.name, p.result)) return 'error'
  if (p.status === 'error' && p.name === 'Bash' && p.result.startsWith('Error') && Array.from(p.result).length < KEPT && !pikoStepFailed('Bash', p.result)) return 'ok'
  return null
}

/** `parts` with each finished step's status as piko's words give it; the
 *  same array where none changes. */
export function withStepOutcomes<T extends Step>(parts: T[]): T[]
export function withStepOutcomes<T extends Step>(parts: readonly T[]): readonly T[]
export function withStepOutcomes<T extends Step>(parts: readonly T[]): readonly T[] {
  if (!parts.some(p => stepOutcome(p) !== null)) return parts
  return parts.map(p => {
    const s = stepOutcome(p)
    return s ? ({ ...p, status: s } as T) : p
  })
}

interface Message { parts?: readonly Step[] | null }

/** A message with its steps' status as piko's words give it. */
export function messageWithStepOutcomes<M extends Message>(m: M): M
export function messageWithStepOutcomes<M extends Message>(m: M | null | undefined): M | null | undefined
export function messageWithStepOutcomes<M extends Message>(m: M | null | undefined): M | null | undefined {
  if (!m?.parts) return m
  const parts = withStepOutcomes(m.parts)
  return parts === m.parts ? m : { ...m, parts } as M
}

/** Messages with their steps' status as piko's words give it. */
export function messagesWithStepOutcomes<M extends Message>(list: M[]): M[]
export function messagesWithStepOutcomes<M extends Message>(list: M[] | null | undefined): M[] | null | undefined
export function messagesWithStepOutcomes<M extends Message>(list: M[] | null | undefined): M[] | null | undefined {
  if (!list) return list
  let changed = false
  const out = list.map(m => {
    const n = messageWithStepOutcomes(m)
    if (n !== m) changed = true
    return n
  })
  return changed ? out : list
}
