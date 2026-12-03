import type { Stats } from 'node:fs'
import fsp from 'node:fs/promises'
import { brotliDecompressSync, constants as zlibConstants, gunzipSync } from 'node:zlib'

/** Extract cache entries as the Go server keeps them: the entry named
 *  <rel>.txt holds its text brotli-compressed in <rel>.txt.br, or gzipped
 *  in <rel>.txt.gz as an earlier Go server wrote it. The plain file is the
 *  entry unless a compressed one is newer, and of two compressed forms the
 *  newer, as the Go server reads them; this server still writes the plain
 *  one. */
export const BR = '.br'
export const GZ = '.gz'
/** The suffixes an entry's files can carry. */
export const FORMS = [BR, GZ, ''] as const
type Form = (typeof FORMS)[number]

async function find(file: string): Promise<{ path: string; st: Stats; form: Form } | null> {
  const [b, z, p] = await Promise.all(FORMS.map(s => fsp.stat(file + s).catch(() => null)))
  let c: { path: string; st: Stats; form: Form } | null = b ? { path: file + BR, st: b, form: BR } : null
  if (z && (!c || z.mtimeMs > c.st.mtimeMs)) c = { path: file + GZ, st: z, form: GZ }
  if (c && (!p || c.st.mtimeMs > p.mtimeMs)) return c
  return p ? { path: file, st: p, form: '' } : null
}

function decode(form: Form, b: Buffer): Buffer {
  if (form === BR) return brotliDecompressSync(b)
  return form === GZ ? gunzipSync(b) : b
}

function missing(file: string): Error {
  return Object.assign(new Error(`ENOENT: no cache entry ${file}`), { code: 'ENOENT' })
}

/** The entry's text; throws when there is none. */
export async function readEntry(file: string): Promise<string> {
  const f = await find(file)
  if (!f) throw missing(file)
  return decode(f.form, await fsp.readFile(f.path)).toString('utf8')
}

/** The entry's modification time and the size of its text: a gzipped
 *  entry's from its trailer, a brotli one's by decoding it (brotli records
 *  no size); throws when there is none. */
export async function statEntry(file: string): Promise<{ mtimeMs: number; size: number }> {
  const f = await find(file)
  if (!f) throw missing(file)
  if (f.form === '') return { mtimeMs: f.st.mtimeMs, size: f.st.size }
  if (f.form === BR) return { mtimeMs: f.st.mtimeMs, size: decode(BR, await fsp.readFile(f.path)).length }
  if (f.st.size < 18) return { mtimeMs: f.st.mtimeMs, size: 0 }
  const fh = await fsp.open(f.path, 'r')
  try {
    const t = Buffer.alloc(4)
    await fh.read(t, 0, 4, f.st.size - 4)
    return { mtimeMs: f.st.mtimeMs, size: t.readUInt32LE(0) }
  } finally {
    await fh.close()
  }
}

/** The start of a brotli entry's text: at least n bytes of it, or all of
 *  it when it is shorter. The decoder hands back text only when its input
 *  runs out, and the Go server sizes the window to the entry, so given the
 *  whole file it would decode all of it before the first byte: it is given
 *  a growing part of the file instead, as the Go server's reader is
 *  (cacheentry.go). */
function brHead(b: Buffer, n: number): Buffer {
  for (let k = 2048; ; k *= 4) {
    const whole = k >= b.length
    const out = brotliDecompressSync(whole ? b : b.subarray(0, k), {
      finishFlush: whole ? zlibConstants.BROTLI_OPERATION_FINISH : zlibConstants.BROTLI_OPERATION_FLUSH,
    })
    if (whole || out.length >= n) return out
  }
}

/** Up to n bytes from the start of the entry's text. */
export async function entryHead(file: string, n: number): Promise<Buffer> {
  const f = await find(file)
  if (!f) throw missing(file)
  if (f.form === BR) return brHead(await fsp.readFile(f.path), n).subarray(0, n)
  if (f.form !== '') return decode(f.form, await fsp.readFile(f.path)).subarray(0, n)
  const fh = await fsp.open(f.path, 'r')
  try {
    const buf = Buffer.alloc(n)
    const { bytesRead } = await fh.read(buf, 0, n, 0)
    return buf.subarray(0, bytesRead)
  } finally {
    await fh.close()
  }
}

/** Removes the entry in every form. */
export async function removeEntry(file: string): Promise<void> {
  await Promise.all(FORMS.map(s => fsp.rm(file + s, { force: true }).catch(() => {})))
}
