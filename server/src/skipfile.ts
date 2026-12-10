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
import fs from 'node:fs'
import path from 'node:path'

export const DEFAULT_SKIP: string[] = [
  '.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github',
  '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot',
  '.Trash', '.Trashes', '.Spotlight-V100', '.fseventsd', '.npm', '.cargo', '.local', '.config',
  '.svn', '.hg',
  '.ssh', '.gnupg', '.aws', '.kube', '.docker', '.azure', '.terraform.d',
  '.rustup', '.nvm', '.pyenv', '.conda', '.gradle', '.m2', '.gem', '.pnpm-store', '.yarn', '.bun', '.vagrant.d', '.minikube', '.ollama',
  '.next', '.nuxt', '.turbo', '.output', '.vercel', '.parcel-cache', '.tox', '.mypy_cache', '.ruff_cache', '.terraform', '.worktrees',
  '.idea', '.vscode', '.playwright-mcp', '.devstack', '.tanstack', '.vinxi',
  '.activate-studio',
]

export const EARLIER_SKIP: string[][] = [
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot', '.activate-studio'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot', '.Trash', '.Trashes', '.Spotlight-V100', '.fseventsd', '.npm', '.cargo', '.local', '.config'],
  ['.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build', '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints', '.claude', '.github', '.snapshot', '~snapshot', '.zfs', '.snapshots', '#snapshot', '.Trash', '.Trashes', '.Spotlight-V100', '.fseventsd', '.npm', '.cargo', '.local', '.config', '.svn', '.hg', '.ssh', '.gnupg', '.aws', '.kube', '.docker', '.azure', '.terraform.d', '.rustup', '.nvm', '.pyenv', '.conda', '.gradle', '.m2', '.gem', '.pnpm-store', '.yarn', '.bun', '.vagrant.d', '.minikube', '.ollama', '.next', '.nuxt', '.turbo', '.output', '.vercel', '.parcel-cache', '.tox', '.mypy_cache', '.ruff_cache', '.terraform', '.worktrees', '.idea', '.vscode', '.playwright-mcp', '.devstack', '.tanstack', '.vinxi'],
]

/** What a skip file is written with: the defaults for a new file (null),
 *  and for a file that still lists one of Earlier, in order, which no one
 *  has changed; null for a file someone has changed, which is theirs. */
export function skipToWrite(names: string[] | null): string[] | null {
  if (names === null) return DEFAULT_SKIP
  const unchanged = EARLIER_SKIP.some(e => e.length === names.length && e.every((n, i) => n === names[i]))
  return unchanged ? DEFAULT_SKIP : null
}


/** The list for all libraries: the main folder's skip-dirs.txt, written
 *  with the defaults where there is none, and with them too where it lists
 *  one of Earlier, as Go's skipfile.Dirs reads it. */
export function mainSkipNames(indexBase: string): string[] {
  const names = readNames(path.join(indexBase, 'skip-dirs.txt'))
  if (!names) return DEFAULT_SKIP
  if (EARLIER_SKIP.some(e => same(e, names))) return DEFAULT_SKIP
  return names
}

/** The names a library's skip file lists, which starts as a copy of the
 *  list for all (all) and follows it while no one has changed it, as Go's
 *  skipfile.Follow: what the Studio last wrote is kept in the seed beside
 *  the file, and a file that lists just what the seed does is written
 *  again with all's names when those change. A file someone has changed is
 *  theirs: own is true and it is left as it is. */
export function followSkip(file: string, all: string[]): { names: string[]; own: boolean } {
  const names = readNames(file)
  if (!names) {
    // A missing file is made; one that cannot be read is answered with
    // all's names and left as it is, as Go's Follow does.
    if (!fs.existsSync(file)) write(file, all)
    return { names: [...all], own: false }
  }
  const seed = readNames(seedOf(file))
  if (seed ? !same(seed, names) : !same(all, names) && !EARLIER_SKIP.some(e => same(e, names))) {
    return { names, own: true }
  }
  if (!same(all, names) || !seed) write(file, all)
  return { names: [...all], own: false }
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((n, i) => n === b[i])

const seedOf = (file: string) => path.join(path.dirname(file), '.' + path.basename(file) + '.seed')

/** A skip file's names, or null where it cannot be read. */
function readNames(file: string): string[] | null {
  try {
    return fs.readFileSync(file, 'utf8').split(/\r?\n/).map(s => s.trim()).filter(Boolean)
  } catch {
    return null
  }
}

/** Makes file list names, whole or not at all, and keeps what it wrote in
 *  the seed beside it (followSkip). */
function write(file: string, names: string[]): void {
  fs.mkdirSync(path.dirname(file), { recursive: true })
  const tmp = `${file}.${process.pid}.${Date.now()}.tmp`
  fs.writeFileSync(tmp, names.length ? names.join('\n') + '\n' : '')
  fs.renameSync(tmp, file)
  const seed = seedOf(file)
  fs.writeFileSync(seed, names.length ? names.join('\n') + '\n' : '')
}
