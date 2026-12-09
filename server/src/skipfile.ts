/**
 * The folders a new index's skip-dirs.txt lists, and the lists earlier
 * Studios wrote there.
 *
 * The Go server keeps the same lists (server-go/internal/skipfile): a new
 * file gets Default, and a file that still lists one of Earlier, in order,
 * was never changed by anyone and is written again with Default. A home
 * folder's index must never hold the folders that keep keys and tokens, so
 * the two servers must not drift; defaults_test.go fails if they do.
 */
export const DEFAULT_SKIP: string[] = [
  '.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github',
  '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot',
  '.Trash', '.Trashes', '.Spotlight-V100', '.fseventsd', '.npm', '.cargo', '.local', '.config',
  '.svn', '.hg',
  '.ssh', '.gnupg', '.aws', '.kube', '.docker', '.azure', '.terraform.d',
  '.rustup', '.nvm', '.pyenv', '.conda', '.gradle', '.m2', '.gem', '.pnpm-store', '.yarn', '.bun', '.vagrant.d', '.minikube', '.ollama',
  '.next', '.nuxt', '.turbo', '.output', '.vercel', '.parcel-cache', '.tox', '.mypy_cache', '.ruff_cache', '.terraform', '.worktrees',
  '.idea', '.vscode', '.playwright-mcp', '.devstack', '.tanstack', '.vinxi',
]

export const EARLIER_SKIP: string[][] = [
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot', '.Trash', '.Trashes', '.Spotlight-V100', '.fseventsd', '.npm', '.cargo', '.local', '.config'],
]

/** What a skip file is written with: the defaults for a new file (null),
 *  and for a file that still lists one of Earlier, in order, which no one
 *  has changed; null for a file someone has changed, which is theirs. */
export function skipToWrite(names: string[] | null): string[] | null {
  if (names === null) return DEFAULT_SKIP
  const unchanged = EARLIER_SKIP.some(e => e.length === names.length && e.every((n, i) => n === names[i]))
  return unchanged ? DEFAULT_SKIP : null
}

