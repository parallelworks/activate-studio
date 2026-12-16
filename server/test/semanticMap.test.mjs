// The semantic map: indexer/semantic_map.py over a small index whose
// folders hold vectors the way sqlite-vec stores them (a passage's chunk and
// offset, the float32 chunks, a validity bit per slot), and the routes,
// which only read what it wrote, so a page load never makes a map.
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'semmap-'))
process.env.KB_ROOT = path.join(tmp, 'kb')
process.env.INDEX_BASE = path.join(tmp, 'ix')
fs.mkdirSync(process.env.KB_ROOT, { recursive: true })
const INDEX = path.join(process.env.INDEX_BASE, 'gufi', 'kb')
const python = process.env.PYTHON_BIN || 'python3'
const hasNumpy = (() => {
  try { execFileSync(python, ['-c', `import sys; sys.path.insert(0, ${JSON.stringify(path.join(root, 'indexer', '.deps'))}); import numpy`], { stdio: 'ignore', timeout: 30_000 }); return true } catch { return false }
})()
// Through the Go front (test/front.mjs) the Go server owns the maps: it makes
// them in process, and its semantic-map subcommand stands in for the script,
// so these tests need neither Python nor numpy there. Its builds are counted
// in STUDIO_TEST_MAP_BUILDS, a line each.
const goFront = process.env.STUDIO_TEST_FRONT
const canMap = hasNumpy || !!goFront || !!process.env.STUDIO_SEMANTIC_MAP_BIN
const noMap = !canMap && 'numpy is not installed'
const buildLog = path.join(tmp, 'builds.log')
if (goFront) process.env.STUDIO_TEST_MAP_BUILDS = buildLog
const goBuilds = () => { try { return fs.readFileSync(buildLog, 'utf8').split('\n').filter(Boolean).length } catch { return 0 } }
const sleep = ms => new Promise(r => setTimeout(r, ms))

// Folders each about one topic: its files' vectors point one way, with
// noise. One passage sits in a slot marked invalid, as a deleted row is,
// and must not count.
// The fixtures are written with Node's own SQLite, so no Python is needed.
const { DatabaseSync } = await import('node:sqlite')
const D = 384
// Python's random, seeded as random.seed(n) is (MT19937 and its gauss and
// choice), so the fixtures are the ones the Python script's tests used.
const noise = seed => {
  const mt = new Uint32Array(624)
  let mti = 625
  const init = s => { mt[0] = s >>> 0; for (mti = 1; mti < 624; mti++) mt[mti] = (Math.imul(1812433253, mt[mti - 1] ^ (mt[mti - 1] >>> 30)) + mti) >>> 0 }
  init(19650218)
  let i = 1
  for (let k = 624, j = 0; k; k--) {
    mt[i] = ((mt[i] ^ Math.imul(mt[i - 1] ^ (mt[i - 1] >>> 30), 1664525)) + seed + j) >>> 0
    i++; j = 0
    if (i >= 624) { mt[0] = mt[623]; i = 1 }
  }
  for (let k = 623; k; k--) {
    mt[i] = ((mt[i] ^ Math.imul(mt[i - 1] ^ (mt[i - 1] >>> 30), 1566083941)) - i) >>> 0
    i++
    if (i >= 624) { mt[0] = mt[623]; i = 1 }
  }
  mt[0] = 0x80000000
  const next = () => {
    if (mti >= 624) {
      for (let k = 0; k < 624; k++) {
        const y = (mt[k] & 0x80000000) | (mt[(k + 1) % 624] & 0x7fffffff)
        mt[k] = mt[(k + 397) % 624] ^ (y >>> 1) ^ (y & 1 ? 0x9908b0df : 0)
      }
      mti = 0
    }
    let y = mt[mti++]
    y ^= y >>> 11
    y ^= (y << 7) & 0x9d2c5680
    y ^= (y << 15) & 0xefc60000
    return (y ^ (y >>> 18)) >>> 0
  }
  const rand = () => ((next() >>> 5) * 67108864 + (next() >>> 6)) / 9007199254740992
  let spare = null
  const gauss = sd => {
    let z = spare
    spare = null
    if (z === null) {
      const x2pi = rand() * 2 * Math.PI
      const g2rad = Math.sqrt(-2 * Math.log(1 - rand()))
      z = Math.cos(x2pi) * g2rad
      spare = Math.sin(x2pi) * g2rad
    }
    return z * sd
  }
  const choice = a => {
    const k = a.length.toString(2).length
    let r
    do r = next() >>> (32 - k); while (r >= a.length)
    return a[r]
  }
  return { rand, gauss, choice }
}
const along = (rng, axis) => { const v = Array.from({ length: D }, () => rng.gauss(0.05)); v[axis] += 1; return v }
// A folder's db.db with vectors the way sqlite-vec stores them: rows are
// { fname, seq, text, v, valid }, all in one chunk of 1024 slots.
const vecDb = (dir, rows, { model, entries } = {}) => {
  fs.mkdirSync(dir, { recursive: true })
  const c = new DatabaseSync(path.join(dir, 'db.db'))
  if (entries) c.exec('CREATE TABLE entries (name TEXT)')
  c.exec(`CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);
    CREATE TABLE gvec_rowids (rowid INTEGER PRIMARY KEY AUTOINCREMENT, id, chunk_id INTEGER, chunk_offset INTEGER);
    CREATE TABLE gvec_chunks (chunk_id INTEGER PRIMARY KEY AUTOINCREMENT, size INTEGER NOT NULL, validity BLOB NOT NULL, rowids BLOB NOT NULL);
    CREATE TABLE gvec_vector_chunks00 (rowid PRIMARY KEY, vectors BLOB NOT NULL);`)
  if (model) { c.exec('CREATE TABLE gvecmodel (model TEXT)'); c.prepare('INSERT INTO gvecmodel VALUES (?)').run(model) }
  const valid = Buffer.alloc(128)
  const blob = Buffer.alloc(4 * D * 1024)
  const chunk = c.prepare('INSERT INTO gchunks VALUES (?, ?, ?, ?, ?, ?)')
  const rowid = c.prepare('INSERT INTO gvec_rowids (rowid, chunk_id, chunk_offset) VALUES (?, 1, ?)')
  rows.forEach((r, i) => {
    const cid = i + 1
    chunk.run(cid, '1', r.fname, r.seq, r.text, r.h ?? `w800.680:h${cid}`)
    rowid.run(cid, i)
    r.v.forEach((x, k) => blob.writeFloatLE(x, (i * D + k) * 4))
    if (r.valid !== false) valid[i >> 3] |= 1 << (i & 7)
  })
  c.prepare('INSERT INTO gvec_chunks VALUES (1, 1024, ?, ?)').run(valid, Buffer.alloc(0))
  c.prepare('INSERT INTO gvec_vector_chunks00 VALUES (1, ?)').run(blob)
  c.close()
}

// Folders each about one topic: its files' vectors point one way, with
// noise. One passage sits in a slot marked invalid, as a deleted row is,
// and must not count.
const writeIndex = (root, topics, files) => {
  const rng = noise(1)
  fs.mkdirSync(root, { recursive: true })
  const top = new DatabaseSync(path.join(root, 'db.db'))
  top.exec('CREATE TABLE entries (name TEXT)')
  top.close()
  for (const [folder, axis] of Object.entries(topics)) {
    const rows = []
    for (let f = 0; f < files; f++) for (let seq = 0; seq < 2; seq++) rows.push({ fname: `${folder}-${f}.md`, seq, text: 'text', v: along(rng, axis) })
    // A passage in a slot that is no longer valid, for a file that has no other.
    rows.push({ fname: 'deleted.md', seq: 0, text: 'gone', v: along(rng, 300), valid: false })
    vecDb(path.join(root, folder), rows, { model: 'minilm-l6-mean-int8', entries: true })
  }
}
writeIndex(INDEX, { turbines: 3, bread: 100, tax: 200 }, 20)

const config = await import('../dist/config.js')
const M = await import('../dist/semanticMap.js')
const { saveIndexSettings } = await import('../dist/indexSettings.js')
const { default: Fastify } = await import('fastify')
const { sanitizedErrorHandler } = await import('../dist/routes.js')
const app = Fastify()
app.setErrorHandler(sanitizedErrorHandler(app))
await app.register(M.semanticMapRoutes)
await app.ready()
// STUDIO_SEMANTIC_MAP_BIN runs the map's tests against the Go port
// (server-go/cmd/semantic-map), which takes the same arguments; through the
// front, the Go server's own semantic-map subcommand does.
const mapBin = process.env.STUDIO_SEMANTIC_MAP_BIN
const runMap = (args, opts) => {
  const o = { timeout: 120_000, ...opts }
  return mapBin ? execFileSync(mapBin, args, o)
    : goFront ? execFileSync(goFront, ['semantic-map', ...args], o)
    : execFileSync(python, [path.join(root, 'indexer', 'semantic_map.py'), ...args], o)
}
const get = async url => { const r = await app.inject({ method: 'GET', url }); return { status: r.statusCode, body: r.json() } }
const runScript = (...extra) => JSON.parse(runMap(['--index', INDEX, '--out', config.SEMANTIC_MAP_DIR, ...extra], { encoding: 'utf8' }).trim())

test('the map is made from the stored vectors: every file with embeddings, in clusters named for their folders', { skip: noMap }, () => {
  const summary = runScript('--sample', '100')
  assert.equal(summary.available, true)
  assert.equal(summary.files, 60, 'a passage in an invalid slot is not a file of the map')
  assert.equal(summary.model, 'minilm-l6-mean-int8')
  const overview = JSON.parse(fs.readFileSync(path.join(config.SEMANTIC_MAP_DIR, 'overview.json'), 'utf8'))
  assert.equal(overview.files, 60)
  assert.ok(overview.clusters.length >= 4 && overview.clusters.length <= 14)
  assert.equal(overview.clusters.reduce((s, c) => s + c.count, 0), 60)
  assert.deepEqual(overview.clusters.map(c => c.count), [...overview.clusters.map(c => c.count)].sort((a, b) => b - a), 'largest cluster first')
  for (const p of overview.points) for (const k of ['x', 'y', 'z']) assert.ok(p[k] >= 0 && p[k] <= 1, `${k} in [0, 1]`)
  // Each cluster holds files of one topic. Every passage reads "text", which
  // sets no cluster apart, so the folder names it; a folder split into two
  // clusters gives the second one a number, so no two names are alike.
  for (const c of overview.clusters) {
    const members = JSON.parse(fs.readFileSync(path.join(config.SEMANTIC_MAP_DIR, `cluster-${c.c}.json`), 'utf8')).points
    assert.equal(members.length, c.count)
    const folders = new Set(members.map(m => m.p.split('/')[0]))
    assert.equal(folders.size, 1, `cluster ${c.c} mixes ${[...folders]}`)
    assert.equal(c.folder, [...folders][0])
    assert.ok(c.label === c.folder || c.label.startsWith(`${c.folder} (`), c.label)
    assert.deepEqual(c.terms, [])
  }
  assert.equal(new Set(overview.clusters.map(c => c.label)).size, overview.clusters.length, 'names are unique')
  // Links: each cluster to its two nearest, each pair once, nearest first.
  const k = overview.clusters.length
  assert.ok(overview.links.length >= k && overview.links.length <= 2 * k, `${overview.links.length} links for ${k} clusters`)
  const pairs = overview.links.map(l => `${l.a}-${l.b}`)
  assert.equal(new Set(pairs).size, pairs.length, 'each pair once')
  for (const l of overview.links) assert.ok(l.a < l.b && l.sim <= 1 && l.sim >= -1)
  for (let c = 0; c < k; c++) assert.ok(overview.links.some(l => l.a === c || l.b === c), `cluster ${c} is linked`)
  assert.deepEqual(overview.links.map(l => l.sim), [...overview.links.map(l => l.sim)].sort((a, b) => b - a))
  // Five clusters from three topic folders: a folder split in two gives the
  // nearest pair, while different topics (orthogonal here) are far apart.
  const folderOf = c => overview.clusters.find(x => x.c === c).folder
  assert.equal(folderOf(overview.links[0].a), folderOf(overview.links[0].b), 'the strongest link joins two halves of one topic')
  for (const l of overview.links) if (folderOf(l.a) !== folderOf(l.b)) assert.ok(l.sim < overview.links[0].sim - 0.2, `${l.a}-${l.b} ${l.sim}`)
  // The sample spreads across the clusters, a few from each at least.
  const sampled = new Set(overview.points.map(p => p.c))
  assert.equal(sampled.size, overview.clusters.length)
  assert.ok(overview.points.length <= 100)
})

test('a library of a few files maps too: fewer files than the dimensions clusters are found in', { skip: noMap }, () => {
  const small = path.join(tmp, 'small')
  writeIndex(small, { notes: 7 }, 5)
  const out = path.join(tmp, 'small-map')
  const summary = JSON.parse(runMap(['--index', small, '--out', out], { encoding: 'utf8' }).trim())
  assert.deepEqual([summary.available, summary.files], [true, 5])
  const overview = JSON.parse(fs.readFileSync(path.join(out, 'overview.json'), 'utf8'))
  assert.equal(overview.clusters.reduce((n, c) => n + c.count, 0), 5)
  assert.equal(overview.points.length, 5)
})

// embed.py's chunk(): windows of 1000 characters every 680, the model's
// window (800 characters less the 120 overlap), kept when mostly letters
// and spaces, so a window's ends fall inside words.
const embedChunks = (text, cap) => {
  const out = []
  for (let i = 0; i < text.length && out.length < cap; i += 680) {
    const c = text.slice(i, i + 1000)
    if ([...c].filter(ch => /[A-Za-z\s]/.test(ch)).length / Math.max(c.length, 1) > 0.6) out.push(c)
  }
  return out
}

// The naming functions on their own, through the script's module.
const py = code => JSON.parse(execFileSync(python, ['-c', `
import json, sys
sys.path.insert(0, ${JSON.stringify(path.join(root, 'indexer'))})
import semantic_map as sm
${code}`], { encoding: 'utf8', timeout: 60_000 }).trim())

test('clusters are named by their distinctive words: TF-IDF against the whole map, unique, short', { skip: noMap }, () => {
  // Words, stop words, short words and digit runs (the script's own
  // functions: with numpy only; the Go port's are in TestPythonGolden).
  if (hasNumpy) assert.deepEqual(py(`print(json.dumps(sm.file_terms('The turbine blades of the turbine; v2.1.0 build 20261023 and xy ok turbine Rotor rotor')))`),
    [['turbine', 3], ['rotor', 2], ['blades', 1], ['build', 1]])
  // Three folders whose files share the word "docs" (so it names nothing) and
  // each have words of their own; the folder "docs" twice under two parents.
  const tmpIdx = path.join(tmp, 'named')
  const rng = noise(2)
  const words = { 'pw/docs': 'kubernetes helm ingress cluster', 'gs/docs': 'turbine blade rotor wind', kitchen: 'sourdough starter flour oven' }
  for (const [i, [folder, text]] of Object.entries(words).entries()) {
    vecDb(path.join(tmpIdx, folder), Array.from({ length: 12 }, (_, f) => ({ fname: `n${f}.md`, seq: 0, text: `docs docs ${text} ${text} note${f}`, v: along(rng, i * 40) })))
  }
  const out = path.join(tmp, 'named-map')
  runMap(['--index', tmpIdx, '--out', out])
  const overview = JSON.parse(fs.readFileSync(path.join(out, 'overview.json'), 'utf8'))
  assert.equal(overview.version, 3)
  const labels = overview.clusters.map(c => c.label)
  assert.equal(new Set(labels).size, labels.length, `unique: ${labels}`)
  for (const c of overview.clusters) {
    assert.ok(c.terms.length >= 2 && c.terms.length <= 3, `${c.label}: ${c.terms}`)
    assert.equal(c.label, c.terms.join(', '))
    assert.ok(c.label.length <= 26 || c.terms.length === 2, c.label)
    assert.ok(!c.terms.includes('docs'), `a word every file has names nothing: ${c.label}`)
    assert.ok(c.folder, 'the folder name stays, for hover')
  }
  const topic = { pw: 'kubernetes helm ingress cluster', gs: 'turbine blade rotor wind', kitchen: 'sourdough starter flour oven' }
  for (const c of overview.clusters) {
    const words = topic[c.folder.split(' + ')[0].split('/')[0]]
    assert.ok(words, c.folder)
    for (const t of c.terms) assert.ok(words.split(' ').includes(t), `${c.label} is named from its own folder's words (${c.folder})`)
  }

  if (!hasNumpy) return
  // Unique names: two clusters with the same best words take the next ones;
  // a term another name has goes behind fresh ones.
  const [names, chosen] = py(`print(json.dumps(sm.name_clusters([['alpha', 'beta', 'gamma'], ['alpha', 'beta', 'delta'], ['alpha', 'epsilon', 'zeta'], [], ['lonely']], ['a', 'b', 'c', 'pw/docs + gs/docs', 'admin + hr'])))`)
  assert.equal(new Set(names).size, 5, names.join(' | '))
  assert.equal(names[0], 'alpha, beta, gamma')
  assert.ok(!names[1].startsWith('alpha, beta'), names[1])
  assert.equal(names[3], 'pw/docs + gs/docs', 'no words: the folder name')
  assert.equal(names[4], 'admin + hr', 'one word says less than the folder name')
  assert.deepEqual([chosen[3], chosen[4]], [[], []])

  // The folder fallback keeps a parent where two names would read the same:
  // both clusters read "pw + gs" at the top, so they go a level deeper, and
  // the first one's second folder is also called docs.
  assert.deepEqual(py(`
import numpy as np
paths = ['pw/docs/a.md'] * 5 + ['gs/docs/b.md'] * 4 + ['pw/src/c.py'] * 5 + ['gs/lib/d.py'] * 4
assign = np.array([0] * 9 + [1] * 9, dtype=np.int32)
print(json.dumps(sm.label_clusters(paths, assign, 2)))`), ['pw/docs + gs/docs', 'pw/src + lib'])
})

test('the routes read the map and never make one while it is there', { skip: noMap }, async () => {
  let builds = 0
  await M.resetSemanticMapForTests()
  M.setSemanticMapBuilderForTests(async () => { builds++ })
  const before = goBuilds()
  const a = await get('/api/kb/semantic-map')
  assert.equal(a.status, 200)
  assert.equal(a.body.available, true)
  assert.equal(a.body.building, false)
  await get('/api/kb/semantic-map')
  await new Promise(r => setTimeout(r, 20))
  assert.equal(builds + goBuilds() - before, 0, 'reading the map does not rebuild it')

  const c0 = a.body.clusters[0]
  const page = await get(`/api/kb/semantic-map/cluster/${c0.c}?offset=0&limit=5`)
  assert.equal(page.body.count, c0.count)
  assert.equal(page.body.points.length, Math.min(5, c0.count))
  const rest = await get(`/api/kb/semantic-map/cluster/${c0.c}?offset=5&limit=5000`)
  assert.equal(rest.body.points.length, c0.count - 5)
  assert.deepEqual(new Set([...page.body.points, ...rest.body.points].map(p => p.p)).size, c0.count, 'pages do not overlap')
  assert.equal((await get('/api/kb/semantic-map/cluster/99')).status, 404)
  assert.equal((await get('/api/kb/semantic-map/cluster/x')).status, 400)
})

test('cluster names are whole words: passages cut inside a word give no fragments', { skip: noMap }, () => {
  // embed.py's own passages of texts made of these words, with a stretch of
  // figures that is not embedded, so some passages have no neighbor to say
  // where their cut fell.
  const vocab = 'reef sonar plankton estuary current coral kelp ocean tide salinity anemometer turbine nacelle gearbox rotor blade sourdough starter flour oven proofing gluten'.split(' ')
  const parts = embedChunks(Array.from({ length: 2500 }, (_, n) => vocab[n % vocab.length]).join(' '), 12)
  assert.ok(parts.join(' ').split(' ').filter(w => !vocab.includes(w)).length > 2, 'the passages as cut do split words')
  if (hasNumpy) {
    const left = py(`
import random
sys.path.insert(0, ${JSON.stringify(path.join(root, 'indexer'))})
import embed
random.seed(4)
vocab = ${JSON.stringify(vocab)}
bad, cut = set(), set()
for n in range(400):
    words = [random.choice(vocab) for _ in range(random.randint(20, 2500))]
    if n % 3 == 0:
        words[len(words) // 2:len(words) // 2] = ['4096 0x1f 77 3.14 === 12 34'] * 30
    parts = embed.chunk(' '.join(words), 12)
    cut |= {w for w in ' '.join(parts).split() if w.isalpha() and w not in vocab}
    bad |= {w for w in sm.whole_words(parts, 680).split() if w.isalpha() and w not in vocab}
print(json.dumps([sorted(bad), len(cut)]))`)
    assert.deepEqual(left[0], [], `fragments: ${left[0]}`)
    assert.ok(left[1] > 20, 'the passages as cut do split words')
  }

  // A map whose passages are embed.py's: no cluster is named for a fragment.
  const idx = path.join(tmp, 'cut')
  const rng = noise(5)
  const topics = { sea: 'reef sonar plankton estuary current coral kelp ocean', wind: 'turbine nacelle gearbox rotor blade anemometer', bread: 'sourdough starter flour oven proofing gluten' }
  for (const [i, [folder, text]] of Object.entries(topics).entries()) {
    const words = text.split(' ')
    const rows = []
    for (let f = 0; f < 10; f++) {
      const passages = embedChunks(Array.from({ length: 1200 }, () => rng.choice(words)).join(' '), 4)
      passages.forEach((part, seq) => rows.push({ fname: `n${f}.md`, seq, text: part, v: along(rng, i * 40) }))
    }
    vecDb(path.join(idx, folder), rows)
  }
  const out = path.join(tmp, 'cut-map')
  runMap(['--index', idx, '--out', out])
  const overview = JSON.parse(fs.readFileSync(path.join(out, 'overview.json'), 'utf8'))
  assert.ok(overview.clusters.length >= 3)
  for (const c of overview.clusters) {
    assert.ok(c.terms.length >= 2, c.label)
    for (const t of c.terms) assert.ok(vocab.includes(t), `${c.label}: ${t} is not a whole word`)
  }
})

// The nearest files by meaning, from real sqlite-vec tables made with GUFI's
// own sqlite3, which carries the extension.
const sqlite3Bin = path.join(config.GUFI_BIN, 'gufi_sqlite3')
const hasVec = (() => {
  try { return execFileSync(sqlite3Bin, [], { input: 'SELECT vec_version();', encoding: 'utf8', timeout: 30_000 }).trim().length > 0 } catch { return false }
})()
// Unit vectors mostly along `axis`, leaning toward `toward` by `lean`.
const vecHex = (axis, toward = axis, lean = 0) => {
  const v = new Float32Array(384)
  v[axis] = 1 - lean; v[toward] += lean
  const n = Math.hypot(...v)
  const buf = Buffer.alloc(384 * 4)
  v.forEach((x, i) => buf.writeFloatLE(x / n, i * 4))
  return `X'${buf.toString('hex')}'`
}
const vecFolder = (folder, model, files) => {
  const d = path.join(INDEX, folder)
  fs.mkdirSync(d, { recursive: true })
  const sql = [
    'CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);',
    'CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);',
    'CREATE TABLE gvecmodel (model TEXT);',
    `INSERT INTO gvecmodel VALUES ('${model}');`,
  ]
  let cid = 0
  for (const [fname, ...passages] of files) for (const hex of passages) {
    cid++
    sql.push(`INSERT INTO gchunks VALUES (${cid}, '1', '${fname}', ${cid}, 'text of ${fname}', 'h${cid}');`, `INSERT INTO gvec (cid, fp384) VALUES (${cid}, ${hex});`)
  }
  execFileSync(sqlite3Bin, [path.join(d, 'db.db')], { input: sql.join('\n'), timeout: 120_000 })
}

test('a file\'s nearest files by meaning: the mean of its passages, across folders, one model, with their places', { skip: !hasVec ? 'needs GUFI\'s sqlite3 with sqlite-vec' : noMap }, async () => {
  vecFolder('near', 'minilm-l6-mean-int8', [
    ['a.md', vecHex(10), vecHex(10, 11, 0.2)],   // two passages, both along 10
    ['b.md', vecHex(10, 11, 0.3)],
    ['far.md', vecHex(200)],
  ])
  vecFolder('near/deeper', 'minilm-l6-mean-int8', [['c.md', vecHex(10, 12, 0.4)], ['d.md', vecHex(10, 13, 0.6)]])
  // The same direction from another model is not comparable: never a neighbor.
  vecFolder('other-model', 'minilm384', [['twin.md', vecHex(10)]])
  runScript('--sample', '200')
  await M.resetSemanticMapForTests()
  M.resetNeighborsForTests()

  const r = await get(`/api/kb/semantic-map/neighbors?file=${encodeURIComponent('near/a.md')}&k=3`)
  assert.equal(r.status, 200)
  assert.equal(r.body.file, 'near/a.md')
  assert.deepEqual(r.body.neighbors.map(n => n.p), ['near/b.md', 'near/deeper/c.md', 'near/deeper/d.md'])
  const sims = r.body.neighbors.map(n => n.sim)
  assert.deepEqual(sims, [...sims].sort((a, b) => b - a), 'nearest first')
  assert.ok(sims[0] > 0.9 && sims[0] <= 1, `${sims[0]}`)
  for (const n of r.body.neighbors) for (const key of ['x', 'y', 'z', 'c']) assert.equal(typeof n[key], 'number', `${n.p} has its place on the map`)
  assert.ok(!r.body.neighbors.some(n => n.p === 'near/a.md' || n.p.startsWith('other-model/')))

  // The answer is kept; a file or folder without vectors has none, and says so.
  const again = await get(`/api/kb/semantic-map/neighbors?file=${encodeURIComponent('near/a.md')}&k=3`)
  assert.deepEqual(again.body, r.body)
  const none = await get('/api/kb/semantic-map/neighbors?file=turbines/nothing.md')
  assert.deepEqual([none.status, none.body.neighbors, none.body.reason], [200, [], 'none'])
  assert.equal((await get('/api/kb/semantic-map/neighbors?file=..%2Fsecret')).status, 400)
  assert.equal((await get('/api/kb/semantic-map/neighbors')).status, 400)
})

test('rebuilds asked for together run once; a missing map is made once, in the background', async () => {
  let builds = 0
  // The Go server is up before its schedule is asked for.
  await get('/api/kb/semantic-map')
  await M.resetSemanticMapForTests()
  M.setSemanticMapBuilderForTests(async () => { builds++ })
  let before = goBuilds()
  M.scheduleSemanticMapRebuild(30)
  M.scheduleSemanticMapRebuild(10)
  M.scheduleSemanticMapRebuild(50)
  await sleep(120)
  assert.equal(builds + goBuilds() - before, 1)
  // The Go server's build is a real one: done before its map goes.
  for (let t = 0; t < 600 && (await get('/api/kb/semantic-map')).body.building; t++) await sleep(50)

  fs.rmSync(config.SEMANTIC_MAP_DIR, { recursive: true, force: true })
  await M.resetSemanticMapForTests()
  M.setSemanticMapBuilderForTests(async () => { builds++ })
  builds = 0
  before = goBuilds()
  const r = await get('/api/kb/semantic-map')
  assert.equal(r.body.available, false)
  assert.equal(r.body.reason, 'none')
  assert.equal(r.body.building, true)
  await get('/api/kb/semantic-map')
  await new Promise(r2 => setTimeout(r2, 30))
  assert.equal(builds + goBuilds() - before, 1, 'one build for a missing map, however many reads')
})

test('with search by meaning off for the main folder there is no map, and it says why', async () => {
  await saveIndexSettings('kb', { meaning: 'off' })
  const r = await get('/api/kb/semantic-map')
  assert.deepEqual([r.body.available, r.body.reason], [false, 'off'])
  await saveIndexSettings('kb', { meaning: 'documents' })
})

// Vectors fetched from an index on another system (remoteMap.ts): a JSON
// line per file with the mean of its passages normalized and quantized to
// int8 by sqlite-vec's 'unit' scale (truncating (x + 1) * 127.5 - 128),
// that mean's length, and, for some, the start of its text.
const quantized = v => {
  const n = Math.hypot(...v)
  return Buffer.from(v.map(x => Math.trunc((x / n + 1) * 127.5 - 128) & 0xff)).toString('hex').toUpperCase()
}
const fetchedFile = (file, topics, perTopic) => {
  let seed = 7
  const rand = () => { seed = (seed * 16807) % 2147483647; return seed / 2147483647 - 0.5 }
  const lines = []
  for (const [i, [folder, words]] of topics.entries()) for (let f = 0; f < perTopic; f++) {
    const v = Array.from({ length: 384 }, () => rand() * 0.1)
    v[i * 40] += 1
    lines.push(JSON.stringify({ p: `${folder}/n${f}.md`, r: 0.8, v: quantized(v), ...(f === 1 ? {} : { t: `${words} ${words}` }) }))
  }
  fs.writeFileSync(file, lines.join('\n') + '\n')
}

test('a map from fetched vectors: the int8 means put back, clusters named by their text, the sample\'s share of the files there', { skip: noMap }, () => {
  const vectors = path.join(tmp, 'fetched.jsonl')
  fetchedFile(vectors, [['pw/docs', 'kubernetes helm ingress cluster'], ['wind', 'turbine blade rotor nacelle'], ['kitchen', 'sourdough starter flour oven']], 15)
  const out = path.join(tmp, 'fetched-map')
  const summary = JSON.parse(runMap(['--vectors', vectors, '--model', 'minilm-l6-mean-int8', '--of', '900', '--out', out], { encoding: 'utf8' }).trim())
  assert.deepEqual([summary.available, summary.files, summary.of, summary.model], [true, 45, 900, 'minilm-l6-mean-int8'])
  const overview = JSON.parse(fs.readFileSync(path.join(out, 'overview.json'), 'utf8'))
  assert.deepEqual([overview.files, overview.of], [45, 900])
  for (const c of overview.clusters) {
    const members = JSON.parse(fs.readFileSync(path.join(out, `cluster-${c.c}.json`), 'utf8')).points
    const folders = new Set(members.map(m => m.p.split('/').slice(0, -1).join('/')))
    assert.equal(folders.size, 1, `cluster ${c.c} mixes ${[...folders]}`)
    const words = { 'pw/docs': 'kubernetes helm ingress cluster', wind: 'turbine blade rotor nacelle', kitchen: 'sourdough starter flour oven' }[[...folders][0]]
    assert.ok(c.terms.length >= 2 && c.terms.every(t => words.split(' ').includes(t)), `${c.label}: ${c.terms}`)
  }
  // The file means as the script reads them back: the quantized vector at
  // the middle of each step, scaled to the length the row gives (the Go
  // port's own reading is in internal/semanticmap's golden tests).
  if (!hasNumpy) return
  const back = py(`
import numpy as np
from pathlib import Path
rows = list(sm.fetched_files(Path(${JSON.stringify(vectors)}), 'm'))
print(json.dumps([len(rows), float(np.linalg.norm(rows[0][1])), rows[0][0], rows[0][3][:2], rows[1][3]]))`)
  assert.equal(back[0], 45)
  assert.ok(Math.abs(back[1] - 0.8) < 1e-5, `${back[1]}`)
  assert.equal(back[2], 'pw/docs/n0.md')
  assert.deepEqual(back[3], [['cluster', 2], ['helm', 2]])
  assert.deepEqual(back[4], [], 'a file fetched without its text has no terms')
})

test('without numpy, the server draws a smaller map from the fetched vectors itself', async () => {
  const vectors = path.join(tmp, 'fetched-small.jsonl')
  fetchedFile(vectors, [['a', 'alpha'], ['b', 'beta']], 6)
  const out = path.join(tmp, 'fetched-fallback')
  await M.buildWithoutNumpyForTests({ id: 'u-far', key: 'remote:x:u-far', index: '', out, remote: { root: 'remote:x:u-far', home: tmp, vectors, model: 'minilm-l6-mean-int8', of: 40 } })
  const overview = JSON.parse(fs.readFileSync(path.join(out, 'overview.json'), 'utf8'))
  assert.deepEqual([overview.available, overview.fallback, overview.files, overview.of, overview.model], [true, true, 12, 40, 'minilm-l6-mean-int8'])
  assert.deepEqual(new Set(overview.points.map(p => p.p.split('/')[0])), new Set(['a', 'b']))
})
