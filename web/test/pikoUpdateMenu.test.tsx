import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@parallelworks/ui/ai', async original => ({
  ...(await original<typeof import('@parallelworks/ui/ai')>()),
  useChat: () => ({ currentConversation: { id: 'c1', messages: [] }, isStreaming: false, loadConversation: vi.fn(async () => {}) }),
}))
vi.mock('../src/code/AgentModelControls', () => ({ AgentModelControls: () => null }))

import { PWCodeEngine } from '../src/components/PWCodeEngine'
import { forgetEngines } from '../src/chatEngine'

const engine = { setting: 'auto', default: 'pwcode', current: 'pwcode', pwcode: true, harnesses: [], harnessAgent: '' }
const READY = { state: 'ready', installed: { path: '/home/ada/.local/bin/pw', kind: 'pw', version: 'v8.3.0' } }

function serve() {
  const calls: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}`)
    const body = url.startsWith('/api/chat/engine') ? engine
      : url === '/api/piko/offer' ? READY
      : url === '/api/piko/offer?look=1' ? { ...READY, update: { version: 'v8.5.0' } }
      : url === '/api/piko/update' ? { phase: 'idle' }
      : url === '/api/config' ? { platform: false } : {}
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
  return calls
}

beforeEach(() => { localStorage.clear(); forgetEngines() })
afterEach(() => { vi.unstubAllGlobals() })

describe("the chat menu's piko row", () => {
  it('says an update is available, looked for only while the menu is open', async () => {
    const calls = serve()
    render(<PWCodeEngine conversationId="c1" />)
    const menu = await screen.findByTitle(/^What answers this conversation/)
    expect(calls).not.toContain('GET /api/piko/offer?look=1')
    fireEvent.click(menu)
    const line = await screen.findByTestId('piko-update')
    expect(line).toHaveTextContent('Update available: pw v8.5.0 on this computer')
    expect(screen.getByRole('button', { name: 'Update' })).toBeInTheDocument()
    await waitFor(() => expect(calls.filter(c => c === 'GET /api/piko/offer?look=1')).toHaveLength(1))
  })
})
