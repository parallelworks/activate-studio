/**
 * A reply on an endpoint's model that failed because the endpoint does not
 * serve that model (taken off its list, renamed): the chat says so first,
 * with the endpoint's answer as it came under Details. Told as the Studio
 * tells it for the chat's record (server-go pikoinstall/modelgone.go),
 * from the same answers.
 */

const PREFIX = 'inference-server/'

/** The entry and the model of an endpoint's model id
 *  (inference-server/<entry>/<model>); empty for one of no endpoint. */
export function modelOf(id: string | null | undefined): { entry: string; model: string } {
  if (!id?.startsWith(PREFIX)) return { entry: '', model: '' }
  const rest = id.slice(PREFIX.length)
  const i = rest.indexOf('/')
  if (i <= 0 || i === rest.length - 1) return { entry: '', model: '' }
  return { entry: rest.slice(0, i), model: rest.slice(i + 1) }
}

/** The HTTP status piko's error names: "API error 404 Not Found: {...}",
 *  as pw v8.6.0 says it, or a status written out. */
const STATUS = /\b(?:API error|status(?: code)?|HTTP)[ :=]*([1-5]\d\d)\b/i

/** A message that says a model was not found, in the words of the servers
 *  piko is used with (the test has each). */
const NOT_FOUND = /\bmodel\b.*?\b(?:not found|does not exist|doesn't exist|not exist)\b|\bmodel[_ ]not[_ ]found\b|\binvalid model name\b|\bunknown model\b|\bno such model\b/i

/** The first JSON object in text, '' where there is none whole. */
function objectIn(text: string): string {
  const start = text.indexOf('{')
  if (start < 0) return ''
  let depth = 0
  let inString = false
  for (let i = start; i < text.length; i++) {
    const c = text[i]
    if (inString) {
      if (c === '\\') i++
      else if (c === '"') inString = false
    } else if (c === '"') inString = true
    else if (c === '{') depth++
    else if (c === '}' && --depth === 0) return text.slice(start, i + 1)
  }
  return ''
}

const str = (v: unknown): string => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '')

/** The status, and the message and code of the endpoint's JSON piko's
 *  error carries: {"message", "code"} (vLLM before v0.10.1), {"error":
 *  {"message", "code"}} (vLLM, OpenAI, Ollama, llama.cpp's server,
 *  LiteLLM), {"error": "..."} or {"detail": "..."}. */
export function answerOf(text: string): { status: number; message: string; code: string } {
  const status = Number(STATUS.exec(text)?.[1] ?? 0)
  let body: Record<string, unknown> | null = null
  try { body = JSON.parse(objectIn(text) || 'null') as Record<string, unknown> | null } catch { body = null }
  if (!body || typeof body !== 'object') return { status, message: '', code: '' }
  let message = str(body.message)
  let code = str(body.code)
  const e = body.error
  if (e && typeof e === 'object') {
    const o = e as Record<string, unknown>
    message = str(o.message) || message
    code = str(o.code) || code
  } else if (typeof e === 'string') message ||= e
  message ||= str(body.detail)
  return { status, message, code }
}

const PART = /[A-Za-z0-9\-_./:]/

/** Whether message names model as a word of its own, not inside a longer
 *  name; a sentence's full stop after it ends it. */
export function namesModel(message: string, model: string): boolean {
  if (!model) return false
  for (let from = 0; ;) {
    const i = message.indexOf(model, from)
    if (i < 0) return false
    const end = i + model.length
    const before = i === 0 || !PART.test(message[i - 1]!)
    const after = end === message.length || !PART.test(message[end]!) || (message[end] === '.' && (end + 1 === message.length || message[end + 1] === ' '))
    if (before && after) return true
    from = i + 1
  }
}

/** What piko adds to an endpoint's message for an answer of 404 or 502
 *  whose body it reads (piko 0.9.0 in pw v8.3.0 to piko 0.17.0 in pw
 *  v8.6.0): the message alone then, with no status and no JSON. vLLM
 *  since v0.10.1, Ollama and OpenAI answer a model they do not serve so.
 *  It names a command this chat does not have (pikoinstall.pikoAdvice). */
const PIKO_ADVICE = '. Fix the connection, or pick another model with `/model`'

/** text without what piko added to the endpoint's message: the endpoint's
 *  answer, for Details (pikoinstall.AsAnswered). */
export function asAnswered(text: string): string {
  const t = text.trim()
  return t.endsWith(PIKO_ADVICE) ? t.slice(0, -PIKO_ADVICE.length) : t
}

const escaped = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/** Whether message, an endpoint's message without its status or JSON, is
 *  one of the servers' own sentences for a model it does not serve,
 *  naming model: vLLM's and OpenAI's "The model `x` does not exist",
 *  Ollama's and llama.cpp's "model 'x' not found", LiteLLM's "Invalid
 *  model name passed in model=x" (pikoinstall.saysGone). Any other
 *  sentence, one naming another model, or one that says a model was not
 *  found without naming it, is not. */
export function saysGone(message: string, model: string): boolean {
  if (!model) return false
  const q = escaped(model)
  return new RegExp(`\\bmodel \`${q}\` does not exist\\b|\\bmodel '${q}' not found\\b|\\bmodel "${q}" not found\\b|\\binvalid model name passed in model=${q}(?:$|[\\s,;]|\\.(?:$|\\s))`, 'i').test(message)
}

/**
 * Whether text, piko's error for a reply on model (its name on the
 * endpoint), is the endpoint saying it does not serve that model. A 404
 * whose message names the model or says a model was not found: vLLM's
 * "The model `x` does not exist.", Ollama's "model 'x' not found",
 * OpenAI's code model_not_found. A 400 with code model_not_found, or whose
 * message both names the model and says it was not found: llama.cpp's
 * server in router mode and LiteLLM's proxy answer 400 with code 400. A
 * 404 for anything else (a wrong path in the address) is not.
 */
export function modelGone(text: string, model: string): boolean {
  const { status, message, code } = answerOf(text)
  if (!message) return saysGone(asAnswered(text), model)
  if (status === 404) return code === 'model_not_found' || namesModel(message, model) || NOT_FOUND.test(message)
  if (status === 400) return code === 'model_not_found' || (namesModel(message, model) && NOT_FOUND.test(message))
  return false
}

/** The name an answer gives the model it did not find, quoted as the
 *  servers quote it (`x`, 'x', "x", model=x); '' where it names none. */
export function modelNamedIn(text: string): string {
  const message = answerOf(text).message || asAnswered(text)
  const m = /`([^`]+)`|'([^']+)'|"([^"]+)"|\bmodel=([^\s,;]+?)(?:\.(?:\s|$)|[\s,;]|$)/.exec(message)
  return m ? (m[1] ?? m[2] ?? m[3] ?? m[4] ?? '') : ''
}

/** What the chat says first for a reply on model of entry that the
 *  endpoint does not serve (pikoinstall.ModelGoneSaid); with the entry
 *  not known, its endpoint, unnamed. */
export const modelGoneSaid = (model: string, entry: string) =>
  `${model || 'The model'} is no longer served by ${entry || 'its endpoint'}. Pick another model under the message box, then send your message again.`

/** The second line where the entry's list of models is fixed and the page
 *  cannot tell who made it, or how its key is kept (pikoinstall.FixedNotKnown). */
export const FIXED_NOT_KNOWN = 'Its model list is fixed; change it where the endpoint was added.'

/** The same for the Studio's own entry (pikoinstall.FixedOurs). */
export const FIXED_OURS = 'Its model list is fixed by Model names under Settings, Accounts, OpenAI-compatible endpoint, Advanced: change it there, and piko is given the new list.'

/** How an entry's fixed list of models is changed (pikoinstall.FixedList,
 *  from GET /api/piko/models). */
export interface FixedList { ours?: boolean; notKnown?: boolean; name?: string; add?: string; models?: string[]; asks?: boolean }

/** The second line for a reply on model gone, which the entry's list keeps
 *  no more: the Studio's place, or piko's commands to make the entry again
 *  with the models that stay and a new one (pikoinstall.FixedList.Line);
 *  '' for a list read from the endpoint. */
export function fixedLine(f: FixedList | undefined, gone: string): string {
  if (!f) return ''
  if (f.ours) return FIXED_OURS
  if (f.notKnown || !f.name || !f.add) return FIXED_NOT_KNOWN
  const stay = (f.models ?? []).filter(m => m !== gone).map(m => ` --model ${quoted(m)}`).join('')
  const asks = f.asks ? ' piko asks for its key again as it adds it: have the key at hand before the remove.' : ''
  return `Its model list is fixed in piko's entry. To change it, run pw piko inference-servers remove ${quoted(f.name)}, then ${f.add}${stay} --model <model> (one --model for each model to add).${asks}`
}

/** s as a shell word (pikoinstall's quoted). */
function quoted(s: string): string {
  return s && /^[A-Za-z0-9\-_./:=@%+,]+$/.test(s) ? s : `'${s.replaceAll("'", "'\\''")}'`
}

/** The mark of a chat's endpoint model that its endpoint's list, read just
 *  now, does not have, after its name in the message box. */
export const NOT_OFFERED = 'not offered now'

/** What the page knows of a failed reply's model. reply: the model it was
 *  on (an inference-server id), '' where that is not known; now: the
 *  session's model now; fixed: how the reply's entry's fixed list is
 *  changed, where it is fixed. */
export interface GoneContext { reply: string; now?: string | null | undefined; fixed?: FixedList | undefined }

/** The words of a failed reply's error where the endpoint does not serve
 *  its model, undefined where it is not that: the sentence, and the
 *  entry's line where its list is fixed. Named by the reply's own model
 *  and entry; where those are not known, the model the answer names (else
 *  the session's), and no entry. */
export function goneWords(text: string, ctx: GoneContext | undefined): { said: string; fixed: string; model: string; entry: string } | undefined {
  if (!ctx) return undefined
  if (ctx.reply) {
    const { entry, model } = modelOf(ctx.reply)
    if (!entry || !modelGone(text, model)) return undefined
    return { said: modelGoneSaid(model, entry), fixed: fixedLine(ctx.fixed, model), model, entry }
  }
  const model = modelNamedIn(text) || modelOf(ctx.now).model
  if (!modelGone(text, model)) return undefined
  return { said: modelGoneSaid(model, ''), fixed: '', model, entry: '' }
}

/** The summary of the endpoint's answer under the card. */
export const DETAILS = 'Details'

/** The parts the session view draws for such an error: the card with the
 *  sentence, the entry's line under it where its list is fixed, and what
 *  the endpoint answered under Details, as it came. */
export function goneParts(text: string, words: { said: string; fixed: string }): ({ kind: 'error' | 'notice'; text: string; detail?: string })[] {
  const fence = '`'.repeat(Math.max(3, ...[...text.matchAll(/`+/g)].map(m => m[0].length + 1)))
  return [
    { kind: 'error', text: words.said },
    ...(words.fixed ? [{ kind: 'notice' as const, text: words.fixed }] : []),
    { kind: 'notice', text: DETAILS, detail: `${fence}\n${asAnswered(text)}\n${fence}` },
  ]
}

/** The model of each piko reply the chat's record keeps ("piko · <id>"),
 *  by the id piko's view gives the reply: "a:" and the id piko gave the
 *  message it answers (pikoMessage). */
export function replyModelsOf(messages: readonly unknown[] | undefined): ReadonlyMap<string, string> {
  type Stored = { id?: unknown; role?: unknown; parentId?: unknown; model?: unknown; pikoMessage?: unknown }
  const byParent = new Map<string, string>()
  for (const x of (messages ?? []) as Stored[]) {
    if (x?.role === 'assistant' && typeof x.parentId === 'string' && typeof x.model === 'string' && x.model.startsWith('piko · ')) byParent.set(x.parentId, x.model.slice('piko · '.length))
  }
  const out = new Map<string, string>()
  for (const x of (messages ?? []) as Stored[]) {
    const model = typeof x?.id === 'string' ? byParent.get(x.id) : undefined
    if (x?.role === 'user' && typeof x.pikoMessage === 'string' && x.pikoMessage && model) out.set(`a:${x.pikoMessage}`, model)
  }
  return out
}
