/** Why a request to the Studio failed, apart from api.ts so that a test
 *  standing in for the api keeps them. */

/** Said where a proxy in front of the Studio answered for it. */
export const NO_ANSWER = 'The Studio did not answer in time. The change may have been made.'

/** A 502, 503 or 504 with no answer of the Studio's in it: a proxy in front
 *  of it gave up waiting, which leaves a change asked for maybe made. */
export class NoAnswer extends Error {
  constructor(readonly status: number) { super(NO_ANSWER) }
}

/** Why a request failed: the Studio's sentence where it gave one, else
 *  NoAnswer for a proxy's 502, 503 or 504, else fallback with the status. */
export function failure(status: number, data: unknown, fallback: string): Error {
  const error = (data as { error?: unknown } | null)?.error
  if (typeof error === 'string' && error) return Object.assign(new Error(error), { status })
  if (status === 502 || status === 503 || status === 504) return new NoAnswer(status)
  return Object.assign(new Error(`${fallback}: ${status}`), { status })
}

/** The status a request's error carries, 0 for none. */
export const statusOf = (e: unknown): number => (e as { status?: number } | null)?.status ?? 0
