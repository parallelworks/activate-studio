import { render, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

// The chat's own state, as a ChatProvider gives it: one platform model.
vi.mock('@parallelworks/ui/ai', async importOriginal => ({
  ...await importOriginal<typeof import('@parallelworks/ui/ai')>(),
  useChat: () => ({
    models: [{ id: 'org:openai/gpt-5', name: 'GPT-5', provider: 'org:openai', provider_type: 'openai', provider_name: 'openai' }],
    providerIssues: [], refreshModels: () => {}, isLoadingModels: false, modelsError: null, currentUser: { username: 'ada' },
  }),
}))

import { AgentModelControls } from '../src/code/AgentModelControls'
import { PwCodeWords } from '../src/pwcode/PWCodeSession'

const setting = (value: string | null) => ({ value, onChange: () => {}, disabled: false })

// piko 0.14.0 lists a machine's Antigravity models where the host says
// Antigravity can run. The Studio passes no Antigravity route on and does not
// start a session on one, so its picker neither asks for them nor lists one,
// whatever the machine's record says.
describe('the model picker and Antigravity', () => {
  it('asks no machine for Antigravity models and lists none', async () => {
    const asked: boolean[] = []
    const api = {
      useClaudeModels: () => ({ data: [], error: undefined, isLoading: false, mutate: async () => undefined }),
      useAntigravityModels: (_machine: string, enabled: boolean) => {
        asked.push(enabled)
        return { data: enabled ? [{ id: 'acp/antigravity/gemini-4', name: 'Gemini 4' }] : undefined, error: undefined, isLoading: false, mutate: async () => undefined }
      },
    } as unknown as Parameters<typeof AgentModelControls>[0]['api']
    render(<PwCodeWords><AgentModelControls api={api} machine="m1" machineName="box" claudeReady={false} canStart
      model={setting('acp/antigravity/gemini-4')} allocation={setting(null)} account={undefined}
      panel="models" onPanelChange={() => {}} /></PwCodeWords>)
    await waitFor(() => expect(document.body.textContent).toContain('GPT-5'))
    expect(asked.length).toBeGreaterThan(0)
    expect(asked.every(e => !e)).toBe(true)
    expect(document.body.textContent).not.toContain('Gemini 4')
  })
})
