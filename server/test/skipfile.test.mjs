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
