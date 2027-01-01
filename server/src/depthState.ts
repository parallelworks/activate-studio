import fs from 'node:fs'
import fsp from 'node:fs/promises'
import path from 'node:path'
import { INDEX_BASE } from './config.js'
import { INDEX_DEPTHS, MEANING_LEVELS, depthParts, embedPreviewOn, isIndexDepth, type IndexDepth, type IndexSettings, type MeaningSpeed } from './indexSettings.js'
import { tesseractAvailable } from './preextract.js'

/**
 * What an index was last built or synced at, so the sync can tell that the
 * depth changed since and apply it: a change of depth touches no file, so
 * the sync's look for changed folders finds nothing to do.
 *
 * The record holds the depth, whether OCR could run (the depth reads images
 * and tesseract was found), the speed of search by meaning, and the
 * endpoint model the passages were embedded with ('' for the offline one),
 * where that endpoint is, and the input window its passages were cut at.
 * The main folder keeps it beside its sync state (indexing.ts), a library
 * the Studio builds in its own folder (libraryBuild.ts). An index with no
 * record, one from before this, counts as built at its settings now, so an
 * upgrade re-indexes nothing; a record from before the model was kept has
 * none, which reads as the offline model, so a library set to an endpoint
 * model re-embeds on its next sync.
 */

export interface DepthRecord { depth: IndexDepth; ocr: boolean; meaningSpeed: MeaningSpeed; embedModel: string; embedEndpoint: string; embedChars: number }

/** What applying a new depth runs over the whole library: the text phase
 *  (documents, then enrich.py), the meaning phase (embed.py), or neither
 *  (the depth went down, which search follows with nothing re-indexed). */
export interface DepthChange { text: boolean; meaning: boolean; label: string }

/** The embedding endpoint in force: the one saved under Settings (the Go
 *  server's INDEX_BASE/embed-endpoint.json), else the deployment's
 *  environment. Its base URL and models say which endpoint, so the same
 *  model moved to another endpoint is a change of what the passages were
 *  embedded with. */
function embedEndpointNow(): { baseUrl: string; models: string[]; maxChars: number } {
  if (!embedPreviewOn()) return { baseUrl: '', models: [], maxChars: 0 }
  try {
    const v = JSON.parse(fs.readFileSync(path.join(INDEX_BASE, 'embed-endpoint.json'), 'utf8')) as { baseUrl?: unknown; models?: unknown; maxChars?: unknown }
    const baseUrl = typeof v.baseUrl === 'string' ? v.baseUrl.trim() : ''
    if (baseUrl) {
      const models = Array.isArray(v.models) ? v.models.filter((m): m is string => typeof m === 'string').map((m) => m.trim()) : []
      const maxChars = typeof v.maxChars === 'number' && v.maxChars > 0 ? v.maxChars : 0
      return { baseUrl, models, maxChars }
    }
  } catch { /* no saved endpoint */ }
  const maxChars = Number.parseInt((process.env.STUDIO_EMBED_MAX_CHARS ?? '').trim(), 10)
  return {
    baseUrl: (process.env.STUDIO_EMBED_ENDPOINT ?? '').trim(),
    models: (process.env.STUDIO_EMBED_MODELS ?? '').split(',').map((m) => m.trim()).filter(Boolean),
    maxChars: Number.isFinite(maxChars) && maxChars > 0 ? maxChars : 0,
  }
}

/** The input window a pass resolved or learned for an endpoint model, kept
 *  beside the settings (the Go server's embed.WindowFile); 0 when none. */
function learnedWindow(baseUrl: string, model: string): number {
  try {
    const v = JSON.parse(fs.readFileSync(path.join(INDEX_BASE, 'embed-window.json'), 'utf8')) as { limits?: unknown }
    const limits = Array.isArray(v.limits) ? v.limits : []
    const want = baseUrl.replace(/\/+$/, '')
    for (const l of limits as { endpoint?: unknown; model?: unknown; chars?: unknown }[]) {
      if (l && l.model === model && typeof l.endpoint === 'string' && l.endpoint.replace(/\/+$/, '') === want && typeof l.chars === 'number' && l.chars > 0) {
        return l.chars
      }
    }
  } catch { /* none learned */ }
  return 0
}

/** The window in force without asking the server: the one set in Settings,
 *  else the one a pass resolved or learned, else the default 800, as the Go
 *  server records it (DepthRecordOf). */
function windowOf(e: { baseUrl: string; maxChars: number }, model: string): number {
  if (e.maxChars > 0) return e.maxChars
  const learned = learnedWindow(e.baseUrl, model)
  return learned > 0 ? learned : 800
}

/** Whether the deployment can embed with model: it is one of the endpoint
 *  in force's models and the endpoint is configured. A library set to a
 *  model the deployment no longer serves has no vectors for it, so the
 *  record must not claim it: once it is served again the record differs
 *  from the settings and the sync re-embeds. */
export function embedModelServed(model: string): boolean {
  if (!model) return false
  const e = embedEndpointNow()
  return !!e.baseUrl && e.models.includes(model)
}

/** The record for settings an index was built with now. */
export function depthRecordOf(s: IndexSettings): DepthRecord {
  const e = embedEndpointNow()
  const model = s.embedModel ?? ''
  const served = !!model && !!e.baseUrl && e.models.includes(model)
  return { depth: s.depth, ocr: s.ocr && tesseractAvailable(), meaningSpeed: s.meaningSpeed, embedModel: served ? model : '', embedEndpoint: served ? e.baseUrl : '', embedChars: served ? windowOf(e, model) : 0 }
}

export function readDepthRecord(file: string): DepthRecord | null {
  try {
    const r = JSON.parse(fs.readFileSync(file, 'utf8')) as Partial<DepthRecord>
    if (!isIndexDepth(r.depth)) return null
    return { depth: r.depth, ocr: r.ocr === true, meaningSpeed: r.meaningSpeed === 'faster' ? 'faster' : 'standard', embedModel: typeof r.embedModel === 'string' ? r.embedModel : '', embedEndpoint: typeof r.embedEndpoint === 'string' ? r.embedEndpoint : '', embedChars: typeof r.embedChars === 'number' && r.embedChars > 0 ? r.embedChars : 0 }
  } catch { return null }
}

export async function writeDepthRecord(file: string, rec: DepthRecord): Promise<void> {
  await fsp.mkdir(path.dirname(file), { recursive: true })
  const tmp = `${file}.${process.pid}.tmp`
  // An empty model and endpoint leave the fields out, so the record of an
  // index on the offline model keeps the shape it had.
  const out = rec.embedModel || rec.embedEndpoint
    ? { depth: rec.depth, ocr: rec.ocr, meaningSpeed: rec.meaningSpeed, embedModel: rec.embedModel, embedEndpoint: rec.embedEndpoint, ...(rec.embedChars ? { embedChars: rec.embedChars } : {}) }
    : { depth: rec.depth, ocr: rec.ocr, meaningSpeed: rec.meaningSpeed }
  await fsp.writeFile(tmp, JSON.stringify(out))
  await fsp.rename(tmp, file)
}

const sameRecord = (a: DepthRecord, b: DepthRecord) => a.depth === b.depth && a.ocr === b.ocr && a.meaningSpeed === b.meaningSpeed && a.embedModel === b.embedModel && a.embedEndpoint === b.embedEndpoint && a.embedChars === b.embedChars

/**
 * What going from one record to the other runs; null when they are the
 * same. Going up runs only what the new depth adds: text that was never
 * read (from Names), OCR that never ran (images and scanned pages read
 * again, the rest from the extraction cache), and search by meaning where
 * there was none, or over more files, or at another speed; new text is
 * embedded too, and so is a folder whose endpoint model changed, since the
 * Go server's meaning pass writes that model's vectors beside gvec. Going
 * down runs nothing: search stops at the new depth, and what was read
 * before stays in the index until its folder changes.
 */
export function depthChange(was: DepthRecord, now: DepthRecord): DepthChange | null {
  if (sameRecord(was, now)) return null
  const rank = (d: IndexDepth) => INDEX_DEPTHS.indexOf(d)
  const newText = rank(was.depth) < rank('text') && rank(now.depth) >= rank('text')
  const newOcr = now.ocr && !was.ocr
  const text = newText || newOcr
  const m0 = depthParts(was.depth).meaning, m1 = depthParts(now.depth).meaning
  const meaning = m1 !== 'off' && (MEANING_LEVELS.indexOf(m1) > MEANING_LEVELS.indexOf(m0) || was.meaningSpeed !== now.meaningSpeed || was.embedModel !== now.embedModel || was.embedEndpoint !== now.embedEndpoint || was.embedChars !== now.embedChars || text)
  const parts = [
    text ? (newText ? (newOcr ? 'text and OCR' : 'text') : 'OCR') : '',
    meaning ? 'search by meaning' : '',
  ].filter(Boolean)
  return { text, meaning, label: parts.join(' and ') }
}
