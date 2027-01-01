import { describe, expect, it } from 'vitest'
import { languageOf, wrapsAtFirst } from '../src/codeLanguage'

// The editor's highlighting, and whether lines wrap at first, by file name.
describe('languageOf', () => {
  it.each([
    ['notes.md', 'markdown'], ['docs/README.MD', 'markdown'], ['a.json', 'json'], ['nb.ipynb', 'json'],
    ['ci.yml', 'yaml'], ['workflow.yaml', 'yaml'], ['run.py', 'python'], ['go.sh', 'shell'], ['home/.bashrc', 'shell'],
    ['main.go', 'go'], ['app.mjs', 'javascript'], ['App.tsx', 'typescript'], ['index.html', 'html'], ['site.css', 'css'],
    ['q.sql', 'sql'], ['pyproject.toml', 'toml'], ['setup.cfg', 'ini'], ['app.ini', 'ini'], ['.env', 'ini'], ['.env.local', 'ini'],
    ['notes.txt', 'text'], ['Makefile', 'text'], ['.gitignore', 'text'], ['data.csv', 'text'],
  ])('%s is %s', (path, lang) => expect(languageOf(path)).toBe(lang))

  it('wraps Markdown and plain text, not code', () => {
    expect(wrapsAtFirst('markdown')).toBe(true)
    expect(wrapsAtFirst('text')).toBe(true)
    expect(wrapsAtFirst('python')).toBe(false)
    expect(wrapsAtFirst('json')).toBe(false)
  })
})
