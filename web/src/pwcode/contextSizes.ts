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

/** A model's size, as its row says it: the number, or that none is
 *  reported and what piko uses then. */
export function sizeCell(size: ContextSize | undefined): { said: string; note?: string } {
  return size ? { said: size.tokens.toLocaleString('en-US') } : { said: 'Not reported', note: `piko uses ${shortSaid(PIKO_DEFAULT_WINDOW)}` }
}

/** Who set a model's size, as its row says it. */
export function whoSaid(size: ContextSize | undefined): string {
  switch (size?.by) {
    case undefined: return ''
    case 'you': return 'You'
    case 'endpoint': return 'Its endpoint'
    default: return "You, in piko's file"
  }
}

/** Set by the person, here or in piko's file. */
export function setByHand(size: ContextSize | undefined): boolean {
  return size?.by === 'you' || size?.by === 'file'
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
 *  first. The size is the most a request may send: where the maker counts
 *  input and output together (GPT-5's 400,000), it is the input's part
 *  (272,000), since an endpoint refuses a chat past it before piko would
 *  compact. Ids in except have another size and are offered none. */
const FAMILIES: readonly { start: string; tokens: number; family: string; except?: readonly string[] }[] = [
  { start: 'gpt-4.1', tokens: 1_047_576, family: 'GPT-4.1' },
  { start: 'gpt-4o', tokens: 128_000, family: 'GPT-4o' },
  { start: 'gpt-5', tokens: 272_000, family: 'GPT-5', except: ['gpt-5-chat'] },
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
    if (id !== f.start && !id.startsWith(`${f.start}-`)) continue
    if (f.except?.some((x) => id === x || id.startsWith(`${x}-`))) return null
    return { tokens: f.tokens, family: f.family }
  }
  return null
}
