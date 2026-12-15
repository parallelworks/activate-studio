import fs from 'node:fs'
import fsp from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import { INDEX_BASE } from './config.js'
import { KbError } from './kb.js'

/** Whether the embedding endpoint preview is on: settings.json's
 *  embedEndpointPreview, else EMBED_ENDPOINT_PREVIEW=1 (Effective in the Go
 *  server). Off, there is no endpoint. */
export function embedPreviewOn(): boolean {
  try {
    const v = JSON.parse(fs.readFileSync(path.join(INDEX_BASE, 'settings.json'), 'utf8')) as { embedEndpointPreview?: unknown }
    if (typeof v.embedEndpointPreview === 'boolean') return v.embedEndpointPreview
  } catch { /* no saved settings */ }
  return process.env.EMBED_ENDPOINT_PREVIEW === '1'
}

/**
 * How a library's index is built: how many threads, which readers run, and
 * how deep it goes. Kept per library in INDEX_BASE/indexing.json and
 * applied at the next build; a new depth or speed also at the next sync
 * (depthState.ts). Settings, General, Indexing edits the main
 * folder's; libraries built of a folder on this computer follow those,
 * except for the depth, which each library sets for itself (Settings,
 * Libraries).
 */

export interface IndexSettings {
  /** Threads for every phase; null is one per processor core. */
  threads: number | null
  /** How far the index goes (see IndexDepth); each library has its own. */
  depth: IndexDepth
  /** Follows the depth: the words inside files are read (every depth but names). */
  documents: boolean
  /** What reads a PDF downmark could not. */
  pdfReader: 'auto' | 'pdftotext' | 'pypdf'
  /** Follows the depth: tesseract on images and scanned PDF pages, where installed. */
  ocr: boolean
  /** Describe images with the vision model, when AI features are on. */
  imageDescriptions: boolean
  /** An installed LibreOffice, for Office files the built-in readers cannot
   *  read (and a .doc downmark cannot); previews use it either way. */
  legacyOffice: boolean
  /** Follows the depth: which passages get embeddings (see MeaningLevel). */
  meaning: MeaningLevel
  /** How much of each passage is embedded: standard, its first 256 tokens,
   *  or faster, its first 128, for well under half the time and slightly
   *  lower ranking. A change embeds an index again, once, at its next sync
   *  (the two are different models to the index; depthState.ts). Set for the main
   *  folder and followed by the libraries built of folders here. */
  meaningSpeed: MeaningSpeed
  /** The embedding model for search by meaning: '' is the Studio's offline
   *  MiniLM (the default), and any other name is a model served by the
   *  OpenAI-compatible embeddings endpoint the deployment configures. A
   *  library's vectors are named by the model that made them. */
  embedModel: string
}

export type MeaningSpeed = 'standard' | 'faster'

/**
 * How deep a library's index goes, as stops on one scale, each adding to
 * the one before:
 *
 *   names              names, sizes, dates and owners of every file and folder
 *   text               the words inside files: text, code, PDFs, Office documents
 *   ocr                text in images and scanned PDF pages, read by tesseract
 *   meaning-documents  search by meaning over documents and images
 *   meaning-full       search by meaning over every file with text
 *   meaning-whole      search by meaning over every passage of every file with text
 *
 * Each stop costs more indexing time than the one before; search by meaning
 * is the slowest phase by far, and many libraries (code, data, simulation
 * output) gain little from it. The main folder and a library newly built,
 * on this computer or on another system, start at meaning-documents
 * (NEW_LIBRARY_DEPTH, NEW_REMOTE_LIBRARY_DEPTH), which covers documents
 * only. A library added before a depth was stored at creation keeps what it
 * had: ocr.
 */
export type IndexDepth = 'names' | 'text' | 'ocr' | 'meaning-documents' | 'meaning-full' | 'meaning-whole'
export const INDEX_DEPTHS: readonly IndexDepth[] = ['names', 'text', 'ocr', 'meaning-documents', 'meaning-full', 'meaning-whole']
export const isIndexDepth = (v: unknown): v is IndexDepth => INDEX_DEPTHS.includes(v as IndexDepth)
const rank = (d: IndexDepth) => INDEX_DEPTHS.indexOf(d)
const atLeast = (d: IndexDepth, floor: IndexDepth) => (rank(d) < rank(floor) ? floor : d)
const atMost = (d: IndexDepth, ceiling: IndexDepth) => (rank(d) > rank(ceiling) ? ceiling : d)

/**
 * How much of a library search by meaning covers, as the depth sets it.
 * Off: none; search finds names and words. Documents: the first four
 * passages of documents and images (PDF, Office, text, Markdown, image
 * descriptions), which is most of what people ask about in their own words,
 * at about a third of the work. Full: up to twelve passages of every file
 * with text. Whole: every passage of every file with text.
 */
export type MeaningLevel = 'off' | 'documents' | 'full' | 'whole'
export const MEANING_LEVELS: readonly MeaningLevel[] = ['off', 'documents', 'full', 'whole']
export const isMeaningLevel = (v: unknown): v is MeaningLevel => MEANING_LEVELS.includes(v as MeaningLevel)

/** What a depth reads and makes. */
export function depthParts(depth: IndexDepth): Pick<IndexSettings, 'depth' | 'documents' | 'ocr' | 'meaning'> {
  return {
    depth, documents: rank(depth) >= rank('text'), ocr: rank(depth) >= rank('ocr'),
    meaning: depth === 'meaning-whole' ? 'whole' : depth === 'meaning-full' ? 'full' : depth === 'meaning-documents' ? 'documents' : 'off',
  }
}

/** A library's level of search by meaning when none was chosen, as an
 *  earlier version had it. */
function defaultMeaning(library: string): MeaningLevel {
  return library === 'kb' ? 'documents' : 'off'
}

/** The passage limit of meaning on whole files: more than a file's indexed
 *  text (500,000 characters) makes, so every passage. */
const WHOLE_CHUNKS = '1000'

/** What embed.py is told for a level and a speed; null when nothing is embedded. */
export function meaningArgs(level: MeaningLevel, speed: MeaningSpeed = 'standard'): string[] | null {
  if (level === 'off') return null
  const level_ = level === 'documents' ? ['--max-chunks', '4', '--documents-only'] : level === 'whole' ? ['--max-chunks', WHOLE_CHUNKS] : []
  return [...level_, ...(speed === 'faster' ? ['--max-tokens', '128'] : [])]
}

/** What enrich.py is told for a depth, besides its usual options; null
 *  when the depth reads no text at all. */
export function textArgs(depth: IndexDepth): string[] | null {
  if (depth === 'names') return null
  return depth === 'text' ? ['--no-ocr'] : []
}

/** The depth a library newly built on this computer is given when none is
 *  chosen, stored with it at creation. */
export const NEW_LIBRARY_DEPTH: IndexDepth = 'meaning-documents'
/** The same for a library built on another system: the build there embeds
 *  with the Studio's ONNX model, which the one-pass walk searches, sent
 *  there with its packages the first time (remoteEmbed.ts). */
export const NEW_REMOTE_LIBRARY_DEPTH: IndexDepth = 'meaning-documents'

export const INDEX_SETTINGS_DEFAULTS: IndexSettings = {
  threads: null, ...depthParts('meaning-documents'), pdfReader: 'auto', imageDescriptions: true, legacyOffice: true, meaningSpeed: 'standard', embedModel: '',
}

/** As saved. An earlier version kept no depth: a level of search by meaning
 *  per library (before that, an on/off `embeddings`), and the main folder's
 *  `documents` and `ocr` switches, which every library followed. */
type Saved = Partial<Omit<IndexSettings, 'documents' | 'ocr' | 'meaning'>> & {
  meaning?: unknown; embeddings?: boolean; documents?: boolean; ocr?: boolean
}

const FILE = path.join(INDEX_BASE, 'indexing.json')

/** The processor cores this process may use. */
export function cpuCount(): number {
  return Math.max(1, typeof os.availableParallelism === 'function' ? os.availableParallelism() : os.cpus().length)
}
export const MAX_THREADS = 256

let cache: { libraries: Record<string, Saved> } | null = null
let cacheStamp = ''
/** Size, modification time and inode: the Go server writes this file too,
 *  so it is read again when it has changed on disk. */
function stampOf(): string {
  try { const st = fs.statSync(FILE); return `${st.size}:${st.mtimeMs}:${st.ino}` } catch { return 'none' }
}

function load(): { libraries: Record<string, Saved> } {
  const stamp = stampOf()
  if (cache && stamp === cacheStamp) return cache
  cacheStamp = stamp
  try {
    const raw = JSON.parse(fs.readFileSync(FILE, 'utf8')) as { libraries?: Record<string, Saved> }
    cache = { libraries: raw && typeof raw.libraries === 'object' && raw.libraries ? raw.libraries : {} }
  } catch { cache = { libraries: {} } }
  return cache
}

export function indexSettings(library = 'kb'): IndexSettings {
  const { embeddings: _e, meaning: _m, documents: _d, ocr: _o, depth: _depth, ...saved } = load().libraries[library] ?? {}
  return { ...INDEX_SETTINGS_DEFAULTS, ...saved, ...depthParts(depthOf(library)) }
}

/** A library's depth: the one chosen, or, for one that has none yet, what
 *  an earlier version's settings come to. */
function depthOf(library: string): IndexDepth {
  const saved = load().libraries[library] ?? {}
  if (isIndexDepth(saved.depth)) return saved.depth
  const meaning = isMeaningLevel(saved.meaning) ? saved.meaning : saved.embeddings === false ? 'off' : defaultMeaning(library)
  if (meaning !== 'off') return `meaning-${meaning}`
  const main = load().libraries.kb ?? {}
  return main.documents === false ? 'names' : main.ocr === false ? 'text' : 'ocr'
}

/** The settings a library built of a folder on this computer is indexed
 *  with: the main folder's threads, readers and speed of search by meaning
 *  (Settings, General, Indexing), and its own depth. */
export function builtLibrarySettings(library: string): IndexSettings {
  return { ...indexSettings('kb'), ...depthParts(depthOf(library)) }
}

/** The thread count a build uses. */
export function threadsFor(library = 'kb'): number {
  const t = indexSettings(library).threads
  return t && t > 0 ? Math.min(t, MAX_THREADS) : cpuCount()
}

/** A removed library's settings, so one added later under its name starts
 *  from the defaults. */
export async function forgetIndexSettings(library: string): Promise<void> {
  if (library === 'kb' || !load().libraries[library]) return
  const { [library]: _gone, ...rest } = load().libraries
  const all = { libraries: rest }
  await writeFile(all)
  cache = all
}

/** Through a temporary file renamed over the old one, so a reader in the
 *  other server never sees half a file. */
let tmpSeq = 0
async function writeFile(all: { libraries: Record<string, Saved> }): Promise<void> {
  // Written and renamed in one step, with a name of its own, so two saves
  // at once never rename each other's file.
  const tmp = `${FILE}.${process.pid}.${++tmpSeq}.tmp`
  fs.writeFileSync(tmp, JSON.stringify(all, null, 1))
  fs.renameSync(tmp, FILE)
  cacheStamp = stampOf()
}

/** Checked and saved; returns the settings now in force. */
export async function saveIndexSettings(library: string, body: Partial<Record<keyof IndexSettings | 'embeddings', unknown>>): Promise<IndexSettings> {
  const next: Saved = { ...(load().libraries[library] ?? {}) }
  if (body.threads !== undefined) {
    if (body.threads === null || body.threads === '' || body.threads === 0) next.threads = null
    else {
      const n = Number(body.threads)
      if (!Number.isInteger(n) || n < 1 || n > MAX_THREADS) throw new KbError(400, `threads: a whole number from 1 to ${MAX_THREADS}, or empty for one per core`)
      next.threads = n
    }
  }
  // The depth, or what an earlier client sends instead, moving the depth
  // to the nearest stop: a level of search by meaning, the on/off switch
  // before it, and the reader switches.
  let depth = depthOf(library)
  if (body.depth !== undefined) {
    if (!isIndexDepth(body.depth)) throw new KbError(400, `depth: ${INDEX_DEPTHS.join(', ')}`)
    depth = body.depth
  }
  for (const k of ['documents', 'ocr', 'embeddings'] as const) {
    if (body[k] !== undefined && typeof body[k] !== 'boolean') throw new KbError(400, `${k}: true or false`)
  }
  if (body.meaning !== undefined && !isMeaningLevel(body.meaning)) throw new KbError(400, 'meaning: off, documents, full or whole')
  if (body.depth === undefined) {
    if (body.documents !== undefined) depth = body.documents ? atLeast(depth, 'text') : 'names'
    if (body.ocr !== undefined) depth = body.ocr ? atLeast(depth, 'ocr') : atMost(depth, 'text')
    const meaning = body.meaning ?? (body.embeddings === undefined ? undefined : body.embeddings ? 'documents' : 'off')
    if (meaning !== undefined) depth = meaning === 'off' ? atMost(depth, 'ocr') : `meaning-${meaning as 'documents' | 'full' | 'whole'}`
  }
  if (depth !== depthOf(library) || body.depth !== undefined) {
    next.depth = depth
    delete next.meaning
    delete next.embeddings
    // A version before meaning-whole skips a depth it does not know and
    // reads `meaning`: full is the nearest stop it has.
    if (depth === 'meaning-whole') next.meaning = 'full'
  }
  for (const k of ['imageDescriptions', 'legacyOffice'] as const) {
    if (body[k] !== undefined) {
      if (typeof body[k] !== 'boolean') throw new KbError(400, `${k}: true or false`)
      next[k] = body[k] as boolean
    }
  }
  if (body.pdfReader !== undefined) {
    if (!['auto', 'pdftotext', 'pypdf'].includes(String(body.pdfReader))) throw new KbError(400, 'pdfReader: auto, pdftotext or pypdf')
    next.pdfReader = body.pdfReader as IndexSettings['pdfReader']
  }
  if (body.meaningSpeed !== undefined) {
    if (body.meaningSpeed !== 'standard' && body.meaningSpeed !== 'faster') throw new KbError(400, 'meaningSpeed: standard or faster')
    next.meaningSpeed = body.meaningSpeed
  }
  if (body.embedModel !== undefined) {
    if (body.embedModel === null) delete next.embedModel
    else {
      const name = String(body.embedModel).trim()
      if (name === '' || name.toLowerCase() === 'minilm') delete next.embedModel
      else {
        if (name.length > 200 || /[\x00-\x1f\x7f]/.test(name)) throw new KbError(400, 'embedModel: a model name, without control characters')
        // The search embeds its queries with the deployment's endpoint
        // models (STUDIO_EMBED_MODELS); a model not among them would be
        // embedded at index time and never matched, so it is refused.
        if (!embedPreviewOn()) throw new KbError(400, 'embedModel: the embedding endpoint is a feature preview that is off')
        const models = String(process.env.STUDIO_EMBED_MODELS ?? '').split(',').map((m) => m.trim()).filter(Boolean)
        if (!models.includes(name)) throw new KbError(400, `embedModel: "${name}" is not one of the deployment's embedding models (STUDIO_EMBED_MODELS)`)
        next.embedModel = name
      }
    }
  }
  const all = { libraries: { ...load().libraries, [library]: next } }
  await fsp.mkdir(path.dirname(FILE), { recursive: true })
  await writeFile(all)
  cache = all
  return indexSettings(library)
}
