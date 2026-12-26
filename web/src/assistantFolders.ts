import type { PublicLibrary } from './api'
import type { Scope } from './scope'

/** Said after the line where the chat reads other libraries too. */
export const LEAVE_IT_OUT = 'Leave it out under Scope, and the assistant reads your other libraries.'

/**
 * The line an empty chat shows in place of its starters where a message
 * would read a library the assistant does not read now: the shared library
 * while it follows its folders' permissions, which the server refuses a
 * message about (server-go foldergate.AssistantWhy). null where the chat
 * reads nothing closed to it. startLibrary is the library a new piko chat
 * was started in, from the Library.
 */
export function assistantClosed(libraries: readonly PublicLibrary[], scope: Scope, startLibrary?: string): string | null {
  const shut = libraries.find(l => l.assistantWhy)
  if (!shut?.assistantWhy) return null
  if (startLibrary === shut.id) return shut.assistantWhy
  if (scope !== 'all' && !scope.includes(shut.id)) return null
  return libraries.length > 1 ? `${shut.assistantWhy} ${LEAVE_IT_OUT}` : shut.assistantWhy
}
