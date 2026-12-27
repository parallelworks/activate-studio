import { afterEach, describe, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'
import { pwClient } from '../src/pwcode/api'
import { limitsOf, setMachineLimits, STUDIO_MACHINE } from '../src/pwcode/newChatStart'
import { onPolicyChanged } from '../src/pwcode/pikoLimit'

// A mode above piko's limit on this computer, as piko gave it at that
// moment, is refused by the Studio (server-go chat/pwcodelimitnow.go) with
// the limit it read. The list narrows to it at once, and an open chat reads
// its machine again, with no reload.

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function wide() {
  setMachineLimits([{ id: STUDIO_MACHINE, remoteMaxPermissionMode: 'bypass-permissions', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'] }])
}

afterEach(() => { vi.unstubAllGlobals() })

describe("a mode refused at piko's limit", () => {
  it("narrows this computer's list and has the open chat read its machine again, from a mode change's refusal", async () => {
    wide()
    const heard = vi.fn()
    const stop = onPolicyChanged(heard)
    const refused = async () => json({ title: 'Conflict', status: 409, detail: 'piko on this computer allows at most Accept edits from the Studio, so Auto was not used.', pikoLimit: 'accept-edits' }, 409)
    const r = await pwClient.PATCH('/api/code/machines/{machine}/sessions/{id}/settings',
      { params: { path: { machine: STUDIO_MACHINE, id: 's1' } }, body: { permissionMode: 'auto' } as never, fetch: refused })
    stop()
    expect(r.response.status).toBe(409)
    expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('accept-edits')
    // The modes piko knows stay as they were.
    expect(limitsOf(STUDIO_MACHINE)?.accepted).toContain('auto')
    expect(heard).toHaveBeenCalledTimes(1)
  })

  it('reads the machine again and keeps the list where piko did not answer, as it names no limit', async () => {
    wide()
    const heard = vi.fn()
    const stop = onPolicyChanged(heard)
    const refused = async () => json({ title: 'Conflict', status: 409, detail: 'piko on this computer is not answering, so its limit could not be read.', pikoLimit: '' }, 409)
    await pwClient.PATCH('/api/code/machines/{machine}/sessions/{id}/settings',
      { params: { path: { machine: STUDIO_MACHINE, id: 's1' } }, body: { permissionMode: 'auto' } as never, fetch: refused })
    stop()
    expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('bypass-permissions')
    expect(heard).toHaveBeenCalledTimes(1)
  })

  it('leaves the list alone for any other refusal', async () => {
    wide()
    const heard = vi.fn()
    const stop = onPolicyChanged(heard)
    const other = async () => json({ title: 'Conflict', status: 409, detail: 'The Studio is still connecting to this session.' }, 409)
    await pwClient.PATCH('/api/code/machines/{machine}/sessions/{id}/settings',
      { params: { path: { machine: STUDIO_MACHINE, id: 's1' } }, body: { permissionMode: 'auto' } as never, fetch: other })
    stop()
    expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('bypass-permissions')
    expect(heard).not.toHaveBeenCalled()
  })

  it("narrows a new chat's list from the refused first message, which is said", async () => {
    wide()
    const said = 'piko on this computer allows at most Accept edits from the Studio, so Auto was not used. Choose a narrower mode, or raise the limit in Settings, piko, Permissions.'
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input instanceof Request ? input.url : input)
      if (url.endsWith('/api/chat/stream')) {
        return new Response(`event: error\ndata: ${JSON.stringify({ message: said, kind: 'pwcode', pikoLimit: 'accept-edits' })}\n\n`, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
      }
      return json({})
    }))
    const adapter = createStudioAdapter()
    const failed = await adapter.streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hello' }], conversationId: 'c-limit' } as never, { onContent: () => {} } as never).then(() => '', (e: Error) => e.message)
    expect(failed).toContain('at most Accept edits')
    expect(limitsOf(STUDIO_MACHINE)?.ceiling).toBe('accept-edits')
  })
})
