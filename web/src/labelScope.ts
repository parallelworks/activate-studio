/** Conversation label scope: the chat adapter reads this at request time, so
 *  it lives outside React state. Set from the ChatView scope chips. */
let scope: string[] = []

export function getLabelScope(): string[] {
  return scope
}

export function setLabelScope(tags: string[]): void {
  scope = tags
}


/** The persona chosen for the current conversation, read by the adapter
 *  when it sends a turn. Module state rather than a prop because the
 *  composer belongs to the chat package. */
let persona: string | null = null
export function setPersona(name: string | null): void { persona = name || null }
export function getPersona(): string | null { return persona }

/** The libraries the assistant searches and queries in this chat, as the
 *  request sends them: "all", one id, or a list of ids; null leaves it to
 *  the server, which means the knowledge base. Set from the chat's Scope
 *  menu (scope.ts keeps the choice). */
export type ChatLibraries = string | string[] | null
let chatLibrary: ChatLibraries = null
export function setChatLibrary(v: ChatLibraries): void { chatLibrary = (Array.isArray(v) ? (v.length ? v : null) : v || null) }
export function getChatLibrary(): ChatLibraries { return chatLibrary }

/** The kinds of tools left on under +, Tools, as the chat package has them,
 *  for what piko's view sends (pwcode/sentScope.ts); null until the list is
 *  read, which leaves the chat's as they were. */
let chatTools: string[] | null = null
export function setChatTools(ids: readonly string[] | null): void { chatTools = ids ? [...ids] : null }
export function getChatTools(): string[] | null { return chatTools }

/** Reasoning effort for the chat's turns: '' leaves it to the model, else
 *  one of EFFORTS. Each conversation keeps its own, a new chat starts from
 *  the last one chosen, and both are kept in this browser. */
export const EFFORTS = [
  { value: '', label: 'Default' },
  { value: 'low', label: 'Low' },
  { value: 'medium', label: 'Medium' },
  { value: 'high', label: 'High' },
  { value: 'xhigh', label: 'Extra high' },
  { value: 'max', label: 'Max' },
] as const
/** The same names on pw code's effort slider, which has its own as they are
 *  sent ("xhigh"). */
export const EFFORT_WORDS = { low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high', max: 'Max' }
const EFFORT_LAST = 'ade-chat-effort'
const EFFORT_BY_CHAT = 'ade-chat-effort-by-chat'
const valid = (v: unknown): string => (typeof v === 'string' && EFFORTS.some(e => e.value === v) ? v : '')
function byChat(): Record<string, string> {
  try { return JSON.parse(localStorage.getItem(EFFORT_BY_CHAT) || '{}') as Record<string, string> } catch { return {} }
}
export function getEffort(conversationId?: string | null): string {
  try {
    if (conversationId) {
      const kept = byChat()[conversationId]
      if (kept !== undefined) return valid(kept)
    }
    return valid(localStorage.getItem(EFFORT_LAST))
  } catch { return '' }
}
/** Whether the conversation has chosen an effort of its own. */
export function hasEffort(conversationId: string): boolean {
  try { return byChat()[conversationId] !== undefined } catch { return false }
}
export function setEffort(value: string, conversationId?: string | null): void {
  const v = valid(value)
  try {
    localStorage.setItem(EFFORT_LAST, v)
    if (conversationId) {
      const all = byChat()
      all[conversationId] = v
      // Keep the map small: the newest 200 conversations.
      const keys = Object.keys(all)
      for (const k of keys.slice(0, Math.max(0, keys.length - 200))) delete all[k]
      localStorage.setItem(EFFORT_BY_CHAT, JSON.stringify(all))
    }
  } catch { /* storage unavailable: the choice lasts until reload */ }
  window.dispatchEvent(new CustomEvent('ade:chat-effort', { detail: { value: v, conversationId: conversationId ?? null } }))
}

/** What answers a conversation lives in chatEngine.ts, the one place the
 *  chat's parts learn it from. */
export { type Engine, getLastEngine, knowEngine, knownEngine, switchEngine } from './chatEngine'
