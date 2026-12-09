// The words pass follows the list of what is left out, as the build and
// the scan do: a folder a person takes off the list is indexed by the
// build, and its text must be readable too, not only its name. No GUFI
// needed: enrich.py walks an index tree and writes each directory's words.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { execFileSync } from 'node:child_process'
import { DEFAULT_SKIP } from '../dist/skipfile.js'

const ROOT = path.resolve(import.meta.dirname, '..', '..')
const PY = process.env.PYTHON_BIN || 'python3'
const skip = !(() => {
  try { execFileSync(PY, ['-c', 'import sqlite3, sys; sys.exit(0 if sys.version_info >= (3, 10) else 1)'], { stdio: 'ignore' }); return true } catch { return false }
})() && 'python3 3.10 or newer not installed'

test('the words pass reads a folder the person took off the list', { skip }, () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'enrich-'))
  const kb = path.join(dir, 'kb')
  const ix = path.join(dir, 'ix')
  const cache = path.join(dir, 'cache')
  fs.mkdirSync(path.join(kb, '.git'), { recursive: true })
  fs.writeFileSync(path.join(kb, '.git', 'note.md'), '# The marker word is zorblaxian.\n')
  fs.writeFileSync(path.join(kb, 'visible.md'), '# visible\n')
  fs.mkdirSync(path.join(ix, '.git'), { recursive: true })
  for (const d of ['.', '.git']) fs.writeFileSync(path.join(ix, d, 'db.db'), '')
  const list = path.join(dir, 'skip-dirs.txt')
  const run = () => execFileSync(PY, [path.join(ROOT, 'indexer', 'enrich.py'), '--kb-root', kb, '--index', ix,
    '--extract-cache', cache, '--jobs', '1', '--skip-file', list], { stdio: 'pipe' })
  const found = rel => execFileSync(PY, ['-c',
    'import sqlite3,sys; db=sqlite3.connect(sys.argv[1]); print(db.execute("select count(*) from words where words match \'zorblaxian\'").fetchone()[0])',
    path.join(ix, rel, 'db.db')]).toString().trim()
  fs.writeFileSync(list, DEFAULT_SKIP.join('\n') + '\n')
  run()
  assert.equal(found('.git'), '0', 'a name on the list is passed over')
  fs.writeFileSync(list, DEFAULT_SKIP.filter(n => n !== '.git').join('\n') + '\n')
  run()
  assert.equal(found('.git'), '1', 'a name taken off the list is read for text, as the build indexed it')
})
