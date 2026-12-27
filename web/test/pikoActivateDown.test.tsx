import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { BoundSetting } from '@parallelworks/ui/ai'

// The package's picker is stood in for: it shows the model it is given and
// the line ACTIVATE's group has in place of its models.
vi.mock('../src/code/AgentModelControls', () => ({
  AgentModelControls: ({ model, platform, onPanelChange }: { model: BoundSetting; platform?: { error?: { message?: string } | null; models?: unknown[] }; onPanelChange?: (open: boolean) => void }) => (
    <>
      <button type="button" data-testid="open-models" onClick={() => onPanelChange?.(true)}>models</button>
      <span data-testid="picked">{model.value ?? 'none'}</span>
      <span data-testid="activate-group">{platform?.error?.message ?? `${platform?.models?.length ?? 0} models`}</span>
    </>
  ),
}))
vi.mock('../src/pwcode/PWCodeSession', () => ({ PwCodeWords: ({ children }: { children: React.ReactNode }) => <>{children}</> }))
const refresh = vi.fn()
// The hook gives ACTIVATE's group as the one line while piko for the
// account does not answer (usePlatformModels.test.tsx has the rest).
vi.mock('../src/pwcode/session/usePlatformModels', () => ({
  useOnlyHeldModel: () => '',
  usePlatformModels: (why?: string | null) => (why ? { ...platformList, models: [], error: { message: why } } : platformList),
}))
const platformList = { models: [{ id: 'me:openai/gpt-5' }], providerIssues: [], isLoading: false, error: null, refresh: () => refresh() }

import { ComposerEngineSlot } from '../src/pwcode/NewChatModel'
import { clearModelPick, pickedModel } from '../src/pwcode/newChatPick'
import { forgetEngines, readEngine } from '../src/chatEngine'
import { forgetEndpointModels } from '../src/pwcode/endpoints'

const WHY = "ACTIVATE's models are not available now: piko for your ACTIVATE account did not start on this computer; the Studio's log has what pw said. Your endpoint's models still answer."
let engine: Record<string, unknown>
let canvas: HTMLElement
beforeEach(() => {
  forgetEngines()
  forgetEndpointModels()
  refresh.mockClear()
  canvas = document.createElement('div')
  canvas.className = 'chat-canvas'
  canvas.setAttribute('data-engine', 'pwcode')
  document.body.appendChild(canvas)
  engine = { pwcode: true, reason: null, onEndpoint: true, activateWhy: WHY, lastModel: 'me:openai/gpt-5', default: 'pwcode', setting: 'auto' }
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    let body: unknown = { machines: [{ id: 'studio' }] }
    if (url.startsWith('/api/chat/engine')) body = engine
    else if (url.startsWith('/api/piko/models')) body = { models: [{ id: 'inference-server/lab/coder', model: 'coder', endpoint: 'lab', host: 'lab.example.org', ours: true }], failed: [] }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})
afterEach(() => { vi.unstubAllGlobals(); localStorage.clear(); clearModelPick(null); document.body.innerHTML = '' })

describe("a new piko chat's model list opened after ACTIVATE's piko stopped answering", () => {
  it('asks again as it opens, so it says so at that read and lists no ACTIVATE model', async () => {
    engine = { ...engine, activateWhy: null, onEndpoint: false }
    render(<ComposerEngineSlot conversationId={null} hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    await waitFor(() => expect(screen.getByTestId('activate-group')).toHaveTextContent('1 models'))
    // piko for the account stops answering; the page asks nothing by itself.
    engine = { ...engine, activateWhy: WHY, onEndpoint: true }
    const reads = () => vi.mocked(fetch).mock.calls.map(([u]) => String(u)).filter(u => u.startsWith('/api/chat/engine'))
    const before = reads().length
    fireEvent.click(screen.getByTestId('open-models'))
    await waitFor(() => expect(screen.getByTestId('activate-group')).toHaveTextContent(WHY))
    // One read, which asks afresh, not for the answer kept.
    expect(reads().slice(before)).toHaveLength(1)
    expect(new URL(reads().at(-1)!, 'http://studio.example').searchParams.get('check')).toBe('1')
  })
})

describe("a new piko chat while ACTIVATE's piko does not answer and the Studio's endpoint does", () => {
  it("keeps the person's model, says why in one line, and a press sets the endpoint's model", async () => {
    // The composer, with what the person typed in its box.
    const composer = canvas.appendChild(document.createElement('div'))
    composer.className = 'chat-composer'
    const box = composer.appendChild(document.createElement('textarea'))
    box.value = 'What is the pump margin?'
    render(<ComposerEngineSlot conversationId={null} hasSession={false} />, { container: composer.appendChild(document.createElement('div')) })
    // ACTIVATE's group is the one line; the person's last model stays.
    await waitFor(() => expect(screen.getByTestId('activate-group')).toHaveTextContent(WHY))
    expect(screen.getByTestId('picked')).toHaveTextContent('me:openai/gpt-5')
    const line = await screen.findByTestId('pwcode-activate-down')
    expect(line).toHaveTextContent(WHY)
    const use = await screen.findByRole('button', { name: 'Use coder on your endpoint' })
    expect(pickedModel(null)).toBeUndefined()
    fireEvent.click(use)
    // The picker is set and the cursor is back in the box with what was
    // typed; nothing is sent, and the line goes.
    expect(pickedModel(null)?.model).toBe('inference-server/lab/coder')
    expect(document.activeElement).toBe(box)
    expect(box.value).toBe('What is the pump margin?')
    await waitFor(() => expect(screen.queryByTestId('pwcode-activate-down')).toBeNull())
    expect(vi.mocked(fetch).mock.calls.some(([u, init]) => String(u).includes('/api/chat/stream') || (init as RequestInit | undefined)?.method === 'POST')).toBe(false)
  })

  it("goes back by itself when ACTIVATE's piko answers again: the line goes and ACTIVATE's models are listed", async () => {
    render(<ComposerEngineSlot conversationId={null} hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    await screen.findByTestId('pwcode-activate-down')
    engine = { ...engine, activateWhy: null, onEndpoint: false }
    await act(async () => { await readEngine(null) })
    await waitFor(() => expect(screen.queryByTestId('pwcode-activate-down')).toBeNull())
    expect(screen.getByTestId('activate-group')).toHaveTextContent('1 models')
  })
})
