import { fireEvent, render, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { Markdown, preloadMarkdown } from '@parallelworks/ui'
import { CHAT_MARKDOWN } from '../src/chatMarkdown'
import { MathMarkdown } from '../src/components/MathMarkdown'
import { TaskMarkdown, type TaskAt } from '../src/components/TaskMarkdown'

// A reply as a model writes it: \( \), \[ \] and single dollars, beside
// prices, shell variables and code that keep their dollars and backslashes.
const REPLY = [
  String.raw`Inline \(a^2+b^2=c^2\) and $e^{i\pi}+1=0$ in one line.`,
  '',
  String.raw`\[`,
  String.raw`\begin{aligned} x &= 1 \\ y &= 2 \end{aligned}`,
  String.raw`\]`,
  '',
  '$$',
  String.raw`\sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}`,
  '$$',
  '',
  'Prices: $5 and $10, path $HOME/$USER, command $(date).',
  '',
  String.raw`Broken: \(\frac{1}{\) stays as written.`,
  '',
  'Code: `\\(x\\)` and `$y$`.',
  '',
  '```python',
  'print("\\(x\\) costs $5", r"$y$")',
  '```',
].join('\n')

const FORMULAS = [
  'a^2+b^2=c^2',
  String.raw`e^{i\pi}+1=0`,
  String.raw`\begin{aligned} x &= 1 \\ y &= 2 \end{aligned}`,
  String.raw`\sum_{n=1}^{\infty} \frac{1}{n^2} = \frac{\pi^2}{6}`,
]

const formulas = (root: HTMLElement) =>
  [...root.querySelectorAll('.katex-mathml annotation')].map(a => a.textContent)

function expectReply(root: HTMLElement) {
  expect(formulas(root)).toEqual(FORMULAS)
  expect(root.querySelectorAll('.katex-display')).toHaveLength(2)
  expect(root.textContent).toContain('Prices: $5 and $10, path $HOME/$USER, command $(date).')
  // A formula KaTeX cannot read shows as its source.
  expect(root.querySelector('.katex-error')?.textContent).toBe(String.raw`\frac{1}{`)
  const code = [...root.querySelectorAll('code')].map(c => c.textContent)
  expect(code).toEqual(expect.arrayContaining(['\\(x\\)', '$y$']))
  expect(root.textContent).toContain('print("\\(x\\) costs $5", r"$y$")')
}

describe('math in chat replies', () => {
  // @parallelworks/ui's Markdown reads them through the Studio's patch on
  // it (pnpm-workspace.yaml) until a release has the change. This fails if
  // an update drops that part of the patch.
  it('typesets the delimiters models write, finished and streaming', async () => {
    await preloadMarkdown()
    for (const isStreaming of [false, true]) {
      const { container, unmount } = render(<Markdown components={CHAT_MARKDOWN} isStreaming={isStreaming}>{REPLY}</Markdown>)
      await waitFor(() => expect(formulas(container)).toHaveLength(FORMULAS.length))
      expectReply(container)
      unmount()
    }
  })

  it('typesets a formula once its closing delimiter arrives', async () => {
    await preloadMarkdown()
    const { container, rerender } = render(<Markdown isStreaming>{String.raw`The area is \(\pi r`}</Markdown>)
    await waitFor(() => expect(container.textContent).toContain('The area is'))
    expect(container.querySelector('.katex')).toBeNull()
    rerender(<Markdown isStreaming>{String.raw`The area is \(\pi r^2\) for a circle.`}</Markdown>)
    await waitFor(() => expect(formulas(container)).toEqual([String.raw`\pi r^2`]))
  })
})

describe('math in a saved chat in the Library', () => {
  it('typesets as the chat does', async () => {
    const { container } = render(<MathMarkdown>{REPLY}</MathMarkdown>)
    await waitFor(() => expect(formulas(container)).toHaveLength(FORMULAS.length), { timeout: 10_000 })
    expectReply(container)
  })

  it('leaves Markdown with no math as it was', async () => {
    const { container } = render(<MathMarkdown>{'A plan for **today**, at a cost of nothing.'}</MathMarkdown>)
    await waitFor(() => expect(container.textContent).toBe('A plan for today, at a cost of nothing.'))
    expect(container.querySelector('.katex')).toBeNull()
  })
})

describe('math in a Markdown file with tasks', () => {
  it('typesets and ticks the line the box is on', async () => {
    const text = [
      String.raw`Inline \(a^2\) and \[x=1\] here.`,
      String.raw`\[`,
      String.raw`y = 2`,
      String.raw`\]`,
      '',
      '- [ ] check $z$',
    ].join('\n')
    const ticked: TaskAt[] = []
    const { container } = render(<TaskMarkdown text={text} busy={false} onTick={async at => { ticked.push(at); return true }} />)
    await waitFor(() => expect(formulas(container)).toEqual(['a^2', 'x=1', 'y = 2', 'z']), { timeout: 10_000 })
    expect(container.querySelectorAll('.katex-display')).toHaveLength(1)
    fireEvent.click(container.querySelector('input[type=checkbox]')!)
    await waitFor(() => expect(ticked).toEqual([{ line: 6, column: 1 }]))
  })
})
