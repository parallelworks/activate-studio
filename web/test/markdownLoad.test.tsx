import { act, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Markdown, preloadMarkdown } from '@parallelworks/ui'

// The renderer's file is not to be had: the Studio dropped as the reply came,
// or was updated with this page open.
vi.mock('../node_modules/@parallelworks/ui/dist/components/MarkdownImpl.js', () => {
  throw new TypeError('Failed to fetch dynamically imported module: http://h/assets/MarkdownImpl-Q.js')
})

describe('a reply whose Markdown renderer cannot load', () => {
  it('shows as written, and the page and the message box stay', async () => {
    const off = vi.spyOn(console, 'error').mockImplementation(() => {})
    render(
      <div>
        <Markdown>{'Hello in **bold**'}</Markdown>
        <textarea aria-label="Message" defaultValue="words typed meanwhile" />
      </div>,
    )
    // Once the load has failed, not while it runs.
    await act(async () => { await expect(preloadMarkdown()).rejects.toThrow() })
    await act(async () => { await new Promise(r => setTimeout(r, 20)) })
    expect(screen.getByText('Hello in **bold**')).toBeTruthy()
    expect((screen.getByLabelText('Message') as HTMLTextAreaElement).value).toBe('words typed meanwhile')
    off.mockRestore()
  })
})
