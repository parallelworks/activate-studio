import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useSyncExternalStore } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { startEffortPreference } from '@parallelworks/piko'
import { type BoundSetting, EffortPicker } from '@parallelworks/ui/ai'

// pw code's picker itself is the package's (AgentModelControls); here it
// shows the model it is given and picks Sonnet when pressed.
vi.mock('../src/code/AgentModelControls', () => ({
  AgentModelControls: ({ model, effort, allocation, claudeReady }: { model: BoundSetting; effort?: BoundSetting; allocation: BoundSetting; claudeReady: boolean }) => (
    <>
      <button type="button" data-ready={String(claudeReady)} onClick={() => model.onChange('claude-code/sonnet')}>{model.value ?? 'none'}</button>
      <button type="button" onClick={() => { model.onChange('org:openai/gpt-5'); allocation.onChange('alloc-2') }}>both</button>
      <button type="button" onClick={() => allocation.onChange('alloc-3')}>{`billed to ${allocation.value ?? 'none'}`}</button>
      {effort && <EffortPicker effort={effort.value} onPick={effort.onChange} disabled={effort.disabled} />}
    </>
  ),
}))
vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ models: [{ id: 'm', name: 'Studio model', provider: 'Local' }], providerIssues: [], unreachableSessions: [], selectedProvider: 'm', setSelectedProvider: () => {} }),
}))
vi.mock('../src/pwcode/PWCodeSession', () => ({ PwCodeWords: ({ children }: { children: React.ReactNode }) => <>{children}</> }))
vi.mock('../src/pwcode/session/usePlatformModels', () => ({ useOnlyHeldModel: () => '', usePlatformModels: () => undefined }))

import { getEffort, setEffort } from '../src/labelScope'
import { ComposerEngineSlot, NewChatMode } from '../src/pwcode/NewChatModel'
import { clearModelPick, firstMessagePick, pickModel, pickedModel } from '../src/pwcode/newChatPick'
import { firstMessageStart, forgetStarts, modeOf, onStart, setMachineLimits, setMode, setStart, startOf } from '../src/pwcode/newChatStart'
import { createStudioAdapter } from '../src/adapter'
import { forgetEngines, readEngine } from '../src/chatEngine'

import { layOut } from './layOut'

let canvas: HTMLElement
beforeEach(() => {
  forgetEngines()
  canvas = document.createElement('div')
  canvas.className = 'chat-canvas'
  canvas.setAttribute('data-engine', 'pwcode')
  document.body.appendChild(canvas)
  vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(url.startsWith('/api/chat/engine')
    ? { model: 'claude-code/haiku' }
    : { machines: [{ id: 'studio', claudeInstalled: true, claudeCodeAllowed: true }] }), { status: 200, headers: { 'Content-Type': 'application/json' } })))
})
afterEach(() => { vi.unstubAllGlobals(); localStorage.clear(); document.body.innerHTML = '' })

describe('a new piko chat, before its first message', () => {
  it('offers piko\'s models from the start, from the model Settings names, and the first message carries the pick', async () => {
    render(<ComposerEngineSlot conversationId={null} hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    const picker = await screen.findByRole('button', { name: 'claude-code/haiku' })
    await waitFor(() => expect(picker).toHaveAttribute('data-ready', 'true'))
    fireEvent.click(picker)
    expect(await screen.findByRole('button', { name: 'claude-code/sonnet' })).toBeInTheDocument()
    expect(pickedModel(null)?.model).toBe('claude-code/sonnet')
    // The chat gets its conversation with the first message, which says
    // what the session is to run on.
    expect(firstMessagePick('c1')).toEqual({ pwcodeModel: 'claude-code/sonnet' })
  })
  it('takes the model Settings names from what the page already knows, without reading it again', async () => {
    // The chat bar's menu has read what answers a new chat (and reads it
    // again as the person comes back to the tab); the picker that appears
    // because pw code now answers does not add a read of its own.
    await readEngine(null)
    const engineReads = () => vi.mocked(fetch).mock.calls.filter(([u]) => String(u).startsWith('/api/chat/engine')).length
    expect(engineReads()).toBe(1)
    render(<ComposerEngineSlot conversationId={null} hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    // The picker shows the model the page already had.
    const picker = await screen.findByRole('button', { name: /^(none|claude-code)/ })
    await waitFor(() => expect(picker).toHaveTextContent(/\/haiku$/))
    await act(async () => { await new Promise(r => setTimeout(r, 100)) })
    expect(engineReads()).toBe(1)
  })

  it('leaves the picking to the session once there is one, and to the Studio assistant\'s picker when it answers', async () => {
    const { rerender } = render(<ComposerEngineSlot conversationId="c2" hasSession />, { container: canvas.appendChild(document.createElement('div')) })
    expect(screen.queryByRole('button')).toBeNull()
    act(() => canvas.setAttribute('data-engine', 'studio'))
    rerender(<ComposerEngineSlot conversationId="c2" hasSession={false} />)
    expect(await screen.findByTestId('agents-model-chip')).toHaveTextContent(/^Studio model$/)
    act(() => canvas.setAttribute('data-engine', 'pwcode'))
    expect(await screen.findByRole('button', { name: 'claude-code/haiku' })).toBeInTheDocument()
  })
  it('offers the models of the machine the chat is set to start on', async () => {
    render(<ComposerEngineSlot conversationId="c8" hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    await screen.findByRole('button', { name: 'claude-code/haiku' })
    // It runs no Claude Code, so the model Settings names is not its model.
    act(() => setStart('c8', { machine: { id: 'm2', claudeInstalled: false } }))
    expect(await screen.findByRole('button', { name: 'none' })).toHaveAttribute('data-ready', 'false')
    act(() => setStart('c8', { machine: { id: 'm3', claudeInstalled: true, claudeCodeAllowed: true } }))
    expect(await screen.findByRole('button', { name: 'claude-code/haiku' })).toHaveAttribute('data-ready', 'true')
    act(() => setStart('c8', {}))
  })
  describe('with no model in Settings', () => {
    let engine: Record<string, unknown>
    beforeEach(() => {
      engine = { model: '', lastModel: 'me:openai/gpt-5', lastAllocation: 'alloc-1' }
      vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(url.startsWith('/api/chat/engine')
        ? engine : { machines: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })))
    })
    afterEach(() => { for (const id of ['c10', 'c11', 'c12']) { clearModelPick(id); setStart(id, {}) } })
    const show = (id: string) => render(<ComposerEngineSlot conversationId={id} hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })

    it('starts from the model the person chose last, with its allocation, which the Studio keeps', async () => {
      show('c10')
      expect(await screen.findByRole('button', { name: 'me:openai/gpt-5' })).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'billed to alloc-1' })).toBeInTheDocument()
      // The Studio knows it: the first message says nothing of it.
      expect(firstMessagePick('c10')).toEqual({})
      fireEvent.click(screen.getByRole('button', { name: 'billed to alloc-1' }))
      expect(firstMessagePick('c10')).toEqual({ pwcodeModel: 'me:openai/gpt-5', pwcodeAllocation: 'alloc-3' })
    })
    it('takes another with its allocation', async () => {
      show('c11')
      await screen.findByRole('button', { name: 'me:openai/gpt-5' })
      fireEvent.click(screen.getByRole('button', { name: 'both' }))
      expect(firstMessagePick('c11')).toEqual({ pwcodeModel: 'org:openai/gpt-5', pwcodeAllocation: 'alloc-2' })
      expect(await screen.findByRole('button', { name: 'billed to alloc-2' })).toBeInTheDocument()
    })
    it('has it on another machine only where that machine runs it', async () => {
      show('c12')
      await screen.findByRole('button', { name: 'me:openai/gpt-5' })
      act(() => setStart('c12', { machine: { id: 'm2' } }))
      expect(await screen.findByRole('button', { name: 'me:openai/gpt-5' })).toBeInTheDocument()
      // The Studio's machine's own, an inference server set up there.
      engine = { model: '', lastModel: 'inference-server/lab/m1', lastAllocation: '' }
      await act(async () => { await readEngine('c12') })
      expect(await screen.findByRole('button', { name: 'none' })).toBeInTheDocument()
      act(() => setStart('c12', {}))
      expect(await screen.findByRole('button', { name: 'inference-server/lab/m1' })).toBeInTheDocument()
    })
    it('is the one Settings names only where the person has chosen none, or theirs does not run there', async () => {
      engine = { model: 'me:openai/gpt-4.1', lastModel: 'claude-code/haiku', lastAllocation: '' }
      show('c10')
      expect(await screen.findByRole('button', { name: 'claude-code/haiku' })).toBeInTheDocument()
      act(() => setStart('c10', { machine: { id: 'm2', claudeInstalled: false } }))
      expect(await screen.findByRole('button', { name: 'me:openai/gpt-4.1' })).toBeInTheDocument()
      act(() => setStart('c10', {}))
      engine = { ...engine, lastModel: '' }
      await act(async () => { await readEngine('c10') })
      expect(await screen.findByRole('button', { name: 'me:openai/gpt-4.1' })).toBeInTheDocument()
    })
    it('is kept as it is picked, before any message', async () => {
      show('c11')
      await screen.findByRole('button', { name: 'me:openai/gpt-5' })
      fireEvent.click(screen.getByRole('button', { name: 'both' }))
      const kept = vi.mocked(fetch).mock.calls.filter(([u, i]) => u === '/api/chat/pwcode/model' && i?.method === 'PUT').map(([, i]) => JSON.parse(String(i?.body)))
      expect(kept.at(-1)).toEqual({ model: 'org:openai/gpt-5', allocation: 'alloc-2', machine: 'studio' })
    })
  })
  it('has piko\'s own effort until there is a session, and the Studio assistant\'s with its model', async () => {
    const { rerender } = render(<ComposerEngineSlot conversationId="c9" hasSession={false} />, { container: canvas.appendChild(document.createElement('div')) })
    // Nothing chosen: pw code's own default, high. The chat's own choice for
    // the Studio assistant is not pw code's.
    setEffort('low', 'c9')
    fireEvent.click(await screen.findByRole('button', { name: /^Effort: high$/i }))
    expect(firstMessagePick('c9')).toEqual({})
    const slider = await screen.findByRole('slider')
    expect(slider).toHaveAttribute('max', '4')
    fireEvent.keyDown(slider, { key: 'ArrowRight' })
    fireEvent.change(slider, { target: { value: '3' } })
    await waitFor(() => expect(firstMessagePick('c9')).toEqual({ pwcodeEffort: 'xhigh' }))
    rerender(<ComposerEngineSlot conversationId="c9" hasSession />)
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Effort/ })).toBeNull())
    act(() => canvas.setAttribute('data-engine', 'studio'))
    const chip = await screen.findByTestId('agents-model-chip')
    expect(chip).toHaveTextContent('Studio model, low')
    // The menu draws only the rows in view, and jsdom has no heights.
    layOut()
    fireEvent.click(chip)
    const levels = () => screen.getAllByRole('option').map(o => o.textContent)
    await waitFor(() => expect(levels()).toEqual(['Default', 'Low', 'Medium', 'High', 'Extra high', 'Max', 'Studio model']))
    await userEvent.click(screen.getByRole('option', { name: 'Default' }))
    await waitFor(() => expect(screen.getByTestId('agents-model-chip')).toHaveTextContent(/^Studio model$/))
    expect(getEffort('c9')).toBe('')
  })
  describe('the permission mode', () => {
    afterEach(() => { forgetStarts() })
    // On the line under the box, where NewChatTarget draws it.
    const Mode = ({ id }: { id: string }) => <NewChatMode conversationId={id} machine={useSyncExternalStore(onStart, () => startOf(id)).machine?.id ?? 'studio'} />
    const show = (id: string) => render(<Mode id={id} />, { container: canvas.appendChild(document.createElement('div')) })
    const chip = () => screen.findByLabelText(/what the agent may do/i)

    it('is picked on the Studio\'s own machine too, and starts at auto', async () => {
      act(() => setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: 'auto', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'] }]))
      show('c20')
      const picker = await chip()
      expect(picker).toHaveTextContent('Auto')
      expect(firstMessageStart('c20')).toEqual({ pwcodeMode: 'auto' })
      // Up to the machine's remote permission ceiling, and no further.
      const u = userEvent.setup()
      await u.click(picker)
      const offered = (await screen.findAllByRole('option')).map(o => o.textContent ?? '')
      expect(offered.some(o => /auto/i.test(o))).toBe(true)
      expect(offered.some(o => /bypass/i.test(o))).toBe(false)
      await u.click(screen.getByRole('option', { name: /accept edits/i }))
      await waitFor(() => expect(modeOf('c20')).toBe('accept-edits'))
      expect(firstMessageStart('c20')).toEqual({ pwcodeMode: 'accept-edits' })
    })
    it('is plan where the person picks Plan, and the first message starts the session in it', async () => {
      act(() => setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: 'auto', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'] }]))
      show('c22')
      const u = userEvent.setup()
      await u.click(await chip())
      await u.click(await screen.findByRole('option', { name: /plan/i }))
      await waitFor(() => expect(modeOf('c22')).toBe('plan'))
      expect(await chip()).toHaveTextContent('Plan')
      // It was left out of the message, and the session started in auto.
      expect(firstMessageStart('c22')).toEqual({ pwcodeMode: 'plan' })
    })
    it('keeps Read only picked, shown and sent, when piko is silent at the next listing', async () => {
      act(() => setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: 'auto', permissionModes: ['read-only', 'accept-edits', 'auto', 'bypass-permissions', 'plan'] }]))
      show('c23')
      const u = userEvent.setup()
      await u.click(await chip())
      await u.click(await screen.findByRole('option', { name: /read only/i }))
      await waitFor(() => expect(modeOf('c23')).toBe('read-only'))
      act(() => setMachineLimits([{ id: 'studio' }]))
      // The picker went away, and the chat started in auto.
      expect(await chip()).toHaveTextContent('Read only')
      expect(modeOf('c23')).toBe('read-only')
      expect(firstMessageStart('c23')).toEqual({ pwcodeMode: 'read-only' })
    })
    it('is held to the ceiling of the machine the chat moves to, and left to the server where that is not known', async () => {
      act(() => setMachineLimits([{ id: 'studio', remoteMaxPermissionMode: 'bypass-permissions' }, { id: 'm2', remoteMaxPermissionMode: 'read-only' }]))
      show('c21')
      await chip()
      act(() => setMode('c21', 'bypass-permissions'))
      expect(modeOf('c21')).toBe('bypass-permissions')
      act(() => setStart('c21', { machine: { id: 'm2' } }))
      expect(modeOf('c21')).toBe('read-only')
      await waitFor(async () => expect(await chip()).toHaveTextContent('Read only'))
      // A machine the start's listing has not described: no picker, and no
      // mode is sent, so the server holds the session to what it takes.
      act(() => setStart('c21', { machine: { id: 'm9' } }))
      await waitFor(() => expect(screen.queryByTestId('pwcode-new-mode')).toBeNull())
      expect(modeOf('c21')).toBe('auto')
      const sent = firstMessageStart('c21')
      expect(sent).toMatchObject({ pwcodeMachine: 'm9' })
      expect(sent.pwcodeMode).toBeUndefined()
    })
  })
  it('is sent with the chat\'s first message to the Studio', async () => {
    pickModel(null, { model: 'claude-code/opus', allocation: 'alloc-1' })
    localStorage.setItem(`studio.code.${startEffortPreference.key}`, '"max"')
    let sent: Record<string, unknown> = {}
    vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
      sent = JSON.parse(String(init?.body))
      return new Response('', { status: 500 })
    }))
    const stream = createStudioAdapter().streamCompletion!
    await stream({ conversationId: 'c3', model: 'm', messages: [{ role: 'user', content: 'Hi' }] } as never, { onToken: () => {}, onDone: () => {}, onError: () => {} } as never, new AbortController().signal).catch(() => {})
    expect(sent).toMatchObject({ conversationId: 'c3', pwcodeModel: 'claude-code/opus', pwcodeAllocation: 'alloc-1', pwcodeEffort: 'max' })
  })
})
