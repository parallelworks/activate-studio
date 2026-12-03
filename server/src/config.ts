import path from 'node:path'
import fs from 'node:fs'
import os from 'node:os'
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

// fileURLToPath, not URL.pathname: the macOS app lives under "ACTIVATE Studio.app",
// and a pathname keeps the space percent-encoded.
export const PROJECT_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
export const KB_ROOT = process.env.KB_ROOT ?? ((): string => {
  // Deployments always set KB_ROOT; the fallback is for someone running from
  // a clone on their own machine, where /data is a Linux server convention
  // that does not exist and cannot be created without root. A directory
  // beside the code works everywhere and is seeded on first start.
  const server = '/data/knowledge-base'
  if (fs.existsSync(server)) return server
  return path.join(PROJECT_ROOT, 'knowledge-base')
})()
export const INDEX_BASE = process.env.INDEX_BASE ?? path.join(PROJECT_ROOT, 'index')
/** Where the index and its caches are kept: STUDIO_INDEX_DIR (Settings,
 *  Indexing sets it on the macOS app), else INDEX_BASE. Settings,
 *  conversations and the rest of the Studio's own state stay in INDEX_BASE. */
export const INDEX_DIR = process.env.STUDIO_INDEX_DIR || INDEX_BASE
// gufi_dir2index mirrors the source tree under INDEX_DIR/gufi/<basename of KB_ROOT>
export const GUFI_INDEX = path.join(INDEX_DIR, 'gufi', path.basename(KB_ROOT))
export const EXTRACT_CACHE = path.join(INDEX_DIR, 'extract')
/** Embeddings by the hash of the text embedded, so unchanged text is never
 *  embedded twice (indexer/embed.py). */
export const EMBED_CACHE = path.join(INDEX_DIR, 'embed-cache.db')
/** The semantic map of the main folder, made from its embeddings (semanticMap.ts). */
export const SEMANTIC_MAP_DIR = path.join(INDEX_DIR, 'semantic-map')
/** Where findGufiBin looks besides the environment, for tests to replace. */
export interface GufiSearch {
  projectRoot: string
  cwd: string
  /** The directory holding gufi_query on PATH, or null. */
  onPath: () => string | null
  /** The usual install locations, in order. */
  prefixes: string[]
}

function gufiOnPath(): string | null {
  try {
    const found = execFileSync('sh', ['-c', 'command -v gufi_query'], { encoding: 'utf8' }).trim()
    return found ? path.dirname(found) : null
  } catch { return null /* not on PATH */ }
}

/** The container image's /opt/gufi, then GUFI's macOS package, which
 *  installs to /usr/local for all users or ~/usr/local for one. */
export const GUFI_PREFIXES = ['/opt/gufi/bin', '/usr/local/bin', path.join(os.homedir(), 'usr', 'local', 'bin')]

/** GUFI binaries: GUFI_BIN first; then a GUFI bundled with the app (the
 *  macOS app's launcher sets STUDIO_GUFI_PREFIX); installs near the app
 *  (the deploy workflows place gufi-install beside the app directory, and
 *  a source checkout may carry one at the repo root or the current
 *  directory); PATH; then the usual prefixes. Each candidate counts only
 *  where gufi_query exists; with none, /opt/gufi/bin as before. */
export function findGufiBin(env: NodeJS.ProcessEnv = process.env, search: Partial<GufiSearch> = {}): string {
  if (env.GUFI_BIN) return env.GUFI_BIN
  const projectRoot = search.projectRoot ?? PROJECT_ROOT
  const cwd = search.cwd ?? process.cwd()
  const has = (dir: string) => fs.existsSync(path.join(dir, 'gufi_query'))
  const first = [
    ...(env.STUDIO_GUFI_PREFIX ? [path.join(env.STUDIO_GUFI_PREFIX, 'bin')] : []),
    path.join(projectRoot, 'gufi-install', 'bin'),
    path.join(projectRoot, '..', 'gufi-install', 'bin'),
    path.join(cwd, 'gufi-install', 'bin'),
  ]
  for (const c of first) if (has(c)) return c
  const found = (search.onPath ?? gufiOnPath)()
  if (found) return found
  for (const c of search.prefixes ?? GUFI_PREFIXES) if (has(c)) return c
  return '/opt/gufi/bin'
}

export const GUFI_BIN = findGufiBin()

/** GUFI's libraries, beside its bin directory. */
export const gufiLibDir = (bin: string) => path.join(path.dirname(bin), 'lib')
export const GUFI_LIB = gufiLibDir(GUFI_BIN)

/** gufi_vt as a module another SQLite can load (gufi_sqlite3 carries it
 *  already): gufi_vt.so on Linux, gufi_vt.dylib on macOS. */
export const gufiVtModule = (lib: string, platform: NodeJS.Platform = process.platform) =>
  path.join(lib, platform === 'darwin' ? 'gufi_vt.dylib' : 'gufi_vt.so')
export const GUFI_VT_MODULE = gufiVtModule(GUFI_LIB)

/**
 * The variable that puts GUFI's lib directory on the loader's path. On
 * macOS it is the fallback path: DYLD_LIBRARY_PATH made every GUFI process
 * about 40 ms slower to start, and the fallback path finds the same
 * libraries for a package that needs them.
 */
export const libraryPathVar = (platform: NodeJS.Platform = process.platform) =>
  platform === 'darwin' ? 'DYLD_FALLBACK_LIBRARY_PATH' : 'LD_LIBRARY_PATH'

/** dyld's fallback path when DYLD_FALLBACK_LIBRARY_PATH is unset. */
const DARWIN_FALLBACK = '/usr/local/lib:/usr/lib'

/**
 * The environment for a program that runs GUFI. Every GUFI tool gets
 * GUFI_BIN, GUFI_BIN first on PATH (gufi_vt runs gufi_query by name), and
 * GUFI's lib directory first on the loader's path, which an unrelinked
 * macOS package needs (DYLD_FALLBACK_LIBRARY_PATH) and a Linux install already has
 * through its rpath, so there it changes nothing. A system lib directory
 * is never added, since the loader searches it anyway.
 *
 * The indexer scripts (Python) get GUFI_BIN alone, `libraries: false`: a
 * loader path that reaches GUFI's own sqlite breaks Python's sqlite3
 * module (deploy/app.def). They reach GUFI only through gufi_sqlite3,
 * which the macOS app's copy runs without help (deploy/mac/macho_relink.py)
 * and a Linux install through its rpath.
 */
export function gufiEnvFor(
  bin: string,
  base: NodeJS.ProcessEnv,
  extra: Record<string, string> = {},
  opts: { libraries?: boolean; platform?: NodeJS.Platform } = {},
): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...base, ...extra, GUFI_BIN: bin }
  if (opts.libraries === false) return env
  env.PATH = [bin, base.PATH].filter(Boolean).join(path.delimiter)
  const lib = gufiLibDir(bin)
  const system = ['/lib', '/usr/lib'].includes(lib)
  if (!system && fs.existsSync(lib)) {
    const platform = opts.platform ?? process.platform
    const v = libraryPathVar(platform)
    const rest = base[v] || (platform === 'darwin' ? DARWIN_FALLBACK : undefined)
    env[v] = [lib, rest].filter(Boolean).join(path.delimiter)
  }
  return env
}

/** gufiEnvFor this server's GUFI and environment: for GUFI's tools. */
export const gufiEnv = (extra: Record<string, string> = {}) => gufiEnvFor(GUFI_BIN, process.env, extra)
/** The same for the indexer scripts: GUFI_BIN, and no loader path. */
export const indexerEnv = (extra: Record<string, string> = {}) =>
  gufiEnvFor(GUFI_BIN, process.env, extra, { libraries: false })

export const PORT = Number(process.env.PORT ?? 4080)
export const HOST = process.env.HOST ?? '0.0.0.0'

// Any OpenAI-compatible backend works; the ACTIVATE gateway is the default.
/** Indexer scripts use 3.10+ syntax; some clusters still default python3
 *  to 3.9, so prefer PYTHON_BIN, then the newest versioned interpreter on
 *  PATH, then plain python3. */
export const PYTHON_BIN = (() => {
  const explicit = process.env.PYTHON_BIN
  if (explicit) return explicit
  for (const cand of ['python3.13', 'python3.12', 'python3.11', 'python3.10', 'python3']) {
    try {
      const v = execFileSync(cand, ['-c', 'import sys; print(sys.version_info >= (3, 10))'], { encoding: 'utf8' }).trim()
      if (v === 'True') return cand
    } catch { /* try the next one */ }
  }
  return 'python3'
})()

/** The pw CLI's credential store: PW_CREDENTIALS_DIR, as the CLI reads it,
 *  else ~/.config/pw. */
export function pwCredentialsFile(): string {
  const dir = process.env.PW_CREDENTIALS_DIR || path.join(os.homedir(), '.config', 'pw')
  return path.join(dir, 'credentials')
}

/** The gateway on a platform host. */
export const gatewayFor = (server: string) => `https://${server}/api/openai/v1`

/** The pw CLI's active context (PW_CONTEXT, then currentIdentity in its
 *  credential store) names the platform host the user is actually working
 *  against, so it decides the default gateway; env overrides still win.
 *  This is the value at startup; access.ts moves it when another context
 *  is chosen in Model access. */
function cliContextGateway(): string | null {
  try {
    const data = JSON.parse(fs.readFileSync(pwCredentialsFile(), 'utf8'))
    const name = process.env.PW_CONTEXT || data.currentIdentity
    const server = data.identities?.[name]?.server
    return server ? gatewayFor(server) : null
  } catch {
    return null
  }
}

/** True when the environment names the gateway, which no context choice overrides. */
export const GATEWAY_FROM_ENV = !!(process.env.PW_GATEWAY_URL ?? process.env.OPENAI_BASE_URL)
/** The model gateway, and through its host, the platform. A live binding:
 *  importers read the current value at each use, so choosing another pw CLI
 *  context moves every caller at once. */
export let GATEWAY_BASE = (process.env.PW_GATEWAY_URL ?? process.env.OPENAI_BASE_URL ?? cliContextGateway() ?? 'https://activate.parallel.works/api/openai/v1').replace(/\/$/, '')
/** Point the gateway at another base; a gateway set in the environment stays. */
export function setGatewayBase(url: string): void {
  if (GATEWAY_FROM_ENV || !url) return
  GATEWAY_BASE = url.replace(/\/$/, '')
}
export const PW_API_KEY = process.env.PW_API_KEY ?? process.env.OPENAI_API_KEY ?? ''

// Directory names never entered when browsing, indexing, or searching.
export const EXCLUDE_DIRS = new Set([
  '.git', 'node_modules', '.venv', 'venv', '__pycache__', 'dist', 'build',
  '.cache', '.pytest_cache', 'screenshots', '.ipynb_checkpoints',
])
// What compilers leave beside the sources, not listed.
export const EXCLUDE_FILE_SUFFIXES = ['.pyc', '.so', '.o']

export const TEXT_SUFFIXES = new Set([
  '.md', '.txt', '.py', '.sh', '.yaml', '.yml', '.json', '.csv', '.tsv', '.xml',
  '.html', '.css', '.js', '.ts', '.tsx', '.svg', '.toml', '.cfg', '.ini', '.def', '.mjs', '.sql',
  '.log', '.conf', '.env', '.service',
])
export const EXTRACTED_SUFFIXES = new Set(['.pdf', '.docx', '.pptx', '.xlsx', '.doc', '.ppt', '.xls', '.odt', '.odp', '.ods'])
export const IMAGE_SUFFIXES = new Set(['.png', '.jpg', '.jpeg', '.gif', '.webp'])
export const MODEL_SUFFIXES = new Set(['.stl', '.step', '.stp'])

export const MAX_PREVIEW_BYTES = 512 * 1024
export const MAX_TOOL_ITERATIONS = 24

/**
 * Where the pw CLI lives. A container deployment has one only if the
 * binary was bound in, and it is bound at an absolute path rather than
 * placed on PATH, so every caller has to be told where to look (PW_CLI).
 * A Studio started outside a terminal, as the macOS app's background server
 * is, has a short PATH, so a CLI installed where only the person's shell
 * looks would not be found: after PW_CLI (a path there is taken as it is,
 * found or not) come the location chosen under Settings, Model access, then
 * PATH, then the folders the CLI is commonly installed in. A live binding, found again by findPwCli, so installing the
 * CLI or choosing its location needs no restart. Bare "pw" when there is
 * none, which fails with ENOENT as it always has.
 */
export let PW_CLI = 'pw'
export type PwCliSource = 'env' | 'chosen' | 'path' | 'common' | 'none'
export let PW_CLI_SOURCE: PwCliSource = 'none'

/** Where a location chosen in Model access is kept. */
export const PW_CLI_CHOICE_FILE = path.join(INDEX_BASE, 'pw-cli.json')

/** Folders the pw CLI is commonly installed in, looked in after PATH. */
export function pwCliCommonDirs(): string[] {
  const home = os.homedir()
  return [path.join(home, '.local', 'bin'), path.join(home, 'bin'), path.join(home, 'pw'), '/opt/homebrew/bin', '/usr/local/bin', '/usr/bin']
}

function runnableFile(f: string): boolean {
  try { fs.accessSync(f, fs.constants.X_OK); return fs.statSync(f).isFile() } catch { return false }
}

/** The location chosen in Model access, or null. */
export function chosenPwCli(): string | null {
  try {
    const p = (JSON.parse(fs.readFileSync(PW_CLI_CHOICE_FILE, 'utf8')) as { path?: unknown }).path
    return typeof p === 'string' && p ? p : null
  } catch { return null }
}

/** Look for the pw CLI again and point PW_CLI at it. */
export function findPwCli(): { path: string | null; source: PwCliSource } {
  const found = (p: string, source: PwCliSource) => { PW_CLI = p; PW_CLI_SOURCE = source; return { path: p, source } }
  const env = process.env.PW_CLI
  if (env && env.includes('/')) {
    // A path the deployment set is the CLI it means, found or not.
    if (runnableFile(env)) return found(env, 'env')
    PW_CLI = env
    PW_CLI_SOURCE = 'none'
    return { path: null, source: 'none' }
  } else if (env) {
    for (const d of (process.env.PATH ?? '').split(path.delimiter)) if (d && runnableFile(path.join(d, env))) return found(path.join(d, env), 'env')
  }
  const chosen = chosenPwCli()
  if (chosen && runnableFile(chosen)) return found(chosen, 'chosen')
  for (const d of (process.env.PATH ?? '').split(path.delimiter)) if (d && runnableFile(path.join(d, 'pw'))) return found(path.join(d, 'pw'), 'path')
  for (const d of pwCliCommonDirs()) if (runnableFile(path.join(d, 'pw'))) return found(path.join(d, 'pw'), 'common')
  PW_CLI = env || 'pw'
  PW_CLI_SOURCE = 'none'
  return { path: null, source: 'none' }
}
findPwCli()

/** Keep a location for the pw CLI, or forget it (null); returns what is found then. */
export function choosePwCli(p: string | null): { path: string | null; source: PwCliSource } {
  if (p === null) fs.rmSync(PW_CLI_CHOICE_FILE, { force: true })
  else {
    if (!path.isAbsolute(p)) throw new Error('The location has to be a full path, such as /Users/me/bin/pw.')
    if (!runnableFile(p)) throw new Error(`There is no program at ${p}, or it cannot be run.`)
    fs.mkdirSync(path.dirname(PW_CLI_CHOICE_FILE), { recursive: true })
    fs.writeFileSync(PW_CLI_CHOICE_FILE, JSON.stringify({ path: p }))
  }
  return findPwCli()
}

/**
 * A model served beside this deployment, on the same node: an OpenAI-
 * compatible base URL reachable over the loopback interface.
 *
 * This is deliberately separate from the gateway rather than a
 * replacement for it. Pointing the whole deployment at the local serve
 * makes that model the only one anybody can pick, which hides the
 * platform's provider models; listing both means a private model on the
 * node and the platform providers appear in one picker and either can be
 * called in the same conversation.
 */
export const SIDECAR_BASE = (process.env.SIDECAR_MODEL_URL ?? '').replace(/\/$/, '')
export const SIDECAR_KEY = process.env.SIDECAR_MODEL_KEY || 'local'

/**
 * The platform endpoint this deployment registered its own model under,
 * when it registered one. Knowing the name lets the picker drop the
 * gateway's copy of that model precisely, rather than by matching model
 * names and risking the removal of an identically named model served by
 * somebody else's session.
 */
export const SIDECAR_ENDPOINT = process.env.SIDECAR_ENDPOINT || ''

/** True when a failure is the CLI being absent rather than a command that
 *  ran and failed, which the assistant should report differently. */
export function isMissingCli(err: unknown): boolean {
  return (err as NodeJS.ErrnoException)?.code === 'ENOENT'
}

export const NO_CLI_MESSAGE =
  'The Studio cannot find the pw CLI, so platform actions (workflows, clusters, status) cannot run from here. '
  + 'Install it, or choose where it is under Settings, Model access, pw CLI; in a container, bind the CLI and its credentials in, or set PW_CLI to its path.'

/** Whether GUFI is here and the main folder has an index. */
export function gufiAvailable(): boolean {
  return gufiIndexAvailable(GUFI_INDEX)
}

/** Whether GUFI is here and an index on this computer is there: what any
 *  library's own index needs, the main folder's or not. */
export function gufiIndexAvailable(indexRoot: string): boolean {
  return gufiInstalled() && fs.existsSync(indexRoot)
}

/** Whether gufi_query is here at all. A library other than the main folder
 *  needs this and its own index, never the main folder's. */
export function gufiInstalled(): boolean {
  try {
    return fs.existsSync(path.join(GUFI_BIN, 'gufi_query'))
  } catch {
    return false
  }
}
