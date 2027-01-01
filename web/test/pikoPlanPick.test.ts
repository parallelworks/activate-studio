import { render, screen, fireEvent } from '@testing-library/react'
import { createElement } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { ChatProvider, PermissionPicker, type ChatAdapter } from '@parallelworks/ui/ai'
import { PIKO_PERMISSION_WORDS } from '../src/pwcode/permissionWords'
import { modesOffered, pickPlan } from '../src/pwcode/planPick'
import { STUDIO_MACHINE } from '../src/pwcode/newChatStart'

// The piko package leaves Plan out of an open chat's list everywhere. A
// session on this computer is offered it where its piko lists Plan, greyed
// with the limit where that is Read only; a pick goes to piko's plan route.

const WIRE = ['read-only', 'accept-edits', 'auto', 'bypass-permissions']
const LISTS = { permissionModes: [...WIRE, 'plan'], remoteMaxPermissionMode: 'auto' }

describe('Plan in an open chat', () => {
  it('is offered for a session on this computer whose piko lists it', () => {
    expect(modesOffered(WIRE, STUDIO_MACHINE, LISTS)).toEqual([...WIRE, 'plan'])
  })

  it('is greyed with the limit, not with "type /plan", where the limit is Read only', () => {
    const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
    render(createElement(ChatProvider, { adapter, currentUser: { username: 'alex' }, navigation: { toConversation: () => {}, toNewChat: () => {} } as never, config: { strings: { permissions: PIKO_PERMISSION_WORDS } } },
      createElement(PermissionPicker, { mode: 'read-only', ceiling: 'read-only', accepted: modesOffered(WIRE, STUDIO_MACHINE, LISTS), onPick: () => {} })))
    fireEvent.click(screen.getByText('Reads only'))
    expect(screen.getByText(/allow piko to read only from here/)).toBeInTheDocument()
    expect(screen.queryByText(/Type \/plan/)).toBeNull()
  })

  it('is not offered where piko does not list it, nor for a session on another machine', () => {
    expect(modesOffered(WIRE, STUDIO_MACHINE, { permissionModes: WIRE, remoteMaxPermissionMode: 'auto' })).not.toContain('plan')
    expect(modesOffered(WIRE, STUDIO_MACHINE, null)).not.toContain('plan')
    expect(modesOffered(WIRE, 'm2', LISTS)).not.toContain('plan')
  })

  it("goes to piko's plan route with no words, and sends nothing where the session is in Plan already", async () => {
    const seen: { url: string; method: string; body: string }[] = []
    const piko = vi.fn(async (input: RequestInfo | URL) => {
      const r = input as Request
      seen.push({ url: new URL(r.url).pathname, method: r.method, body: await r.text() })
      return new Response(JSON.stringify({ action: 'quiet', permissionMode: 'plan' }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }) as unknown as typeof fetch
    expect(await pickPlan(STUDIO_MACHINE, 's1', 'accept-edits', piko)).toBeNull()
    expect(seen).toEqual([{ url: '/api/code/machines/studio/sessions/s1/plan', method: 'POST', body: '{"args":""}' }])
    expect(await pickPlan(STUDIO_MACHINE, 's1', 'plan', piko)).toBeNull()
    expect(seen).toHaveLength(1)
  })

  it('says why a pick was refused', async () => {
    const said = 'piko on this computer allows at most Read only from the Studio, so Plan was not used.'
    const refused = (async () => new Response(JSON.stringify({ title: 'Conflict', status: 409, detail: said, pikoLimit: 'read-only' }), { status: 409, headers: { 'Content-Type': 'application/problem+json' } })) as unknown as typeof fetch
    expect(await pickPlan(STUDIO_MACHINE, 's1', 'accept-edits', refused)).toContain('at most Read only')
  })
})
