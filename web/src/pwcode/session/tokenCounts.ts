import { useLayoutEffect, useState, useSyncExternalStore } from 'react'
import type { PwCodeContextUsage, PwCodeSubagentUsage } from '@parallelworks/piko'

/**
 * A pw code session's tokens, as the terminal's pw code counts them, for the
 * status panel's Tokens card and, on a phone, the chip over the message box.
 *
 * pw code reports them in three places. The session's stored record (its
 * listing row and detail) has the totals, so a session that ran before the
 * Studio opened shows what it spent. Each "state" frame on its feed has the
 * totals as they stand, each subagent's own, and the terminal's status line
 * ("15.2K/200.0K ctx · ~$0.0421"), the only place the context in use and the
 * model's window are given. The subagents' listing has each one's own too.
 * The totals count the subagents' tokens, so the main conversation's are the
 * totals less theirs. pw code reports no cache reads or writes on any of them.
 */

export interface TokenCounts {
  input: number
  output: number
}

/** The context in use against the model's window, from the status line. */
export interface ContextUse {
  used: number
  /** Unknown until pw code has resolved the model's window. */
  limit: number | null
  /** As the line writes them, such as "15.2K" and "~200.0K". */
  usedText: string
  limitText: string | null
}

export interface SubagentTokens extends TokenCounts {
  id: string
  /** What it was asked, or its type. */
  name: string
  /** Its latest request's input, cached tokens included: its context. */
  context: number
}

export interface SessionTokens {
  /** The session's, subagents included. */
  total: TokenCounts
  /** The main conversation's own. */
  main: TokenCounts
  subagents: SubagentTokens[]
  /** Null until a state frame has said it: a session read from its record. */
  context: ContextUse | null
}

/** The fields of a session's stored record or a state frame read here. */
interface Counted {
  inputTokens?: number
  outputTokens?: number
}

export interface SessionTokensInput {
  /** The latest state frame (the conversation's `liveState`). */
  live?: (Counted & { usageStatusLine?: string; subagentUsage?: Record<string, PwCodeSubagentUsage> }) | null
  /** The session's stored record: its listing row or its detail. */
  stored?: ReadonlyArray<Counted | null | undefined>
  /** The session's subagents as its machine lists them. */
  subagents?: ReadonlyArray<{ id: string; agentType?: string; description?: string; usage?: PwCodeSubagentUsage }>
  /** The context in use as the session's record gives it (piko 0.14.0 and
   *  later), so an idle session says it before its next reply. */
  context?: PwCodeContextUsage | undefined
}

const n = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? v : 0)

const UNIT: Record<string, number> = { '': 1, K: 1_000, M: 1_000_000 }
const AMOUNT = /^~?(\d+(?:\.\d+)?)([KM]?)$/

function amount(text: string): number | null {
  const m = AMOUNT.exec(text)
  return m ? Math.round(Number(m[1]) * UNIT[m[2]!]!) : null
}

/** The context part of pw code's status line, `<used>[/<window>] ctx`,
 *  either amount `~` when estimated; null for a line without it. */
export function parseContextLine(line: string | undefined | null): ContextUse | null {
  const m = /(~?[\d.]+[KM]?)(?:\/(~?[\d.]+[KM]?))? ctx\b/.exec(line ?? '')
  if (!m) return null
  const used = amount(m[1]!)
  if (used === null) return null
  const limit = m[2] ? amount(m[2]) : null
  return { used, limit: limit && limit > 0 ? limit : null, usedText: m[1]!, limitText: limit ? m[2]! : null }
}

/** An amount as pw code's status line writes it: 812, 30.5K, 1.0M, with
 *  `~` when estimated. */
function amountText(v: number, estimated: boolean | undefined): string {
  const t = v >= 1_000_000 ? `${(v / 1_000_000).toFixed(1)}M` : v >= 1_000 ? `${(v / 1_000).toFixed(1)}K` : String(v)
  return estimated ? `~${t}` : t
}

/** The record's context in use as the status line would say it; null without one. */
export function recordContext(c: PwCodeContextUsage | undefined): ContextUse | null {
  if (!c || !(c.tokens > 0)) return null
  const limit = c.limit > 0 ? c.limit : null
  return { used: c.tokens, limit, usedText: amountText(c.tokens, c.tokensEstimated), limitText: limit ? amountText(limit, c.limitEstimated) : null }
}

/** The session's tokens from what pw code has reported of them. Totals only
 *  grow within a session, so each is the larger of the live and the stored
 *  count: a state frame from before the record was last read, or a record
 *  read before the latest frame, does not take the count back. */
export function sessionTokens({ live, stored = [], subagents = [], context }: SessionTokensInput): SessionTokens {
  const counted = [live, ...stored]
  const total = {
    input: Math.max(0, ...counted.map(c => n(c?.inputTokens))),
    output: Math.max(0, ...counted.map(c => n(c?.outputTokens))),
  }
  // Each subagent's own: the feed's latest, which the listing trails.
  const byId = new Map<string, SubagentTokens>()
  for (const s of subagents) {
    const used = live?.subagentUsage?.[s.id] ?? s.usage
    byId.set(s.id, {
      id: s.id,
      name: s.description || s.agentType || s.id,
      input: n(used?.inputTokens),
      output: n(used?.outputTokens),
      context: n(used?.latestInputTokens),
    })
  }
  // One the listing does not have yet, or no longer has, still counts.
  for (const [id, used] of Object.entries(live?.subagentUsage ?? {})) {
    if (byId.has(id)) continue
    byId.set(id, { id, name: id, input: n(used.inputTokens), output: n(used.outputTokens), context: n(used.latestInputTokens) })
  }
  const subs = [...byId.values()].filter(s => s.input || s.output)
  const theirs = subs.reduce((a, s) => ({ input: a.input + s.input, output: a.output + s.output }), { input: 0, output: 0 })
  // A total stored before a subagent's latest count arrived is raised to it.
  total.input = Math.max(total.input, theirs.input)
  total.output = Math.max(total.output, theirs.output)
  return {
    total,
    main: { input: total.input - theirs.input, output: total.output - theirs.output },
    subagents: subs,
    // The status line when a frame brings one, the latest; else the record's.
    context: parseContextLine(live?.usageStatusLine) ?? recordContext(context),
  }
}

/** A count as the panel writes it: thousands separated. */
export const tokenCount = (v: number): string => v.toLocaleString()

/** The context in use as a share of the window, rounded; null without one. */
export function contextShare(c: ContextUse | null): number | null {
  return c?.limit ? Math.min(100, Math.round((c.used / c.limit) * 100)) : null
}

// ---- the open session's, for the status panel ----

interface Shown { tokens: SessionTokens; pane: () => HTMLElement | null }
const shown = new Map<string, Shown>()
const subs = new Set<() => void>()
let version = 0
const emit = () => { version++; for (const fn of subs) fn() }

/** A session view says what its session has spent; `pane` is the element it
 *  draws in, so the panel follows the one on screen when several are kept. */
export function showSessionTokens(key: string, tokens: SessionTokens, pane: () => HTMLElement | null): void {
  shown.set(key, { tokens, pane })
  emit()
}

export function hideSessionTokens(key: string): void {
  if (shown.delete(key)) emit()
}

// The chat page, while another page shows, is kept drawn but invisible
// (styles.css, .view.hidden.view-chat), so visibility counts as well as display.
function onScreen(el: HTMLElement | null): boolean {
  if (!el?.isConnected || getComputedStyle(el).visibility === 'hidden') return false
  if (typeof el.checkVisibility === 'function') return el.checkVisibility({ visibilityProperty: true })
  return el.offsetParent !== null || el.getClientRects().length > 0
}

/** The tokens of the session view on screen; null when none is. `view` is
 *  the page on screen: a page hidden or shown by a change of it is hidden
 *  or shown once it is drawn, so the answer is read again then. */
export function useShownSessionTokens(view: string): SessionTokens | null {
  useSyncExternalStore(fn => { subs.add(fn); return () => { subs.delete(fn) } }, () => version)
  const [, redraw] = useState(0)
  useLayoutEffect(() => { redraw(x => x + 1) }, [view])
  let last: SessionTokens | null = null
  for (const s of shown.values()) if (onScreen(s.pane())) last = s.tokens
  return last
}

/** Tests start from nothing. */
export function resetShownSessionTokens(): void { shown.clear(); emit() }
