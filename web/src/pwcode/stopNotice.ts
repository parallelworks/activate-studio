/** A Stop piko did not take says so (server-go chat pwcodeproxy.go,
 *  stopRefused): the reply, a subagent, or the subagents "was not
 *  stopped and may still be running". Once what it names has ended, that
 *  no longer holds, and the notice goes. */
const NOT_STOPPED = /^The (reply|subagent|subagents) (?:was|were) not stopped and may still be running\./

/** Whether a notice saying a Stop was not taken still holds: the reply
 *  runs, or a subagent does. Every other notice holds. */
export function notStoppedHolds(text: unknown, mainState: string, subagents: readonly { status: string }[] | undefined): boolean {
  const m = typeof text === 'string' ? NOT_STOPPED.exec(text) : null
  if (!m) return true
  if (m[1] === 'reply') return mainState !== 'idle'
  return (subagents ?? []).some(s => s.status === 'running')
}
