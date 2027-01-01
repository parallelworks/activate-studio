import { useEffect } from 'react'
import type { PublicLibrary } from './api'
import { type ChatLibraries, setChatLibrary } from './labelScope'
import { saveScope, scopeBody, settleScope, useScopeValue, type Scope } from './scope'

/**
 * The libraries the chat searches, kept in this browser as Search and Query
 * keep theirs, and handed to the adapter, which sends them with each turn.
 * Until the config names the libraries the kept choice goes as it is, and
 * the server drops ids it has no library by.
 */
export function useChatScope(libraries: PublicLibrary[] | undefined, onChosen?: () => void): [Scope, (s: Scope) => void] {
  const kept = useScopeValue('chat')
  const libs = libraries ?? []
  const scope = libs.length ? settleScope(kept, libs) : kept
  const sent = sentOf(scope, libraries)
  const sentKey = JSON.stringify(sent)
  useEffect(() => { setChatLibrary(sent) }, [sentKey]) // eslint-disable-line react-hooks/exhaustive-deps
  // A choice the person makes is what a message sends from then on, at
  // once: onChosen tells the open chat (pwcode/sentScope.ts).
  return [scope, (next: Scope) => {
    const settled = libs.length ? settleScope(next, libs) : next
    saveScope('chat', settled)
    setChatLibrary(sentOf(settled, libraries))
    onChosen?.()
  }]
}

/** A Scope's libraries as a turn sends them. The main library alone is
 *  sent by its id, where there are others: the server then holds every
 *  tool in the chat to it, as to any other choice. */
function sentOf(scope: Scope, libraries: PublicLibrary[] | undefined): ChatLibraries {
  const libs = libraries ?? []
  const one = Array.isArray(scope) && scope.length === 1 && libs.length > 1 ? scope[0] : null
  return scopeBody(scope, libraries ? libs.length : undefined).library ?? one
}
