import { describe, expect, it } from 'vitest'
import { menuDivider, type MenuEntry } from '@parallelworks/ui'
import { chatMarkdown } from '../src/chatDownload'
import { readerItems, withOwnDownload } from '../src/components/ChatList'

// A chat as the page reads it: a piko chat's record keeps the message in
// place after its Retry, and one put away with Dismiss.
const chat = {
  title: 'Retry',
  messages: [
    { id: 'u0', role: 'user', content: 'first' },
    { id: 'a0', role: 'assistant', content: 'the first reply', parentId: 'u0' },
    { id: 'u1', role: 'user', content: 'alpha one', parentId: 'a0', unsent: true, sentAgainAs: 'u9', notSent: true },
    { id: 'n1', role: 'assistant', content: 'piko did not finish this', parentId: 'u1' },
    { id: 'u2', role: 'user', content: 'bravo two', parentId: 'u1', unsent: true, error: 'This message was not sent. Retry sends it again at the end of the chat.' },
    { id: 'u3', role: 'user', content: 'charlie put away', parentId: 'u2', unsent: true, dismissed: true },
    { id: 'u4', role: 'user', content: 'delta, its copy gone', parentId: 'u3', unsent: true, sentAgainAs: 'gone' },
    { id: 'u9', role: 'user', content: 'alpha one', parentId: 'a0', attachments: [{ filename: 'plan.pdf' }] },
    { id: 'a9', role: 'assistant', content: 'Alpha answered.', parentId: 'u9' },
    { id: 'u10', role: 'user', content: 'echo', parentId: 'a9' },
    { id: 'a10', role: 'assistant', content: '', parentId: 'u10', error: 'The model refused.' },
  ],
}

describe('a chat downloaded holds what was said', () => {
  it('leaves out a message sent again and one put away, marks one not sent, and keeps the rest as the ui writes it', () => {
    expect(chatMarkdown(chat)).toBe([
      '# Retry', '',
      '## User', '', 'first', '',
      '## Assistant', '', 'the first reply', '',
      '## User (not sent)', '', 'bravo two', '',
      '## User (not sent)', '', 'delta, its copy gone', '',
      '## User', '', 'alpha one', '> Attached: plan.pdf', '',
      '## Assistant', '', 'Alpha answered.', '',
      '## User', '', 'echo', '',
      '## Assistant', '', '> Error: The model refused.', '',
    ].join('\n'))
  })

  it('writes the chat\'s start as the ui does', () => {
    expect(chatMarkdown({ title: '', createdAt: '2026-12-25T11:00:00Z', messages: [] })).toMatch(/^# Conversation\n\n> Started .+\n$/)
  })
})

describe("a chat's menu", () => {
  it('downloads with the Studio\'s own, for its owner and for a reader, and leaves the rest as they are', () => {
    const rename = () => {}
    const theirs = () => {}
    const own = () => {}
    const items = [{ label: 'Rename', onClick: rename }, { label: 'Download', onClick: theirs }, menuDivider, { label: 'Delete', onClick() {}, destructive: true }] as MenuEntry[]
    const mine = withOwnDownload(items, own)
    expect(mine).toHaveLength(4)
    expect((mine[0] as { onClick: unknown }).onClick).toBe(rename)
    expect((mine[1] as { onClick: unknown }).onClick).toBe(own)
    expect(mine[2]).toBe(menuDivider)
    const reader = readerItems({ isOwner: false }, mine)
    expect(reader.map(i => (i as { label?: string }).label)).toEqual(['Download'])
    expect((reader[0] as { onClick: unknown }).onClick).toBe(own)
  })
})
