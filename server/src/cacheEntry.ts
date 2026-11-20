import type { Stats } from 'node:fs'
import fsp from 'node:fs/promises'
import { gunzipSync } from 'node:zlib'

/** Extract cache entries as the Go server keeps them: the entry named
 *  <rel>.txt holds its text gzipped in <rel>.txt.gz. The plain file is the
 *  entry unless the gzipped one is newer, as the Go server reads it; this
 *  server still writes the plain one. */
export const GZ = '.gz'

async function find(file: string): Promise<{ path: string; st: Stats; zipped: boolean } | null> {
  const [z, p] = await Promise.all([fsp.stat(file + GZ).catch(() => null), fsp.stat(file).catch(() => null)])
  if (z && (!p || z.mtimeMs > p.mtimeMs)) return { path: file + GZ, st: z, zipped: true }
  return p ? { path: file, st: p, zipped: false } : null
}

function missing(file: string): Error {
  return Object.assign(new Error(`ENOENT: no cache entry ${file}`), { code: 'ENOENT' })
}

/** The entry's text; throws when there is none. */
export async function readEntry(file: string): Promise<string> {
  const f = await find(file)
  if (!f) throw missing(file)
  const b = await fsp.readFile(f.path)
  return (f.zipped ? gunzipSync(b) : b).toString('utf8')
}

/** The entry's modification time and the size of its text, a gzipped
 *  entry's from its trailer; throws when there is none. */
export async function statEntry(file: string): Promise<{ mtimeMs: number; size: number }> {
  const f = await find(file)
  if (!f) throw missing(file)
  if (!f.zipped) return { mtimeMs: f.st.mtimeMs, size: f.st.size }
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

/** Up to n bytes from the start of the entry's text. */
export async function entryHead(file: string, n: number): Promise<Buffer> {
  const f = await find(file)
  if (!f) throw missing(file)
  if (f.zipped) return gunzipSync(await fsp.readFile(f.path)).subarray(0, n)
  const fh = await fsp.open(f.path, 'r')
  try {
    const buf = Buffer.alloc(n)
    const { bytesRead } = await fh.read(buf, 0, n, 0)
    return buf.subarray(0, bytesRead)
  } finally {
    await fh.close()
  }
}

/** Removes the entry in both forms. */
export async function removeEntry(file: string): Promise<void> {
  await Promise.all([file + GZ, file].map(f => fsp.rm(f, { force: true }).catch(() => {})))
}
