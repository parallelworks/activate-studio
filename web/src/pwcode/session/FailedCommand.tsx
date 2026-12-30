import type { ToolFooterProps } from '@parallelworks/ui/ai'
import { resultNotRun } from '@parallelworks/ui/ai/headless'
import { commandFailure } from '../commandFailure'
import { modeRefused } from '../modeRefused'
import './FailedCommand.css'

/** Under a shell command that failed, in place of the first line of its
 *  output: its exit code first, then the last lines of what it wrote to
 *  STDERR, or of its output. Where the Studio kept only the start of the
 *  result, that it ended with an error. With the step open, the exit code
 *  alone, above the output (FailedCommand.css). */
export function FailedCommand({ part }: ToolFooterProps) {
  const result = part.result
  if (part.name !== 'Bash' || part.status !== 'error' || typeof result !== 'string' || resultNotRun(result) || modeRefused(result)) return null
  const f = commandFailure(result)
  if (!f) return null
  return (
    <div className="pwcode-failed-command" data-testid="command-failure">
      <div>{f.code === null ? 'Failed: the command ended with an error' : `Failed: exit code ${f.code}`}</div>
      {f.lines.length > 0 && <pre>{f.lines.join('\n')}</pre>}
    </div>
  )
}
