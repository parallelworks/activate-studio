import type { PwCodePlatformModelList } from '@parallelworks/piko'
import { useChat } from '@parallelworks/ui/ai'
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { heldModels, useHeldModelCount } from '../ownModel'

/** Model sources that are not ACTIVATE: their models are not ones pw code can run. */
const NOT_ACTIVATE = new Set(['endpoint', 'env-endpoint', 'admin-endpoint', 'sidecar', 'none'])

const EMPTY: PwCodePlatformModelList['models'] = []

/** How long where the models come from is kept: a chat switched to reads
 *  it again only after this, and the setting changes rarely. */
const SOURCE_KEPT_MS = 60_000

// Where the Studio's models come from (GET /api/access), kept for the page.
const modelSource: { value: string | null; at: number; read: Promise<string | null> | null } = { value: null, at: 0, read: null }

function readModelSource(): Promise<string | null> {
  if (modelSource.read && Date.now() - modelSource.at < SOURCE_KEPT_MS) return modelSource.read
  modelSource.at = Date.now()
  modelSource.read = fetch('/api/access')
    .then(r => (r.ok ? r.json() : null))
    .then((a: { models?: { source?: string } } | null) => (modelSource.value = a?.models?.source ?? null))
    .catch(() => { modelSource.read = null; return modelSource.value })
  return modelSource.read
}

// ACTIVATE's own list for piko (GET /api/chat/models?for=piko), where the
// Studio's models come from elsewhere: read with the viewer's ACTIVATE
// sign-in at ACTIVATE's gateway, never with the endpoint's key; empty
// with none.
type ActivateList = { models: PwCodePlatformModelList['models']; providerIssues: PwCodePlatformModelList['providerIssues']; error: unknown; isLoading: boolean; at: number }
const NOT_READ: ActivateList = { models: EMPTY, providerIssues: [], error: null, isLoading: true, at: 0 }
let activateList: ActivateList = NOT_READ
let activateRead: Promise<void> | null = null
const activateHeard = new Set<() => void>()
const onActivateList = (f: () => void) => { activateHeard.add(f); return () => { activateHeard.delete(f) } }
function setActivateList(next: ActivateList) { activateList = next; for (const f of activateHeard) f() }

function readActivateList(refresh = false): Promise<void> {
  if (activateRead && !refresh) return activateRead
  if (!refresh && activateList.at && Date.now() - activateList.at < SOURCE_KEPT_MS) return Promise.resolve()
  setActivateList({ ...activateList, isLoading: true })
  const read: Promise<void> = fetch(`/api/chat/models?for=piko${refresh ? '&refresh=1' : ''}`)
    .then(r => (r.ok ? r.json() : Promise.reject(new Error(`ACTIVATE's models could not be read (${r.status}).`))))
    .then((d: { models?: PwCodePlatformModelList['models']; providerIssues?: PwCodePlatformModelList['providerIssues']; error?: string | null }) => {
      if (activateRead !== read) return
      setActivateList({ models: d.models ?? EMPTY, providerIssues: d.providerIssues ?? [], error: d.error ? { message: d.error } : null, isLoading: false, at: Date.now() })
    })
    .catch((e: unknown) => { if (activateRead === read) setActivateList({ models: EMPTY, providerIssues: [], error: e, isLoading: false, at: Date.now() }) })
    .finally(() => { if (activateRead === read) activateRead = null })
  activateRead = read
  return read
}

/** Forgets where the models come from, and ACTIVATE's list, for the next person. */
export function forgetModelSource(): void {
  modelSource.value = null
  modelSource.at = 0
  modelSource.read = null
  activateRead = null
  setActivateList(NOT_READ)
}

/** The one model a new chat held for want of one can choose, '' where there
 *  are several or none, or where they come from is not known to be ACTIVATE. */
export function useOnlyHeldModel(): string {
  const count = useHeldModelCount()
  const [source, setSource] = useState<string | null>(() => modelSource.value)
  useEffect(() => {
    if (count !== 1) return
    let gone = false
    readModelSource().then(v => { if (!gone) setSource(v) }, () => {})
    return () => { gone = true }
  }, [count])
  return count === 1 && source !== null && !NOT_ACTIVATE.has(source) ? heldModels()?.[0]?.id ?? '' : ''
}

/**
 * The platform models a pw code session can run: the chat's own models
 * (useChat) while they come from ACTIVATE; ACTIVATE's own list, read for
 * piko, while the Studio takes its models from an OpenAI-compatible
 * endpoint or a local model server, whose models pw code cannot reach
 * (none where the viewer is not signed in to ACTIVATE). While the source
 * is unknown (the access status has not answered, or failed) the chat's
 * models stand. activateWhy (EngineInfo.activateWhy, #1521): piko for the
 * ACTIVATE account does not answer now, so the group is that one line
 * and asks nothing; once it clears, the list is read again.
 */
export function usePlatformModels(activateWhy?: string | null): PwCodePlatformModelList {
  const { models, providerIssues, refreshModels, isLoadingModels, modelsError } = useChat()
  const [source, setSource] = useState<string | null>(() => modelSource.value)
  useEffect(() => {
    let gone = false
    readModelSource().then(v => { if (!gone) setSource(v) }, () => {})
    return () => { gone = true }
  }, [])
  const offList = source !== null && NOT_ACTIVATE.has(source)
  const down = activateWhy || ''
  const own = useSyncExternalStore(onActivateList, () => activateList)
  // ACTIVATE's list is read where it is the one shown, and read again on
  // the way back from down, as the chat's is then.
  const wasDown = useRef(false)
  useEffect(() => {
    const back = wasDown.current && !down
    wasDown.current = !!down
    if (down) return
    if (offList) void readActivateList(back)
    else if (back) refreshModels?.()
  }, [down, offList, refreshModels])
  return useMemo(() => {
    if (down) return { models: EMPTY, providerIssues: [], isLoading: false, error: { message: down }, refresh: refreshModels }
    if (offList) return { models: own.models, providerIssues: own.providerIssues, isLoading: own.isLoading, error: own.error, refresh: () => { void readActivateList(true) } }
    return { models: heldModels() ?? models, providerIssues, isLoading: isLoadingModels, error: modelsError, refresh: refreshModels }
  }, [down, offList, own, models, providerIssues, isLoadingModels, modelsError, refreshModels])
}
