import { act, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { createStudioAdapter } from '../src/adapter'
import { PWCodeUnsentDetail } from '../src/pwcode/unsent'

afterEach(() => { vi.unstubAllGlobals() })

const ask = (event: string, data: object) => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`, { status: 200 })))
  return createStudioAdapter().streamCompletion({ model: 'm', messages: [{ role: 'user', content: 'hi' }], conversationId: 'c1' } as never, { onContent: () => {} } as never)
}

it('folds what ssh said of a message that was not sent, until the next one', async () => {
  const said = 'cluster-a is not accepting connections now, so your message was not sent. Try again in a minute.'
  render(<PWCodeUnsentDetail conversationId="c1" />)
  await act(async () => { await expect(ask('error', { message: said, kind: 'pwcode', detail: 'ssh: handshake failed: EOF' })).rejects.toThrow(said) })
  const note = screen.getByTestId('pwcode-unsent-detail')
  expect(note).toHaveTextContent('ssh: handshake failed: EOF')
  expect(note).not.toHaveAttribute('open')
  // In a notice over the thread: alone in the chat's area it takes all of it.
  expect(note.closest('.cred-banner')).not.toBeNull()
  await act(async () => { await ask('done', { finishReason: 'stop' }) })
  expect(screen.queryByTestId('pwcode-unsent-detail')).toBeNull()
})
