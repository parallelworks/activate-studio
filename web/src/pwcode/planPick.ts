import { pwClient } from './api'
import { describeError } from './describeError'
import { STUDIO_MACHINE } from './newChatStart'

/**
 * Plan in an open chat's mode list. The piko package leaves Plan out of the
 * list it gives (its comment: the platform's start and settings routes do not
 * take it), so the picker greys it out everywhere. A session on this computer,
 * in the account's daemon or the endpoint daemon, is not reached through the
 * platform: piko there takes Plan on its own route, POST .../plan, which the
 * Studio holds to piko's limit (server-go chat/pwcodelimitnow.go). There the
 * list offers Plan where the machine lists it; under a limit of Read only the
 * picker greys it with the limit, as piko refuses it then. A session on
 * another machine keeps it greyed, where /plan typed in the box still plans
 * (permissionWords.ts).
 */
export function modesOffered(accepted: readonly string[] | undefined, machine: string, info: { permissionModes?: readonly string[] | null } | null | undefined): readonly string[] | undefined {
  if (machine !== STUDIO_MACHINE || !accepted || accepted.includes('plan')) return accepted
  if (!info?.permissionModes?.includes('plan')) return accepted
  return [...accepted, 'plan']
}

/** Puts the session into Plan on piko's plan route, as /plan with no words
 *  does: it sets Plan and never takes it off. Nothing is sent where the
 *  session is in Plan already (piko would only say so, or show its plan
 *  again). The chip follows the mode piko then says it is in. Resolves to
 *  why it was refused, or null. */
export async function pickPlan(machine: string, sessionId: string, current: string | undefined, fetcher?: typeof fetch): Promise<string | null> {
  if (current === 'plan') return null
  try {
    const { error } = await pwClient.POST('/api/code/machines/{machine}/sessions/{id}/plan', {
      params: { path: { machine, id: sessionId } },
      body: { args: '' },
      ...(fetcher ? { fetch: fetcher } : {}),
    })
    return error ? describeError(error) : null
  } catch (e) {
    return describeError(e)
  }
}
