import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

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
const api = {
  useClaudeModels: () => ({ data: [], error: undefined, isLoading: false, mutate: async () => undefined }),
  useAntigravityModels: () => ({ data: undefined, error: undefined, isLoading: false, mutate: async () => undefined }),
} as unknown as Parameters<typeof AgentModelControls>[0]['api']
const endpoints = { models: [{ id: 'inference-server/stand/bed-coder', model: 'bed-coder', endpoint: 'stand', host: '127.0.0.1:7790' }], failed: [] }

function chip(onEndpoint: boolean) {
  return render(<PwCodeWords><AgentModelControls api={api} machine="studio" machineName="box" claudeReady={false} canStart
    model={setting('inference-server/stand/bed-coder')} allocation={setting(null)} account={undefined}
    panel={null} onPanelChange={() => {}} endpoints={endpoints} onEndpoint={onEndpoint} /></PwCodeWords>)
}

// The model chip names the endpoint's host only in the Studio's piko for
// endpoints, where the host is where the chat's text goes. A chat in the
// account's piko on an entry the person made names it as v1.236 did.
describe('the model chip of a chat on an endpoint', () => {
  it('names the host in the Studio\'s piko for endpoints', async () => {
    chip(true)
    expect(await screen.findByText(/bed-coder · 127\.0\.0\.1:7790/)).toBeInTheDocument()
  })

  it('names the entry in the account\'s piko, as v1.236 did', async () => {
    chip(false)
    expect(await screen.findByTestId('agents-model-chip')).toHaveTextContent('stand/bed-coder')
    expect(document.body.textContent).not.toContain('127.0.0.1:7790')
  })
})
