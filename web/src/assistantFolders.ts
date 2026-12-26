import type { ClosedWhy, PublicLibrary } from './api'
import type { Scope } from './scope'

/** Said after the line where the chat reads other libraries too. */
export const LEAVE_IT_OUT = 'Leave it out under Scope, and the assistant reads your other libraries.'

/** Said where the chat reads every library, or the shared one among others,
 *  while the shared one is left out of it. */
export const LEFT_OUT = "The shared library is left out of this chat while it follows its folders' permissions (Preview). The assistant reads your other libraries."

/** What the Scope button says of a chat that reads no library. */
export const NO_LIBRARY = 'No library'

/** The library the assistant does not read now, with why: the shared
 *  library while it follows its folders' permissions (server-go
 *  foldergate.AssistantWhy). */
const shutOf = (libraries: readonly PublicLibrary[]) => libraries.find(l => l.assistantWhy)

/** What a part of a page closed by the shared library's folder permissions
 *  says before anything is tried, as the server would refuse it; null where
 *  it is open. scope, where given, is what the part reads: a scope without
 *  the shared library is not closed by it. */
export function closedSaid(libraries: readonly PublicLibrary[], part: keyof ClosedWhy, scope?: Scope): string | null {
  const shut = libraries.find(l => l.closedWhy?.[part])
  if (!shut?.closedWhy?.[part]) return null
  if (scope && scope !== 'all' && !scope.includes(shut.id)) return null
  return shut.closedWhy[part]
}

/**
 * The line an empty chat shows in place of its starters where a message
 * would be refused: one about the shared library alone, while it follows
 * its folders' permissions. null where the chat goes on (without the
 * shared library, where it is closed: noLibrary and sharedLeftOut say
 * so). startLibrary is the library a new piko chat was started in, from
 * the Library.
 */
export function assistantClosed(libraries: readonly PublicLibrary[], scope: Scope, startLibrary?: string): string | null {
  const shut = shutOf(libraries)
  if (!shut?.assistantWhy) return null
  if (startLibrary === shut.id) return shut.assistantWhy
  if (libraries.length <= 1) return null
  return Array.isArray(scope) && scope.length === 1 && scope[0] === shut.id ? `${shut.assistantWhy} ${LEAVE_IT_OUT}` : null
}

/** Where the shared library is closed and the person's only library, the
 *  chat reads none: the server's line saying so, else null. */
export function noLibrary(libraries: readonly PublicLibrary[]): string | null {
  const shut = shutOf(libraries)
  return shut?.assistantWhy && libraries.length === 1 ? shut.assistantWhy : null
}

/** Where the shared library is closed and the chat reads it among others
 *  (every library, or some with it), the line that it is left out; null
 *  otherwise. */
export function sharedLeftOut(libraries: readonly PublicLibrary[], scope: Scope): string | null {
  const shut = shutOf(libraries)
  if (!shut?.assistantWhy || libraries.length <= 1) return null
  return scope === 'all' || (scope.length > 1 && scope.includes(shut.id)) ? LEFT_OUT : null
}
