/**
 * Machines whose piko has no Send now. piko 0.13.0 offers it wherever a
 * turn has steered text it has not read, but a machine whose piko or pw
 * code predates it has no route for it and answers 404, and the platform
 * reports nothing beforehand that says so. The first refusal names the
 * machine here for the rest of the page's life: the view says why in a
 * sentence and offers Send now there no more, for the session and its
 * subagents. The steered message is read at the turn's next step all the
 * same.
 */
const lacking = new Set<string>()
const names = new Map<string, string>()
const listeners = new Set<() => void>()

/** The name a machine is shown by, for the sentence. */
export function noteMachineName(machine: string, name: string | undefined): void {
  if (name) names.set(machine, name)
}

export function lacksSendNow(machine: string): boolean { return lacking.has(machine) }

export function onSendNowSupport(listener: () => void): () => void {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

/** Notes that the machine refused Send now for want of it, and says so. */
export function refusedSendNow(machine: string): string {
  if (!lacking.has(machine)) {
    lacking.add(machine)
    for (const l of listeners) l()
  }
  return `piko on ${names.get(machine) ?? 'this machine'} is too old for Send now. It reads your message after its current step.`
}

/** A 404 for Send now that is not the session or subagent being gone. */
export function sendNowMissing(status: number, code: unknown): boolean {
  return status === 404 && code !== 'session_not_found' && code !== 'subagent_not_found'
}
