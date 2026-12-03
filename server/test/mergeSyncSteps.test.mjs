// A sync makes one job of a subtree whose steps cost more one by one than a
// job over all of it, and leaves a lone change on its own; the same cases as
// TestMergeSyncSteps in server-go, with the same answers.
import test from 'node:test'
import assert from 'node:assert/strict'

const { mergeSyncSteps } = await import('../dist/dirScan.js')

// top/g0..g3, each with f0..f9 of 3 files, and top/g1/new; big/ holds 10,000 files.
const tree = () => {
  const files = new Map([['', 2], ['big', 10_000], ['top', 0]])
  for (let g = 0; g < 4; g++) {
    files.set(`top/g${g}`, 0)
    for (let f = 0; f < 10; f++) files.set(`top/g${g}/f${f}`, 3)
    if (g === 1) files.set('top/g1/new', 1)
  }
  return files
}
const alone = rels => rels.map(rel => ({ rel, alone: true }))
const leaves = (...gs) => gs.flatMap(g => Array.from({ length: 10 }, (_, f) => `top/g${g}/f${f}`))
const own = rel => ({ rel, alone: true, covers: [rel] })

test('a subtree mostly changed is one job; a lone change stays on its own', () => {
  const all = ['top', 'top/g0', ...leaves(0)]
  for (const g of [1, 2, 3]) all.push(`top/g${g}`, ...leaves(g))
  assert.deepEqual(mergeSyncSteps(alone(all), tree(), []), [{ rel: 'top', alone: false, covers: all }])

  assert.deepEqual(mergeSyncSteps(alone(leaves(2)), tree(), []), [{ rel: 'top/g2', alone: false, covers: leaves(2) }])

  assert.deepEqual(mergeSyncSteps([{ rel: 'top/g1', alone: true }, { rel: 'top/g1/new', alone: false }], tree(), []), [
    own('top/g1'),
    { rel: 'top/g1/new', alone: false, covers: ['top/g1/new'] },
  ])

  assert.deepEqual(mergeSyncSteps(alone(['big', ...leaves(0)]), tree(), []), [own('big'), { rel: 'top/g0', alone: false, covers: leaves(0) }])

  assert.deepEqual(mergeSyncSteps(alone([...leaves(0), ...leaves(1)]), tree(), ['top/g1/f4/secret']), [
    { rel: 'top/g0', alone: false, covers: leaves(0) },
    ...leaves(1).map(own),
  ])

  assert.deepEqual(mergeSyncSteps(alone(['top/g3/f1']), tree(), []), [own('top/g3/f1')])
})
