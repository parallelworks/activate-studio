import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ChatProvider, type ChatAdapter, PermissionPicker } from '@parallelworks/ui/ai'
import { PIKO_PERMISSION_WORDS } from '../src/pwcode/permissionWords'

const adapter = {
  conversations: { list: async () => [], get: async () => null, create: async () => ({ id: 'c1' }), rename: async () => {}, remove: async () => {} },
  models: { list: async () => ({ models: [], unreachableSessions: [], providerIssues: [] }) },
} as unknown as ChatAdapter

describe('the permission picker in a piko chat', () => {
  it('says to type /plan where Plan is greyed out, since /plan goes through piko\'s plan route', async () => {
    render(
      <ChatProvider adapter={adapter} currentUser={{ username: 'alex' }} navigation={{ toConversation: () => {}, toNewChat: () => {} } as never} config={{ strings: { permissions: PIKO_PERMISSION_WORDS } }}>
        <PermissionPicker mode="auto" ceiling="auto" accepted={['read-only', 'accept-edits', 'auto']} onPick={() => {}} />
      </ChatProvider>,
    )
    fireEvent.click(await screen.findByText('Rarely asks'))
    expect(await screen.findByText('Type /plan in the message box to plan.')).toBeInTheDocument()
    expect(screen.queryByText(/does not accept plan mode/)).toBeNull()
  })
})
