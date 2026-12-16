import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
process.env.KB_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'kb-'))
process.env.INDEX_BASE = fs.mkdtempSync(path.join(os.tmpdir(), 'ix-'))
const { parseSearchQuery, ftsExprFor, nameClause, nameWhere, wantsSemantic, blendHits } = await import('../dist/gufi.js')
const fts = s => ftsExprFor(parseSearchQuery(s))

test('bare words are whole words that must all be present', () => {
  assert.equal(fts('tax identification'), '("tax" AND "identification")')
  assert.equal(fts('TIN'), '"TIN"')
})
test('stopwords drop from bare terms but never from a phrase', () => {
  assert.equal(fts('what is the TIN'), '"TIN"')
  assert.equal(fts('"what is the TIN"'), '"what is the TIN"')
})
test('a quoted phrase is exact, OR separates alternatives, minus and NOT exclude, star is a prefix', () => {
  const p = parseSearchQuery('"tax identification number"')
  assert.equal(p.exact, true)
  assert.equal(ftsExprFor(p), '"tax identification number"')
  assert.equal(fts('TIN OR EIN'), '"TIN" OR "EIN"')
  assert.equal(fts('TIN -DUNS'), '("TIN" NOT "DUNS")')
  assert.equal(fts('TIN NOT DUNS'), '("TIN" NOT "DUNS")')
  assert.equal(fts('ident*'), '"ident"*')
  assert.equal(fts('"cage code" OR UEI -sam'), '"cage code" OR ("UEI" NOT "sam")')
})
test('a short filename term must start a word; a longer one may sit inside one', () => {
  const short = nameClause('TIN')
  assert.match(short, /name LIKE 'TIN%'/)
  assert.match(short, /name LIKE '% TIN%'/)
  assert.doesNotMatch(short, /LIKE '%TIN%'/)
  assert.ok(short.includes("name LIKE '%\\_TIN%' ESCAPE '\\'"), 'an underscore before the term is escaped, not LIKE\'s any-character')
  assert.doesNotMatch(short, /LIKE '%_TIN%'/)
  assert.equal(nameClause('routine'), "name LIKE '%routine%'")
  assert.equal(nameWhere(parseSearchQuery('-only')), '0', 'nothing positive means no name search')
})
test('semantic hits join a question or topic, not an identifier or an operator query', () => {
  assert.equal(wantsSemantic('how do we handle tax ids in proposals'), true)
  assert.equal(wantsSemantic('TIN'), false)
  assert.equal(wantsSemantic('7DVN5'), false)
  assert.equal(wantsSemantic('"exact phrase"'), false)
  assert.equal(wantsSemantic('TIN OR EIN'), false)
  assert.equal(wantsSemantic('federation'), true)
})

test('a file found several ways keeps its place and says the most exact way: words, then name, then meaning', () => {
  const hit = (path, mode) => ({ path, mode, snippet: '' })
  const vec = [hit('notes/sourdough.md', 'vector'), hit('a.md', 'vector'), hit('both.md', 'vector')]
  const names = [hit('notes/sourdough.md', 'name'), hit('both.md', 'name')]
  const fts = [hit('both.md', 'fts'), hit('words.md', 'fts')]
  const out = blendHits(fts, names, vec, 10)
  assert.deepEqual(out.map(h => [h.path, h.mode]), [
    ['both.md', 'fts'], ['words.md', 'fts'], ['notes/sourdough.md', 'name'], ['a.md', 'vector'],
  ])
})


test('a name with an underscore matches itself, the underscore taken literally', () => {
  assert.equal(nameClause('NIST_SP811'), "name LIKE '%NIST\\_SP811%' ESCAPE '\\'")
  assert.equal(nameClause('___'), '0')
  assert.equal(nameClause('%'), '0')
})
