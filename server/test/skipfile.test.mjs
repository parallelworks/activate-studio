// The skip file the Node indexer writes: the current defaults, an
// unchanged earlier Studio's list written again, and a list someone has
// changed left alone. server-go/internal/skipfile's Default must list the
// same names; its defaults_test.go fails if the two drift.
import test from 'node:test'
import assert from 'node:assert/strict'
import { DEFAULT_SKIP, EARLIER_SKIP, skipToWrite } from '../dist/skipfile.js'

test('a new skip file lists the defaults', () => {
  assert.equal(skipToWrite(null), DEFAULT_SKIP)
})

test('the defaults keep keys and tokens out', () => {
  for (const name of ['.ssh', '.gnupg', '.aws', '.kube', '.docker', '.azure']) {
    assert.ok(DEFAULT_SKIP.includes(name), `${name} is not left out`)
  }
})

for (const [i, earlier] of EARLIER_SKIP.entries()) {
  test(`an unchanged earlier list ${i} is written again`, () => {
    assert.equal(skipToWrite(earlier), DEFAULT_SKIP)
  })
}

test('a list someone changed is left alone', () => {
  assert.equal(skipToWrite([...EARLIER_SKIP[0], 'scratch']), null)
  assert.equal(skipToWrite(['.git', 'node_modules']), null)
})

test('a library follows the list for all libraries until someone changes its file', async () => {
  const fs = await import('node:fs')
  const os = await import('node:os')
  const path = await import('node:path')
  const { followSkip, mainSkipNames } = await import('../dist/skipfile.js')
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'skipfollow-'))
  const lib = path.join(dir, 'lib', 'skip-dirs.txt')
  let r = followSkip(lib, DEFAULT_SKIP)
  assert.deepEqual(r, { names: DEFAULT_SKIP, own: false }, 'a new file copies the list for all')
  const mine = DEFAULT_SKIP.filter(n => n !== '.ssh')
  assert.deepEqual(followSkip(lib, mine), { names: mine, own: false }, 'an unchanged copy follows a changed list')
  assert.equal(fs.readFileSync(lib, 'utf8'), mine.join('\n') + '\n', 'the file lists it now')
  fs.writeFileSync(lib, ['.npm'].join('\n') + '\n')
  assert.deepEqual(followSkip(lib, DEFAULT_SKIP), { names: ['.npm'], own: true }, 'a person\'s list is theirs')
  assert.equal(fs.readFileSync(lib, 'utf8'), '.npm\n', 'and is not overwritten')
  fs.rmSync(dir, { recursive: true, force: true })
})

test("the list for all is the main index's skip file, upgraded from an earlier default", async () => {
  const fs = await import('node:fs')
  const os = await import('node:os')
  const path = await import('node:path')
  const { mainSkipNames } = await import('../dist/skipfile.js')
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'skipall-'))
  assert.deepEqual(mainSkipNames(dir), DEFAULT_SKIP, 'no file: the defaults')
  fs.writeFileSync(path.join(dir, 'skip-dirs.txt'), EARLIER_SKIP[0].join('\n') + '\n')
  assert.deepEqual(mainSkipNames(dir), DEFAULT_SKIP, 'an unchanged earlier default: the defaults')
  fs.writeFileSync(path.join(dir, 'skip-dirs.txt'), '.git\nnode_modules\n')
  assert.deepEqual(mainSkipNames(dir), ['.git', 'node_modules'], "a person's list is read")
  fs.writeFileSync(path.join(dir, 'skip-dirs.txt'), '')
  assert.deepEqual(mainSkipNames(dir), [], 'no names left out is read as such')
  fs.rmSync(dir, { recursive: true, force: true })
})
