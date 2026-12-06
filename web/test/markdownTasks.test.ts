import { describe, expect, it } from 'vitest'
import { toggleTask } from '../src/markdownTasks'

describe('a task list box ticked in the Markdown source', () => {
  const md = '# Plan\n\n- [ ] one\n- [x] two\n  - [ ] nested\n\n> - [ ] quoted\n\n1. [ ] numbered\n* [X] star\n'

  it('changes that item\'s box and nothing else', () => {
    expect(toggleTask(md, 3, 1, true)).toBe(md.replace('- [ ] one', '- [x] one'))
    expect(toggleTask(md, 4, 1, false)).toBe(md.replace('- [x] two', '- [ ] two'))
    expect(toggleTask(md, 5, 3, true)).toBe(md.replace('  - [ ] nested', '  - [x] nested'))
    expect(toggleTask(md, 7, 3, true)).toBe(md.replace('> - [ ] quoted', '> - [x] quoted'))
    expect(toggleTask(md, 9, 1, true)).toBe(md.replace('1. [ ] numbered', '1. [x] numbered'))
    expect(toggleTask(md, 10, 1, false)).toBe(md.replace('* [X] star', '* [ ] star'))
  })

  it('keeps CRLF line endings and a byte order mark', () => {
    const dos = '﻿- [ ] a\r\n- [ ] b\r\n'
    expect(toggleTask(dos, 1, 1, true)).toBe('﻿- [x] a\r\n- [ ] b\r\n')
    expect(toggleTask(dos, 2, 1, true)).toBe('﻿- [ ] a\r\n- [x] b\r\n')
  })

  it('finds the box where the column is off (a tab before it)', () => {
    expect(toggleTask('-\t[ ] tabbed\n\t- [ ] in\n', 2, 5, true)).toBe('-\t[ ] tabbed\n\t- [x] in\n')
  })

  it('changes nothing where the line is not as it was shown', () => {
    expect(toggleTask(md, 1, 1, true)).toBeNull()
    expect(toggleTask(md, 4, 1, true)).toBeNull()
    expect(toggleTask(md, 99, 1, true)).toBeNull()
  })
})
