import type { ReactElement } from 'react'
import { CopyCodeBlock, Disclosure, formatBytes } from '@parallelworks/ui'
import { toolSummary, useChatConfig, type ToolCallPart, type ToolPresentation, type ToolRendererProps } from '@parallelworks/ui/ai'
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
 *  was found, its folder and the passage that matched. */
function ToolHits({ hits, words }: { hits: SearchHits; words: string }): ReactElement {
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
              <div className="gufi-hit-where muted">{[h.library, cut > 0 ? h.path.slice(0, cut) : ''].filter(Boolean).join(': ')}</div>
            )}
            {h.snippet && <div className="gufi-hit-snippet">{h.snippet}</div>}
          </li>
        )
      })}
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

export const GUFI_TOOL_RENDERERS = Object.fromEntries(GUFI_TOOLS.map(n => [n, GufiToolCommands]))

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** How each GUFI tool's calls read, one and folded together. A call still
 *  running reads in the present ("Searching for ..."), one finished in the
 *  past. */
const WORDS: Record<string, { label: (a: Record<string, unknown>, running: boolean) => string; rollup: (n: number) => string }> = {
  search_kb: {
    label: (a, running) => { const q = a.query || a.text || a.name; const verb = running ? 'Searching' : 'Searched'; return q ? `${verb} for ${String(q)}` : verb },
    rollup: n => `ran ${count(n, 'search', 'searches')}`,
  },
  query_corpus: {
    label: (a, running) => { const verb = running ? 'Querying the index' : 'Queried the index'; return a.canned ? `${verb}: ${String(a.canned)}` : verb },
    rollup: n => `ran ${count(n, 'index query', 'index queries')}`,
  },
  list_kb_dir: {
    label: (a, running) => `${running ? 'Listing' : 'Listed'} ${a.path ? String(a.path) : 'the top folder'}`,
    rollup: n => `listed ${count(n, 'folder', 'folders')}`,
  },
  read_kb_file: {
    label: (a, running) => (a.path ? `${running ? 'Reading' : 'Read'} ${String(a.path)}` : running ? 'Reading a file' : 'Read a file'),
    rollup: n => `read ${count(n, 'file', 'files')}`,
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

/** A tool's own name, as the Studio's loop calls it or piko calls the
 *  Studio's tools (mcp__studio__show_in_viewer). */
const bareName = (name: string) => name.replace(/^mcp__[^_]+(?:[-_][^_]+)*?__/, '')

/** The prefixes of the Studio's tools as piko calls them: its entry is
 *  "studio", or "studio-relay" for a Studio reached over a relay
 *  (toolsrelay.go, toolPrefixes). */
const STUDIO_TOOLS = ['mcp__studio__', 'mcp__studio-relay__']

/** A call's arguments, which are partial while they stream. */
function argsOf(json: string): Record<string, unknown> {
  try { const v = JSON.parse(json) as unknown; return v && typeof v === 'object' ? v as Record<string, unknown> : {} } catch { return {} }
}

/**
 * A GUFI tool's call in the transcript. With a presentation the package keeps
 * the drawing above inside the call's row, so a finished call folds into the
 * "Ran N tools" row like any other; without one a drawn call stays out of it,
 * and a reply's calls made a long list. Only a finished call folds: a running
 * one and a failed one keep their own rows.
 */
export function gufiToolPresentation(part: ToolCallPart): ToolPresentation | undefined {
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
  let rollup = words.rollup
  let summary = name === 'show_in_viewer' ? '' : toolSummary(part.name, part.args, part.result ?? '', false)
  if (name === 'show_in_viewer' && !running) {
    const viewer = viewerOutcome(part)
    summary = viewer.summary
    if (!viewer.shown) {
      label = label.replace(/^Opened /, 'Looked for ')
      rollup = n => `looked for ${count(n, 'file', 'files')}`
    }
  }
  return {
    label,
    summary,
    rollup,
    group: n => { const s = rollup(n); return s.charAt(0).toUpperCase() + s.slice(1) },
  }
}
