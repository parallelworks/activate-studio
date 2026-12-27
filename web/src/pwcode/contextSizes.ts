/**
 * A model's context size (its window, in tokens) in an entry of piko's
 * list (server-go pikoinstall/sizes.go): how a page says it, reads one
 * typed, and the size a model's maker publishes for its family, offered as
 * a suggestion and never shown as the model's own.
 */

/** Who set a size: "you" in Settings, piko; "endpoint" where its endpoint's
 *  list gave it; "file" where the person put it in piko's file. */
export interface ContextSize { tokens: number; by: 'you' | 'endpoint' | 'file' }

/** What piko takes for a model it is given no size for. */
export const PIKO_DEFAULT_WINDOW = 128_000

/** The largest size the Studio takes (pikoinstall MaxWindow). */
export const MAX_WINDOW = 100_000_000

export function tokensSaid(n: number): string {
  return `${n.toLocaleString('en-US')} tokens`
}

/** 128000 as 128k, 1000000 as 1M, else the number. */
export function shortSaid(n: number): string {
  if (n >= 1_000_000 && n % 1_000_000 === 0) return `${n / 1_000_000}M`
  if (n >= 1_000 && n % 1_000 === 0) return `${n / 1_000}k`
  return n.toLocaleString('en-US')
}

/** The line a model's size reads, as its entry has it. */
export function sizeSaid(size: ContextSize | undefined): string {
  if (!size) return `Not reported, piko uses ${shortSaid(PIKO_DEFAULT_WINDOW)}.`
  switch (size.by) {
    case 'you': return `${tokensSaid(size.tokens)}, set by you.`
    case 'endpoint': return `${tokensSaid(size.tokens)}, as its endpoint reports.`
    default: return `${tokensSaid(size.tokens)}, set by you in piko's file.`
  }
}

/** A size typed: 1000000, 1,000,000, 1M or 128k. null where it is not one
 *  from 1 to MAX_WINDOW. */
export function parseSize(text: string): number | null {
  const t = text.trim().replace(/[,_\s]/g, '').toLowerCase()
  const m = /^(\d+(?:\.\d+)?)([km]?)$/.exec(t)
  if (!m) return null
  const n = Math.round(Number(m[1]) * (m[2] === 'm' ? 1_000_000 : m[2] === 'k' ? 1_000 : 1))
  return Number.isInteger(n) && n >= 1 && n <= MAX_WINDOW ? n : null
}

/** Families whose maker publishes one context size for them, by the start
 *  of a model's id (after any provider's prefix), the more particular
 *  first. */
const FAMILIES: readonly { start: string; tokens: number; family: string }[] = [
  { start: 'gpt-4.1', tokens: 1_047_576, family: 'GPT-4.1' },
  { start: 'gpt-4o', tokens: 128_000, family: 'GPT-4o' },
  { start: 'gpt-5', tokens: 400_000, family: 'GPT-5' },
  { start: 'o3', tokens: 200_000, family: 'o3' },
  { start: 'o4-mini', tokens: 200_000, family: 'o4-mini' },
  { start: 'gemini-1.5-pro', tokens: 2_097_152, family: 'Gemini 1.5 Pro' },
  { start: 'gemini-1.5-flash', tokens: 1_048_576, family: 'Gemini 1.5 Flash' },
  { start: 'gemini-2.0-flash', tokens: 1_048_576, family: 'Gemini 2.0 Flash' },
  { start: 'gemini-2.5-pro', tokens: 1_048_576, family: 'Gemini 2.5 Pro' },
  { start: 'gemini-2.5-flash', tokens: 1_048_576, family: 'Gemini 2.5 Flash' },
]

/** The size published for model's family, where its id plainly names one:
 *  a suggestion, since a gateway may serve it with less. */
export function suggestedSize(model: string): { tokens: number; family: string } | null {
  const id = model.toLowerCase().split('/').pop() ?? ''
  for (const f of FAMILIES) {
    if (id === f.start || id.startsWith(`${f.start}-`)) return { tokens: f.tokens, family: f.family }
  }
  return null
}
