import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { ChatProvider, SessionView, type ChatAdapter } from '@parallelworks/ui/ai'
import type { PwCodeSendNow } from '@parallelworks/piko'
import { sendNowProps } from '../src/pwcode/session/sendNow'

afterEach(cleanup)

const adapter = { listConversations: async () => [], getConversation: async () => null } as unknown as ChatAdapter
const asked = { id: 'u1', role: 'user', content: 'look at the build', createdAt: new Date().toISOString() } as never
const steered = { id: 'n1', role: 'user', content: 'also check the logs', createdAt: new Date().toISOString() } as never

function view(sendNow: PwCodeSendNow) {
  return (
    <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ push: () => {}, replace: () => {} } as never}>
      <SessionView
        sessionKey="s1" messages={[asked]} queuedMessages={[steered]} queueDelivery={() => 'nextStep'}
        {...sendNowProps(sendNow, 'm1')}
        turn={{ running: true, onStop: () => {} }} onSend={() => {}} label="piko session" />
    </ChatProvider>
  )
}

it("offers Send now while the running turn has steered text it has not read, and sends it", async () => {
  const send = vi.fn(async () => {})
  const { rerender } = render(view({ available: true, sending: false, send }))
  fireEvent.click(await screen.findByRole('button', { name: /send queued messages now/i }, { timeout: 5000 }))
  expect(send).toHaveBeenCalledOnce()
  expect(screen.queryByText(/sending…/i)).toBeNull()

  rerender(view({ available: true, sending: true, pendingIds: new Set(['n1']), send }))
  expect(screen.getAllByText(/sending…/i).length).toBeGreaterThan(0)

  rerender(view({ available: false, sending: false, send }))
  expect(screen.queryByRole('button', { name: /send queued messages now/i })).toBeNull()
})
