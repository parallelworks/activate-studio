import { act, cleanup, fireEvent, render, waitFor } from '@testing-library/react'
import { expect, vi } from 'vitest'

// A page of the chat, loaded afresh as one person or another, for the tests
// of what is kept by person (draftByPerson, keptByPerson).

/** Who the page is for: someone signed in on a Studio with sign-in, a
 *  visitor there, or the one person of a Studio without sign-in. */
export type Who = { as: string } | 'visitor' | 'single' | 'unanswered'

export const SHARED = '22222222-0000-4000-8000-000000000000'
const now = new Date().toISOString()

export function studio(who: Who, shared?: { owner: string }) {
  const user = typeof who === 'object' ? { id: `id-${who.as}`, username: who.as } : { id: 'user', username: 'user' }
  const chat = shared && { id: SHARED, title: 'Plan', owner: shared.owner, isOwner: typeof who === 'object' && who.as === shared.owner, canCollaborate: false, createdAt: now, updatedAt: now }
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://studio.example')
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    switch (url.pathname) {
      case '/api/config':
        // Not answered: the page goes on with its defaults, not knowing who it is for.
        if (who === 'unanswered') throw new TypeError('Failed to fetch')
        return json({ aiEnabled: true, features: {}, libraries: [], suggestedPrompts: [], user, signIn: who !== 'single', ...(who === 'visitor' ? { signedOut: true } : {}) })
      case '/api/chat/models': return json({ models: [{ id: 'm', object: 'model', name: 'm', provider: 'p', provider_type: 'local', provider_name: 'local' }], unreachableSessions: [] })
      case '/api/tags': return json({ tags: [] })
      case '/api/extensions': return json({ personas: [] })
      case '/api/chat/engine': return json({ setting: 'auto', default: 'studio', current: 'studio', answered: true, pwcode: true, reason: null, model: '' })
      case '/api/me/model-key': return json({ authEnabled: who !== 'single', sharedHistory: true, verified: true, mode: 'stored' })
      case '/api/chat/conversations': return json(chat ? [{ ...chat, messageCount: 1 }] : [])
      case `/api/chat/conversations/${SHARED}`: return chat ? json({ ...chat, messages: [{ id: 'u1', role: 'user', content: 'The plan, first part.', parentId: null }], activeBranchId: 'u1' }) : new Response('{}', { status: 404 })
      case `/api/chat/conversations/${SHARED}/generating`: return json(null)
    }
    return json({})
  }))
}

/** A page of the Studio loaded afresh, as `who`, on the start screen or on
 *  the shared chat: its box, once drawn. */
export async function load(who: Who, open?: { owner: string }): Promise<HTMLTextAreaElement> {
  cleanup()
  studio(who, open)
  location.hash = open ? `#chat=${SHARED}` : ''
  vi.resetModules()
  const { setChatListFilter } = await import('../src/adapter')
  setChatListFilter('all')
  const { ChatView } = await import('../src/views/ChatView')
  render(<ChatView />)
  if (open) await waitFor(() => expect(document.querySelector('.chat-canvas')!.textContent).toContain('The plan, first part.'), { timeout: 5000 })
  return await waitFor(() => {
    const box = document.querySelector<HTMLTextAreaElement>('.chat-canvas textarea')
    expect(box).not.toBeNull()
    return box!
  }, { timeout: 5000 })
}

export async function type(box: HTMLTextAreaElement, text: string) {
  await act(async () => { fireEvent.change(box, { target: { value: text } }) })
  await act(async () => { await new Promise(r => setTimeout(r, 50)) })
}

/** The browser's storage itself, under whatever the page that loaded last
 *  in this test file does with it. */
type Own = Pick<Storage, 'getItem' | 'setItem'>
export const own = (): Own => (Storage.prototype as unknown as Record<symbol, Own | undefined>)[Symbol.for('studio.storage.own')] ?? Storage.prototype
export const stored = (key: string) => own().getItem.call(localStorage, key)

/** What a version before this one left in the start screen's box. */
export const leftFromBefore = (text: string) => own().setItem.call(localStorage, 'aiChatDraft:new', JSON.stringify({ text, savedAt: Date.now() }))

