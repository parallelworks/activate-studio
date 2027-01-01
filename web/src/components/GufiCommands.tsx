import { useState, type ReactElement } from 'react'
import { CopyCodeBlock, Disclosure, formatBytes, useStrings } from '@parallelworks/ui'
import { shownResult, toolSummary, useChatConfig, type ChatMessage, type ToolCallPart, type ToolPresentation, type ToolRendererProps } from '@parallelworks/ui/ai'
import { useAppConfig } from '../config'
import { labelOfId } from '../libraryLabel'
import { buildOpenHash } from '../nav'
import { MODE_LABEL, findFor, foundBy, type HitKind } from '../foundBy'

/** A GUFI command the server ran, as a shell takes it, and how it ended
 *  (gufiTrace.ts). */
export interface GufiCommand {
  engine: 'gufi_query' | 'gufi_vt' | 'gufi_sqlite3'
  /** The cluster or host it ran on, for a library there. */
  site?: string
  /** How to reach it from a terminal (pw ssh, or ssh with its options). */
  shell?: string
  command: string
  ms?: number
  /** When it started, as an ISO time. */
  at?: string
  exit?: number
  /** Why it has no exit status: a signal, a time limit, a failed session. */
  failed?: string
  /** Its error output, less the expected lines; absent when not kept. */
  stderr?: string
  /** Only the end of the error output was kept. */
  stderrCut?: boolean
  /** Expected lines of error output: no text or vector table in a directory. */
  expected?: number
}

/** Where a command runs, as the lines above it say. */
export function where(c: GufiCommand): string {
  if (c.engine === 'gufi_vt') return 'gufi_vt over the libraries, on the Studio host'
  return c.site ? `on ${c.site}, after ${c.shell ?? `pw ssh ${c.site}`}` : 'on the Studio host'
}

/** Whether the server said how the command ended (a command shown before
 *  it runs, such as a saved query's, has nothing to say). */
const ran = (c: GufiCommand) => c.at !== undefined || c.exit !== undefined || c.failed !== undefined || c.stderr !== undefined

/** The line above a command: where, when, how long, how it ended. */
export function commandMeta(c: GufiCommand): string {
  const at = c.at ? new Date(c.at) : null
  return [
    where(c),
    at && !Number.isNaN(at.getTime()) ? `at ${at.toLocaleTimeString()}` : '',
    c.ms != null ? `${c.ms} ms` : '',
    c.exit !== undefined ? `exit ${c.exit}` : c.failed ? c.failed : '',
  ].filter(Boolean).join(', ')
}

// A blob literal in the SQL, as written or inside a shell's single quotes.
const BLOB = /\bX('\\''|')([0-9a-fA-F]{64,})\1/g

/**
 * A command as the page shows it, which is not always what it runs: a search
 * by meaning carries its query vector as a hex literal, thousands of
 * characters in each statement, and a shell writes every quote inside a
 * statement as '\''. The vector is cut to its first bytes with a marker and
 * the quotes read as SQL. Copy and the command log have the command itself.
 */
export function shownCommand(command: string): { text: string; vectors: number; quotes: boolean } {
  let vectors = 0
  const cut = command.replace(BLOB, (_, q: string, hex: string) => {
    vectors++
    const what = hex.length % 8 === 0 ? `${hex.length / 8}-value query vector` : `${hex.length / 2}-byte value`
    return `X${q}${hex.slice(0, 8)}…${q} (${what})`
  })
  const text = cut.replaceAll(`'\\''`, `'`)
  return { text, vectors, quotes: text.length !== cut.length }
}

/** The line that says what the page changed, or null where it changed nothing. */
export function shownNote(commands: string[]): string | null {
  const shown = commands.map(shownCommand)
  const vectors = shown.some(s => s.vectors), quotes = shown.some(s => s.quotes)
  if (vectors) return `Query vectors are shortened on screen${quotes ? ' and shell quote escapes left out' : ''}. Copy has the full command.`
  return quotes ? 'Shell quote escapes are left out on screen. Copy has the command as it runs.' : null
}

const lines = (n: number, what = 'line') => `${n} ${what}${n === 1 ? '' : 's'}`

/** The toggle's words for a command's error output. The expected lines
 *  ("no such table" in a folder without text or vectors, which a search
 *  statement reads in every folder) are left out. */
export function errorsLabel(c: GufiCommand): string | null {
  if (!c.stderr) return null
  return `Error output: ${lines(c.stderr.split('\n').length)}`
}

/** A command's error output, as it came, less the expected lines. */
function CommandErrors({ c }: { c: GufiCommand }): ReactElement | null {
  if (!ran(c)) return null
  if (c.stderr === undefined) return <div className="gufi-cmd-errors-none muted">Its error output is not kept.</div>
  const label = errorsLabel(c)
  if (!label) return <div className="gufi-cmd-errors-none muted">{c.expected ? 'No errors.' : 'No error output.'}</div>
  return (
    <Disclosure className="gufi-cmd-errors" summaryClassName="gufi-cmd-errors-summary" summary={label}>
      {c.stderrCut && <p className="gufi-cmd-errors-note muted">Only the end of its error output is kept.</p>}
      <pre className="gufi-stderr">{c.stderr}</pre>
    </Disclosure>
  )
}

/** The GUFI commands behind a search, a query or a chat tool call,
 *  collapsed, each ready to copy and run where it says, with its error
 *  output a click away. */
export function GufiCommands({ commands }: { commands?: GufiCommand[] }): ReactElement | null {
  if (!commands?.length) return null
  const note = shownNote(commands.map(c => c.command))
  return (
    <Disclosure
      className="gufi-cmds"
      summaryClassName="gufi-cmds-summary"
      panelClassName="gufi-cmds-panel"
      summary={`GUFI ${commands.length === 1 ? 'command' : `commands (${commands.length})`}`}
    >
      {commands.map((c, i) => (
        <div key={i} className="gufi-cmd">
          <div className="muted">{commandMeta(c)}</div>
          <CopyCodeBlock text={c.command} label="GUFI command">{shownCommand(c.command).text}</CopyCodeBlock>
          <CommandErrors c={c} />
        </div>
      ))}
      {note && <p className="gufi-cmds-note muted">{note}</p>}
    </Disclosure>
  )
}

/** The folder listing a list_kb_dir call returned (the server's
 *  FolderListing), its entries cut at 200 of total. */
export interface FolderListing {
  /** Absent for the main folder. */
  library?: string
  total: number
  entries: { path: string; dir?: true; size?: number }[]
}

/** The files a search_kb call found (the server's SearchHits). */
export interface SearchHits {
  entries: {
    path: string
    /** Absent for the main folder. */
    library?: string
    kinds?: HitKind[]
    snippet?: string
    /** The file's passages after the snippet, where several were asked for. */
    passages?: string[]
  }[]
}

// The commands a chat tool call ran, the folder it listed and the files it
// found, as its result arrived on the stream (adapter.ts); a stored
// conversation carries them on the call itself.
const streamed = new Map<string, GufiCommand[]>()
const streamedListings = new Map<string, FolderListing>()
const streamedHits = new Map<string, SearchHits>()

function remember<T>(map: Map<string, T>, callId: string, value: T): void {
  map.set(callId, value)
  // A long session keeps the latest calls' only.
  if (map.size > 200) map.delete(map.keys().next().value!)
}

export const rememberToolCommands = (callId: string, commands: GufiCommand[]): void => remember(streamed, callId, commands)
export const rememberToolListing = (callId: string, listing: FolderListing): void => remember(streamedListings, callId, listing)
export const rememberToolHits = (callId: string, hits: SearchHits): void => remember(streamedHits, callId, hits)

/** A listed folder's entries: folders, then files that open in the viewer. */
function ToolListing({ listing }: { listing: FolderListing }): ReactElement {
  const more = listing.total - listing.entries.length
  return (
    <ul className="gufi-listing">
      {listing.entries.map(e => {
        const name = e.path.slice(e.path.lastIndexOf('/') + 1)
        return (
          <li key={e.path} title={e.path}>
            {e.dir
              ? <span className="gufi-listing-dir">{name}/</span>
              : <a href={buildOpenHash({ kind: 'file', target: e.path, ...(listing.library ? { lib: listing.library } : {}) })}>{name}</a>}
            {e.size != null && <span className="muted"> {formatBytes(e.size)}</span>}
          </li>
        )
      })}
      {more > 0 && <li className="muted">and {more.toLocaleString()} more</li>}
    </ul>
  )
}

/** The words a search call looked for, for the find bar of a file it
 *  found by its words. */
function searchedWords(args: string): string {
  try {
    const a = JSON.parse(args || '{}') as { query?: unknown; text?: unknown }
    return String(a.query || a.text || '')
  } catch {
    return ''
  }
}

/** What a search call found: each file, which opens in the viewer, how it
 *  was found, its library by name and its folder, and the passage that
 *  matched; where the search gave several of a file, the others folded
 *  under it. */
function ToolHits({ hits, words, more = 0 }: { hits: SearchHits; words: string; more?: number }): ReactElement {
  const cfg = useAppConfig()
  return (
    <ol className="gufi-hits">
      {hits.entries.map(h => {
        const cut = h.path.lastIndexOf('/')
        const kinds = h.kinds ?? []
        const q = findFor({ kinds }, words)
        return (
          <li key={`${h.library ?? ''}:${h.path}`}>
            <a href={buildOpenHash({ kind: 'file', target: h.path, ...(q ? { q } : {}), ...(h.library ? { lib: h.library } : {}) })} title={h.path}>
              {h.path.slice(cut + 1)}
            </a>
            {kinds.length > 0 && <span className="muted" title={foundBy({ kinds })}> · {kinds.map(k => MODE_LABEL[k] ?? k).join(', ')}</span>}
            {(cut > 0 || h.library) && (
              <div className="gufi-hit-where muted">{[h.library && labelOfId(h.library, cfg.libraries, cfg.signIn), cut > 0 ? h.path.slice(0, cut) : ''].filter(Boolean).join(': ')}</div>
            )}
            {h.snippet && <div className="gufi-hit-snippet">{h.snippet}</div>}
            {h.snippet && !!h.passages?.length && (
              <details className="gufi-hit-more">
                <summary>{h.passages.length === 1 ? '1 more passage' : `${h.passages.length} more passages`}</summary>
                <ol className="gufi-hit-passages" start={2}>
                  {h.passages.map((p, i) => <li key={i} className="gufi-hit-snippet">{p}</li>)}
                </ol>
              </details>
            )}
          </li>
        )
      })}
      {more > 0 && <li className="muted">and {more.toLocaleString()} more</li>}
    </ol>
  )
}

/** The chat tools that run GUFI: their blocks show its commands. */
export const GUFI_TOOLS = ['search_kb', 'query_corpus', 'list_kb_dir', 'read_kb_file']

/**
 * Drawn in a GUFI tool's row when it is opened: its result summary, which
 * the row shows itself until then, the folder a listing call listed, the
 * files a search found, and the commands the call ran. The model
 * never sees the commands; the server sends them to the person who asked,
 * and only to them.
 */
export function GufiToolCommands({ part }: ToolRendererProps): ReactElement | null {
  const { strings } = useChatConfig()
  const stored = part as ToolCallPart & { gufi?: GufiCommand[]; listing?: FolderListing; hits?: SearchHits }
  const commands = stored.gufi ?? streamed.get(part.id)
  const listing = stored.listing ?? streamedListings.get(part.id)
  const hits = stored.hits ?? streamedHits.get(part.id)
  const summary = part.status === 'running' ? strings.agentTranscript.running
    : part.status === 'ok' || part.status === 'error' ? toolSummary(part.name, part.args, part.result ?? '', part.status === 'error', { strings: strings.tools }) : ''
  if (!summary && !commands?.length && !listing?.entries.length && !hits?.entries.length) return null
  return (
    <div className="gufi-tool">
      {summary && <span className="gufi-tool-summary">{summary}</span>}
      {listing && listing.entries.length > 0 && <ToolListing listing={listing} />}
      {hits && hits.entries.length > 0 && <ToolHits hits={hits} words={searchedWords(part.args)} />}
      <GufiCommands commands={commands} />
    </div>
  )
}

/** A tool's own name, as the Studio's loop calls it or piko calls the
 *  Studio's tools (mcp__studio__show_in_viewer). */
const bareName = (name: string) => name.replace(/^mcp__[^_]+(?:[-_][^_]+)*?__/, '')

/** The prefixes of the Studio's tools as piko calls them: its entry is
 *  "studio", or "studio-relay" for a Studio reached over a relay
 *  (toolsrelay.go, toolPrefixes). */
const STUDIO_TOOLS = ['mcp__studio__', 'mcp__studio-relay__']

/** The Studio tool a piko call is of, by its name, or ''. */
function studioTool(name: string): string {
  const prefix = STUDIO_TOOLS.find(p => name.startsWith(p))
  return prefix ? name.slice(prefix.length) : ''
}

/** What the block of each tool's answer may hold (mcprow.go, rowBlock). */
const BLOCK_KEYS: Record<string, string[]> = {
  search_kb: ['summary', 'hits'],
  list_kb_dir: ['summary', 'library'],
  read_kb_file: ['summary'],
  query_corpus: ['summary'],
}

/** The row's block of a Studio tool's answer to piko: its summary, the
 *  library a listing listed, and the files a search found, as many as fit
 *  with how many more. */
export interface StudioBlock {
  summary: string
  library?: string
  hits?: SearchHits & { more?: number }
}

/** pw's note after an answer it cut (over 50 KB it keeps the head and the
 *  tail, the block in it, with "... N bytes omitted ..." between them), as
 *  pw 8.6 writes it. */
const PW_CUT = /\n\n\.\.\. output truncated to \d+KB \.\.\.\n\nFull output saved to: [^\n]+\nUse ReadFile with offset\/limit to inspect it\.$/

const HIT_KINDS = new Set<string>(['fts', 'name', 'path', 'vector'])
const isRecord = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v)
const onlyKeys = (o: Record<string, unknown>, keys: string[]) => Object.keys(o).every(k => keys.includes(k))
const isWord = (v: unknown): v is string => typeof v === 'string' && v !== ''

/**
 * A piko call of a Studio tool, split into the text its model read and the
 * block the Studio's tool server gave for its row (server-go/internal/chat/
 * mcprow.go): pw appends a tool's structuredContent to its text as one
 * compact JSON object after a blank line, and keeps that as the call's
 * result. Taken only where the text's last part is an object of exactly the
 * block's shape for that tool, or the last before pw's note on an answer it
 * cut (PW_CUT); otherwise undefined, and the row is as it was before the
 * Studio gave one.
 */
export function studioBlock(name: string, result: string): { text: string; block: StudioBlock } | undefined {
  const keys = BLOCK_KEYS[studioTool(name)]
  const cut = PW_CUT.exec(result)
  const whole = cut ? result.slice(0, cut.index) : result
  // Compact JSON has no line break, so the block is all after the last
  // blank line.
  const at = whole.lastIndexOf('\n\n')
  if (!keys || at < 0) return undefined
  const tail = whole.slice(at + 2)
  if (!tail.startsWith('{') || !tail.endsWith('}')) return undefined
  let v: unknown
  try { v = JSON.parse(tail) } catch { return undefined }
  if (!isRecord(v) || !onlyKeys(v, keys) || !isWord(v.summary)) return undefined
  if ('library' in v && !isWord(v.library)) return undefined
  if ('hits' in v) {
    const h = v.hits
    if (!isRecord(h) || !onlyKeys(h, ['entries', 'more']) || !Array.isArray(h.entries) || h.entries.length === 0) return undefined
    if ('more' in h && !(typeof h.more === 'number' && Number.isInteger(h.more) && h.more > 0)) return undefined
    for (const e of h.entries as unknown[]) {
      if (!isRecord(e) || !onlyKeys(e, ['path', 'library', 'kinds']) || !isWord(e.path)) return undefined
      if ('library' in e && !isWord(e.library)) return undefined
      if ('kinds' in e && !(Array.isArray(e.kinds) && e.kinds.length > 0 && e.kinds.every(k => typeof k === 'string' && HIT_KINDS.has(k)))) return undefined
    }
  }
  return { text: whole.slice(0, at) + (cut ? cut[0] : ''), block: v as unknown as StudioBlock }
}

const LISTED_DIR = /^d (.+)\/$/
const LISTED_FILE = /^- (.+) \((\d+)b\)$/
/** The most entries a listing's row draws, as the Studio's (ListedMax). */
const LISTED_MAX = 200

/**
 * The folder a list_kb_dir answer lists, read from its text, which is the
 * listing (searchtools.go, toolListKBDir): a line "d path/" for a folder and
 * "- path (12b)" for a file, then, each after a blank line, the Studio's
 * notes and the links to cite. Only where every line
 * reads so and there are as many as the block's summary counts; else
 * undefined, and the row opens on the text.
 */
export function listedFolder(text: string, block: StudioBlock): FolderListing | undefined {
  const total = /^(\d+) entries$/.exec(block.summary)
  if (!total) return undefined
  const n = Number(total[1])
  // The listing is the text up to its first blank line: the Studio's notes
  // and the links to cite come after it, each a paragraph of its own.
  const body = text.split('\n\n')[0]
  if (n === 0 || body === '(empty)') return undefined
  const lines = body.split('\n')
  if (lines.length !== n) return undefined
  const entries: FolderListing['entries'] = []
  for (const line of lines) {
    const dir = LISTED_DIR.exec(line)
    const file = dir ? null : LISTED_FILE.exec(line)
    if (dir) entries.push({ path: dir[1], dir: true })
    else if (file) entries.push({ path: file[1], size: Number(file[2]) })
    else return undefined
  }
  return { ...(block.library ? { library: block.library } : {}), total: n, entries: entries.slice(0, LISTED_MAX) }
}

/** The lines of a result shown before "more lines", as the package's. */
const TEXT_LINES = 12

/** A call's text, as the package shows a result: its first lines, with
 *  the rest a click away. */
function ToolText({ part, text }: { part: ToolCallPart; text: string }): ReactElement {
  const { strings } = useChatConfig()
  const { common } = useStrings()
  const [all, setAll] = useState(false)
  const shown = shownResult(part.name, part.args, text, strings.tools)
  if (shown.trim() === '') return <div className="text-xs theme-muted-text">{strings.agentTranscript.noOutput}</div>
  const lines = shown.replace(/\n+$/, '').split('\n')
  const kept = all ? lines : lines.slice(0, TEXT_LINES)
  return (
    <div className="space-y-1">
      <pre className="overflow-x-auto rounded-md border theme-border p-2 font-mono text-xs leading-5 whitespace-pre">{kept.join('\n')}</pre>
      {lines.length > kept.length && <button type="button" onClick={() => setAll(true)} className="text-xs text-(--theme-link) hover:underline">{strings.agentTranscript.moreLines(lines.length - kept.length)}</button>}
      {all && lines.length > TEXT_LINES && <button type="button" onClick={() => setAll(false)} className="text-xs text-(--theme-link) hover:underline">{common.showLess}</button>}
    </div>
  )
}


/**
 * Drawn in the row of a piko call of a Studio tool when it is opened: with
 * the Studio's block, its summary, the files a search found or the folder a
 * listing listed, each file opening in the viewer, and then the text the
 * model read without the block; without one, the text, as the row was.
 */
export function PikoStudioTool({ part }: ToolRendererProps): ReactElement {
  const split = part.status === 'running' ? undefined : studioBlock(part.name, part.result ?? '')
  if (!split) return <ToolText part={part} text={part.result ?? ''} />
  const { text, block } = split
  const listing = studioTool(part.name) === 'list_kb_dir' ? listedFolder(text, block) : undefined
  return (
    <div className="gufi-tool">
      <span className="gufi-tool-summary">{block.summary}</span>
      {listing && <ToolListing listing={listing} />}
      {block.hits && <ToolHits hits={block.hits} words={searchedWords(part.args)} more={block.hits.more} />}
      <ToolText part={part} text={text} />
    </div>
  )
}

export const GUFI_TOOL_RENDERERS = Object.fromEntries([
  ...GUFI_TOOLS.map(n => [n, GufiToolCommands]),
  ...STUDIO_TOOLS.flatMap(p => GUFI_TOOLS.map(n => [p + n, PikoStudioTool])),
])

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** How each GUFI tool's calls read, one and folded together. A call still
 *  running reads in the present ("Searching for ..."), one finished in the
 *  past. */
const WORDS: Record<string, { label: (a: Record<string, unknown>, running: boolean) => string; rollup: (n: number) => string; tried: (n: number) => string }> = {
  search_kb: {
    label: (a, running) => { const q = a.query || a.text || a.name; const verb = running ? 'Searching' : 'Searched'; return q ? `${verb} for ${String(q)}` : verb },
    rollup: n => `ran ${count(n, 'search', 'searches')}`,
    tried: n => `tried ${count(n, 'search', 'searches')}`,
  },
  query_corpus: {
    label: (a, running) => { const verb = running ? 'Querying the index' : 'Queried the index'; return a.canned ? `${verb}: ${String(a.canned)}` : verb },
    rollup: n => `ran ${count(n, 'index query', 'index queries')}`,
    tried: n => `tried ${count(n, 'index query', 'index queries')}`,
  },
  list_kb_dir: {
    label: (a, running) => `${running ? 'Listing' : 'Listed'} ${a.path ? String(a.path) : 'the top folder'}`,
    rollup: n => `listed ${count(n, 'folder', 'folders')}`,
    tried: n => `tried to list ${count(n, 'folder', 'folders')}`,
  },
  read_kb_file: {
    label: (a, running) => (a.path ? `${running ? 'Reading' : 'Read'} ${String(a.path)}` : running ? 'Reading a file' : 'Read a file'),
    rollup: n => `read ${count(n, 'file', 'files')}`,
    tried: n => `tried to read ${count(n, 'file', 'files')}`,
  },
  // Its own words, so a running call is not its raw arguments.
  show_in_viewer: {
    label: (a, running) => {
      const target = String(a.target ?? '')
      if (a.kind === 'workflow_dag') return `${running ? 'Opening' : 'Opened'} the ${target || 'workflow'} diagram`
      const name = target.split('/').filter(Boolean).pop()
      return `${running ? 'Opening' : 'Opened'} ${name || 'a file'}`
    },
    rollup: n => `opened ${count(n, 'file', 'files')}`,
    tried: n => `looked for ${count(n, 'file', 'files')}`,
  },
}

/**
 * What the server says of a file show_in_viewer did not show, in either
 * form a finished call's part has it: the Studio's loop keeps the tool's
 * summary, piko the whole answer written for the model. Anything else was
 * shown, whatever words a shown file's summary has (and those of chats from
 * before). The forms are what the server stores
 * (web/test/fixtures/show-in-viewer-parts.json, written by a Go test).
 */
const NOT_SHOWN = /^(?:not found|could not be checked|outside this chat's scope|error|in \d+ libraries, nothing shown)$|^(?:Not found in |Could not check |Not searched: |Tool error: )| is in more than one of this chat's libraries/

/** Whether a finished show_in_viewer call showed its file, and the words
 *  after its row: the Studio's summary as it is, and for piko's whole
 *  answer the kind of view it gives, or its first clause when nothing was
 *  shown. */
function viewerOutcome(part: ToolCallPart): { shown: boolean; summary: string } {
  const result = part.result ?? ''
  const first = result.split('\n')[0]
  // piko's calls of the tool are named for the Studio's server, and their
  // answer is the whole text: a file shown has its markdown in it.
  const piko = part.name !== 'show_in_viewer'
  const shown = part.status !== 'error' && !NOT_SHOWN.test(first) && (!piko || !result || result.includes(']('))
  if (!piko) return { shown, summary: first.trim() }
  if (!shown) return { shown, summary: first.split(/[;:]/)[0].trim() }
  const view = /\]\(\/api\/kb\/pdf-page\?/.test(result) ? 'page 1'
    : /\]\(\/api\/kb\/raw\?/.test(result) ? 'image'
    : /\]\(\/\?embed=model&/.test(result) ? '3D model'
    : /\]\(\/\?embed=dag&/.test(result) ? 'diagram'
    : 'link only'
  return { shown, summary: view }
}

/** A call's arguments, which are partial while they stream. */
function argsOf(json: string): Record<string, unknown> {
  try { const v = JSON.parse(json) as unknown; return v && typeof v === 'object' ? v as Record<string, unknown> : {} } catch { return {} }
}

/** The n calls of one tool a folded row counts, from its first on. The row
 *  gives only that call, its message and n. */
function callsFrom(part: ToolCallPart, message: ChatMessage | undefined, n: number): ToolCallPart[] {
  const parts = message?.parts ?? []
  const at = parts.findIndex(p => p.kind === 'tool_call' && p.id === part.id)
  if (at < 0) return [part]
  return parts.slice(at).filter((p): p is ToolCallPart => p.kind === 'tool_call' && p.name === part.name).slice(0, n)
}

/**
 * A GUFI tool's call in the transcript. With a presentation the package keeps
 * the drawing above inside the call's row, so a finished call folds into the
 * "Ran N tools" row like any other; without one a drawn call stays out of it,
 * and a reply's calls made a long list. Only a finished call folds: a running
 * one and a failed one keep their own rows.
 */
export function gufiToolPresentation(part: ToolCallPart, message?: ChatMessage): ToolPresentation | undefined {
  // piko's calls of the Studio's tools are named for their server, and
  // read as the Studio's own ("Searched for pdf", not "Called studio 1
  // time"); another server's tool of the same name keeps piko's row.
  const bare = bareName(part.name)
  const name = WORDS[part.name] ? part.name
    : bare === 'show_in_viewer' || (STUDIO_TOOLS.some((p) => part.name.startsWith(p)) && WORDS[bare]) ? bare : ''
  const words = WORDS[name]
  if (!words) return undefined
  const running = part.status === 'running'
  let label = words.label(argsOf(part.args), running)
  // A piko call's row has the Studio's summary where its answer has the
  // block.
  const block = name !== part.name && !running ? studioBlock(part.name, part.result ?? '')?.block : undefined
  let summary = name === 'show_in_viewer' ? '' : block?.summary ?? toolSummary(part.name, part.args, part.result ?? '', false)
  if (name === 'show_in_viewer' && !running) {
    const viewer = viewerOutcome(part)
    summary = viewer.summary
    if (!viewer.shown) {
      label = label.replace(/^Opened /, 'Looked for ')
    }
  }
  // A row of n calls says what was done of them; how many failed is said
  // after it. Where none went through, it says only what was tried.
  const rollup = (n: number) => {
    const failed = callsFrom(part, message, n).filter(p => name === 'show_in_viewer' ? p.status !== 'running' && !viewerOutcome(p).shown : p.status === 'error').length
    return failed >= n ? words.tried(n) : words.rollup(n - failed)
  }
  return {
    label,
    summary,
    rollup,
    group: n => { const s = rollup(n); return s.charAt(0).toUpperCase() + s.slice(1) },
  }
}
