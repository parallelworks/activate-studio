// A preview of an extract entry shows its text, never the stamp line the
// cache records for its source.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import zlib from 'node:zlib'

const cache = fs.mkdtempSync(path.join(os.tmpdir(), 'studio-cache-'))
process.env.KB_ROOT = fs.mkdtempSync(path.join(os.tmpdir(), 'studio-kb-'))
process.env.INDEX_BASE = fs.mkdtempSync(path.join(os.tmpdir(), 'studio-idx-'))
const { cachedText } = await import('../dist/kb.js')

const STAMP = '<!-- studio source 12 34 56 9f -->'
const PROVENANCE = '<!-- extracted by downmark 0.9 -->'
const put = (rel, text) => fs.writeFileSync(path.join(cache, `${rel}.txt`), text)

test('a plain entry previews its text without the stamp line', async () => {
  put('plain', `${STAMP}\nThe paper's text.\n`)
  assert.deepEqual(await cachedText('plain', cache), { content: "The paper's text.\n", truncated: false, format: 'text' })
})

test('a downmark entry previews its text without the provenance or stamp line', async () => {
  put('paper', `${PROVENANCE} ${STAMP}\nThe paper's text.\n`)
  assert.deepEqual(await cachedText('paper', cache), { content: "The paper's text.\n", truncated: false, format: 'markdown' })
})

test('a stamp line with nothing after it holds no text', async () => {
  put('empty', `${STAMP}\n`)
  assert.equal(await cachedText('empty', cache), null)
})

test('a compressed entry previews its text, decoded', async () => {
  const text = "The paper's text, at length.\n".repeat(40)
  const line = `${PROVENANCE} <!-- studio source 12 34 56 9f br ${text.length} -->`
  fs.writeFileSync(path.join(cache, 'packed.txt'), Buffer.concat([Buffer.from(line + '\n'), zlib.brotliCompressSync(text)]))
  assert.deepEqual(await cachedText('packed', cache), { content: text, truncated: false, format: 'markdown' })
})

test('an entry in an encoding this version does not know holds no text', async () => {
  fs.writeFileSync(path.join(cache, 'odd.txt'), Buffer.concat([Buffer.from(`${STAMP.replace(' -->', ' zstd 9 -->')}\n`), Buffer.from([0x28, 0xb5, 0x2f, 0xfd])]))
  assert.equal(await cachedText('odd', cache), null)
})
