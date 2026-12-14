import { describe, expect, it } from 'vitest'
import { normalizeMath } from '../src/mathDelimiters'

describe('math delimiters', () => {
  it('reads \\( \\) as inline math', () => {
    expect(normalizeMath(String.raw`Solve \(ax^2+bx+c=0\) for \(x\).`)).toBe(
      'Solve $$ax^2+bx+c=0$$ for $$x$$.',
    )
  })

  it('reads \\[ \\] as a display block on lines of its own', () => {
    expect(normalizeMath('Thus:\n\n\\[ e^{i\\pi}+1=0 \\]')).toBe('Thus:\n\n$$\ne^{i\\pi}+1=0\n$$')
    expect(normalizeMath('\\[\nx = 1\n\\]')).toBe('$$\nx = 1\n$$')
  })

  it('keeps the \\\\ row breaks of a multiline display', () => {
    const src = String.raw`\[
\begin{aligned}
a &= b \\
c &= d
\end{aligned}
\]`
    expect(normalizeMath(src)).toBe(String.raw`$$
\begin{aligned}
a &= b \\
c &= d
\end{aligned}
$$`)
  })

  it('splits a display out of the middle of a sentence', () => {
    expect(normalizeMath(String.raw`We get \[x=1\] in the end.`)).toBe(
      'We get\n$$\nx=1\n$$\nin the end.',
    )
  })

  it('puts punctuation after a display inside it', () => {
    expect(normalizeMath(String.raw`\[x=1\].`)).toBe('$$\nx=1.\n$$')
  })

  it('keeps a display inside its list item and blockquote', () => {
    expect(normalizeMath('1. Square it:\n   \\[\n   y = x^2\n   \\]\n2. Next')).toBe(
      '1. Square it:\n   $$\n   y = x^2\n   $$\n2. Next',
    )
    expect(normalizeMath('- \\[y\\]')).toBe('- $$\n  y\n  $$')
    expect(normalizeMath('> \\[\n> y\n> \\]')).toBe('> $$\n> y\n> $$')
  })

  it('keeps a display in a table row or heading on its line', () => {
    expect(normalizeMath('| a | \\[x^2\\] |')).toBe('| a | $$x^2$$ |')
    expect(normalizeMath('## Area \\[\\pi r^2\\]')).toBe('## Area $$\\pi r^2$$')
  })

  it('reads math-shaped single dollars as inline math', () => {
    expect(normalizeMath('Here $e^{i\\pi}+1=0$ holds, and $x$, $y$.')).toBe(
      'Here $$e^{i\\pi}+1=0$$ holds, and $$x$$, $$y$$.',
    )
    expect(normalizeMath('$2x+1$')).toBe('$$2x+1$$')
  })

  it('leaves dollar amounts and shell variables as written', () => {
    for (const text of [
      'A coffee costs $5 and a sandwich $10.',
      'Between $5-$10, or $1,000/$2,000 a year.',
      'Prices $5 (or $6).',
      'Set $HOME and $PATH, or $HOME/$USER and $PATH:$HOME.',
      'Run $(date) and ${HOME}/$USER.',
      'US$5 and 5$ and $ 5 $.',
      'It costs $5.',
      'The $n$th term.',
    ])
      expect(normalizeMath(text)).toBe(text)
  })

  it('leaves code spans and fenced code as written', () => {
    for (const text of [
      'Code `\\(x\\)` and `$y$` and ``a ` \\[b\\] ``.',
      '```python\nprint("\\(x\\) costs $5", r"$y$")\n```',
      '~~~\n$a$ \\[b\\]\n~~~',
      '- item\n  ```sh\n  echo $HOME $(date) \\(x\\)\n  ```',
      '> ```\n> \\(x\\)\n> ```',
    ])
      expect(normalizeMath(text)).toBe(text)
    expect(normalizeMath('```\n\\(x\\)\n```\nthen \\(y\\)')).toBe('```\n\\(x\\)\n```\nthen $$y$$')
  })

  it('leaves code still arriving as written', () => {
    expect(normalizeMath('```bash\necho $HOME \\(x\\)\n')).toBe('```bash\necho $HOME \\(x\\)\n')
  })

  it('leaves double-dollar math as written', () => {
    for (const text of ['Inline $$a^2$$ too.', '$$\n\\sum_n \\frac{1}{n^2}\n$$', '$$\nx\n']) {
      expect(normalizeMath(text)).toBe(text)
    }
  })

  it('leaves escaped characters and lone delimiters as written', () => {
    for (const text of [
      'An escaped \\$5 and \\\\(not math\\\\).',
      'A lone \\( here.',
      'A link [a](b) and \\[1\\]\n\nlater \\].',
      'Empty \\(\\) and \\[ \\].',
    ])
      expect(normalizeMath(text)).toBe(text)
  })

  it('makes room for dollars inside a formula', () => {
    expect(normalizeMath('\\(\\text{costs } \\$5\\)')).toBe('$$\\text{costs } \\$5$$')
    expect(normalizeMath('\\(a$$b\\)')).toBe('$$$a$$b$$$')
    expect(normalizeMath('\\($x\\)')).toBe('$$ $x $$')
  })

  it('joins an inline formula that spans lines onto one', () => {
    expect(normalizeMath('\\(a +\n  b\\) and')).toBe('$$a + b$$ and')
  })

  it('does not read math across a blank line', () => {
    expect(normalizeMath('\\(a\n\nb\\)')).toBe('\\(a\n\nb\\)')
    expect(normalizeMath('$a\n\nb$')).toBe('$a\n\nb$')
  })

  it('shows a display block that is still arriving as one', () => {
    expect(normalizeMath('So:\n\\[\n\\int_0^1 x')).toBe('So:\n$$\n\\int_0^1 x')
    expect(normalizeMath('So:\n\\[')).toBe('So:\n$$')
    // Not while it is still a sentence, or once more text follows.
    expect(normalizeMath('So \\[ x')).toBe('So \\[ x')
    expect(normalizeMath('\\[ x\n\nMore.')).toBe('\\[ x\n\nMore.')
  })

  it('passes a formula KaTeX cannot read to the renderer', () => {
    expect(normalizeMath('Broken: \\(\\frac{1}{\\) stays.')).toBe('Broken: $$\\frac{1}{$$ stays.')
  })

  it('keeps text with no math as it is', () => {
    const text = 'Plain text with (parens) and [brackets].'
    expect(normalizeMath(text)).toBe(text)
    expect(normalizeMath('')).toBe('')
  })

  it('keeps Windows line endings', () => {
    expect(normalizeMath('\\[\r\nx\r\n\\]\r\nand \\(y\\)').replace(/\r/g, '')).toBe(
      '$$\nx\n$$\nand $$y$$',
    )
  })

  describe('keeping lines', () => {
    const keep = (text: string) => normalizeMath(text, { keepLines: true })
    const lines = (text: string) => text.split('\n').length

    it('rewrites a display block with lines of its own in place', () => {
      expect(keep('- [ ] a\n\\[\nx = 1\n\\]\n- [ ] b')).toBe('- [ ] a\n$$\nx = 1\n$$\n- [ ] b')
      expect(keep('1. a\n   \\[\n   y\n   \\]')).toBe('1. a\n   $$\n   y\n   $$')
    })

    it('sets a display block on one line inline', () => {
      expect(keep('\\[x^2\\]\n- [x] done')).toBe('$$x^2$$\n- [x] done')
      expect(keep('So \\[x=1\\] here.')).toBe('So $$x=1$$ here.')
    })

    it('leaves a display block it cannot rewrite in place as written', () => {
      for (const text of [
        '\\[ x = 1\ny = 2 \\]',
        '\\[\nx\n\\].',
        'So \\[\nx=1\n\\] here.',
        '\\[\nx',
      ]) {
        expect(keep(text)).toBe(text)
      }
    })

    it('keeps an inline formula on its lines, unless it opens one', () => {
      expect(keep('Then \\(a +\nb\\) and $c +\nd$.')).toBe('Then $$a +\nb$$ and $$c +\nd$$.')
      expect(keep('\\(a +\nb\\) and')).toBe('\\(a +\nb\\) and')
    })

    it('keeps the line count of a model reply', () => {
      const reply = [
        'Inline \\(a\\), $b$, and \\[c^2\\].',
        '\\[',
        '\\begin{aligned} x &= 1 \\\\ y &= 2 \\end{aligned}',
        '\\]',
        '- [ ] check \\(z\\)',
        'Broken \\[ open',
      ].join('\n')
      expect(lines(keep(reply))).toBe(lines(reply))
      expect(keep(reply)).toContain('$$\n\\begin{aligned}')
    })
  })
})
