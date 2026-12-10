/** The language a file's text is highlighted as in the editor, from its
 *  name. Kept apart from the editor itself so that the choice (and whether
 *  lines wrap at first) is known without loading it. */
export type CodeLanguage =
  | 'markdown' | 'json' | 'yaml' | 'python' | 'shell' | 'go'
  | 'javascript' | 'typescript' | 'html' | 'css' | 'sql' | 'toml' | 'ini' | 'text'

export const LANGUAGES: readonly CodeLanguage[] = [
  'markdown', 'json', 'yaml', 'python', 'shell', 'go', 'javascript', 'typescript', 'html', 'css', 'sql', 'toml', 'ini', 'text',
]

const BY_SUFFIX: Record<string, CodeLanguage> = {
  md: 'markdown', markdown: 'markdown', mdx: 'markdown',
  json: 'json', jsonc: 'json', json5: 'json', geojson: 'json', ipynb: 'json',
  yaml: 'yaml', yml: 'yaml',
  py: 'python', pyw: 'python', pyi: 'python',
  sh: 'shell', bash: 'shell', zsh: 'shell', ksh: 'shell',
  go: 'go',
  js: 'javascript', mjs: 'javascript', cjs: 'javascript', jsx: 'javascript',
  ts: 'typescript', mts: 'typescript', cts: 'typescript', tsx: 'typescript',
  html: 'html', htm: 'html', xhtml: 'html',
  css: 'css',
  sql: 'sql',
  toml: 'toml',
  ini: 'ini', cfg: 'ini', conf: 'ini', properties: 'ini', env: 'ini',
}

/** Shell start-up files, which have no suffix to go by. */
const SHELL_NAMES = new Set(['.bashrc', '.bash_profile', '.bash_login', '.bash_logout', '.profile', '.zshrc', '.zprofile', '.zshenv', '.kshrc'])

export function languageOf(path: string): CodeLanguage {
  const name = (path.split('/').pop() ?? '').toLowerCase()
  if (SHELL_NAMES.has(name)) return 'shell'
  if (name === '.env' || name.startsWith('.env.')) return 'ini'
  const dot = name.lastIndexOf('.')
  if (dot <= 0) return 'text'
  return BY_SUFFIX[name.slice(dot + 1)] ?? 'text'
}

/** Prose wraps at first; code keeps its lines. */
export const wrapsAtFirst = (lang: CodeLanguage) => lang === 'markdown' || lang === 'text'
