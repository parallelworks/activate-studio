/**
 * An endpoint whose protocol is "anthropic" speaks Anthropic's Messages API.
 * The Studio still builds every request as a chat completion and reads every
 * answer as one: modelFetch turns a POST to .../chat/completions into a POST
 * to .../messages and the answer back into a chat completion (streamed or
 * not, as asked), so the turn parser, the tool loop and the /v1 proxy stay
 * as they are. Anthropic's own OpenAI-compatible endpoint would do without
 * any of this, but it has no prompt caching and returns no thinking.
 *
 * What the conversion adds over a plain mapping:
 *   - cache breakpoints on the system prompt (or the tools) and on the last
 *     message, so each turn of a chat reads the turns before it from cache;
 *   - thinking blocks, returned in a thinking_blocks field beside the
 *     message and sent back unchanged with the assistant turn that made
 *     them, as Claude requires within a tool loop;
 *   - retries for what one model takes and another refuses (thinking,
 *     effort, sampling, a forced tool, an output cap above the model's), and
 *     for thinking blocks the API no longer accepts. What a model refused is
 *     remembered for it until the Studio restarts.
 *
 * server-go/internal/llm/anthropic.go is the same conversion.
 */
import { createHash } from 'node:crypto'
import type { EndpointOptions } from '../credentials.js'

/** The anthropic-version header sent when the endpoint's own headers name none. */
export const ANTHROPIC_VERSION = '2023-06-01'
/** The output cap when the request names none: the Messages API requires one. */
const MAX_TOKENS = 32000
/** The least output cap sent with thinking, which counts against it. */
const MIN_TOKENS = 1024

export const isAnthropic = (e?: EndpointOptions | null): boolean => e?.protocol === 'anthropic'

type Block = Record<string, unknown>
interface AMessage { role: 'user' | 'assistant'; content: Block[] }
interface ATool { name: string; description?: string; input_schema: unknown; cache_control?: { type: 'ephemeral' } }
interface AToolChoice { type: string; name?: string; disable_parallel_tool_use?: boolean }
interface ARequest {
  model: string
  max_tokens: number
  system?: Block[]
  messages: AMessage[]
  tools?: ATool[]
  tool_choice?: AToolChoice
  thinking?: { type: string; display?: string }
  output_config?: { effort: string }
  stop_sequences?: string[]
  temperature?: number
  top_p?: number
  stream: true
}

/** What a model at an endpoint refused before. */
interface Quirks {
  noThinking?: boolean; noEffort?: boolean; noSampling?: boolean; noCache?: boolean; maxTokens?: number
  /** Bit i set for EFFORTS[i] refused (xhigh, max). */
  refusedEffort?: number
}
const quirks = new Map<string, Quirks>()
/** Bounds what is remembered; past it the memory starts again. */
const MAX_QUIRKS = 512

/** Thinking blocks come back from the API as they were sent, and are marked
 *  so the conversion tells them from blocks it builds. */
const RAW = Symbol('raw thinking block')
type RawBlock = Block & { [RAW]: true }
const isRaw = (b: Block): b is RawBlock => (b as RawBlock)[RAW] === true

const textBlock = (text: string): Block => ({ type: 'text', text })

function imageSource(url: string): Block | null {
  const m = /^data:([^;,]+);base64,(.*)$/s.exec(url)
  if (m) return { type: 'base64', media_type: m[1], data: m[2] }
  if (/^https?:\/\//.test(url)) return { type: 'url', url }
  return null
}

/** A chat message's content as text and image blocks. Blank text is left
 *  out: the API refuses it. */
function contentParts(content: unknown): Block[] {
  if (content === null || content === undefined) return []
  if (typeof content === 'string') return content.trim() ? [textBlock(content)] : []
  if (!Array.isArray(content)) return [textBlock(JSON.stringify(content))]
  const out: Block[] = []
  for (const p of content as { type?: string; text?: unknown; image_url?: { url?: string } }[]) {
    if (p?.image_url?.url) {
      const source = imageSource(p.image_url.url)
      if (source) out.push({ type: 'image', source })
    } else if (typeof p?.text === 'string' && p.text.trim()) {
      out.push(textBlock(p.text))
    }
  }
  return out
}

const joinedText = (blocks: Block[]): string =>
  blocks.filter(b => b.type === 'text').map(b => String(b.text)).join('\n')

/** A call's arguments as the tool_use input: an object, else {}. */
function toolInput(args: unknown): unknown {
  const t = String(args ?? '').trim()
  if (t.startsWith('{')) { try { return JSON.parse(t) } catch { /* not JSON */ } }
  return {}
}

/** output_config.effort's values, lowest first. Models differ in the ones above high they take. */
const EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max']
/** One retry for each thing relax can take out of a request (thinking and a
 *  forced tool choice never go together), and two more for max stepping
 *  down to xhigh and high before effort goes. */
const RETRIES = 8

function mapEffort(e: unknown): string {
  if (e === 'none' || e === 'minimal') return 'low'
  return typeof e === 'string' && EFFORTS.includes(e) ? e : ''
}

/** e, or below xhigh or max the highest level the model has not refused. */
function effortFor(e: string, q: Quirks): string {
  let i = EFFORTS.indexOf(e)
  if (i < 0) return e
  while (i > 2 && ((q.refusedEffort ?? 0) & (1 << i))) i--
  return EFFORTS[i]
}

function toolChoiceOf(c: unknown): AToolChoice | undefined {
  if (c === null || c === undefined) return undefined
  if (typeof c === 'string') return { type: c === 'none' ? 'none' : c === 'required' ? 'any' : 'auto' }
  const name = (c as { function?: { name?: string } })?.function?.name
  return name ? { type: 'tool', name } : { type: 'auto' }
}

/** asked is the caller's output cap, or MAX_TOKENS. */
interface Call { req: ARequest; clientStream: boolean; cached: boolean; asked: number }

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function toAnthropic(body: any, q: Quirks = {}): Call {
  const req: ARequest = { model: String(body?.model ?? ''), max_tokens: MAX_TOKENS, messages: [], stream: true }
  const system: Block[] = []
  const msgs: AMessage[] = []
  // The API takes turns in alternation: tool results and the user's next
  // words are one user turn.
  const add = (role: 'user' | 'assistant', blocks: Block[]) => {
    if (!blocks.length) return
    const last = msgs[msgs.length - 1]
    if (last?.role === role) last.content.push(...blocks)
    else msgs.push({ role, content: blocks })
  }
  const used: string[] = []
  for (const m of Array.isArray(body?.messages) ? body.messages : []) {
    switch (m?.role) {
      case 'system': case 'developer':
        system.push(...contentParts(m.content).filter(b => b.type === 'text'))
        break
      case 'user': {
        const blocks = contentParts(m.content)
        add('user', blocks.length ? blocks : [textBlock('(no content)')])
        break
      }
      case 'assistant': {
        const said: Block[] = contentParts(m.content).filter(b => b.type === 'text')
        for (const tc of Array.isArray(m.tool_calls) ? m.tool_calls : []) {
          const name = String(tc?.function?.name ?? '')
          said.push({ type: 'tool_use', id: tc?.id ?? '', name, input: toolInput(tc?.function?.arguments) })
          if (!used.includes(name)) used.push(name)
        }
        if (!said.length) break
        const thinking = (Array.isArray(m.thinking_blocks) ? m.thinking_blocks : [])
          .filter((b: unknown) => b && typeof b === 'object')
          .map((b: Block) => Object.assign({ ...b }, { [RAW]: true }) as RawBlock)
        add('assistant', [...thinking, ...said])
        break
      }
      case 'tool': {
        const text = joinedText(contentParts(m.content))
        add('user', [{ type: 'tool_result', tool_use_id: m.tool_call_id ?? '', ...(text ? { content: text } : {}) }])
        break
      }
    }
  }
  if (system.length) req.system = system
  req.messages = msgs

  const tools: ATool[] = []
  for (const t of Array.isArray(body?.tools) ? body.tools : []) {
    const fn = t?.function
    if (!fn?.name) continue
    tools.push({ name: fn.name, ...(fn.description ? { description: fn.description } : {}), input_schema: fn.parameters ?? { type: 'object', properties: {} } })
  }
  if (tools.length) {
    req.tools = tools
    req.tool_choice = toolChoiceOf(body.tool_choice)
    if (req.tool_choice && body.parallel_tool_calls === false && req.tool_choice.type !== 'none') req.tool_choice.disable_parallel_tool_use = true
  } else if (used.length) {
    // Earlier calls with no tools offered now: the API wants every tool in
    // the history declared, so they are, and none may be called.
    req.tools = used.map(name => ({ name, input_schema: { type: 'object' } }))
    req.tool_choice = { type: 'none' }
  }

  const asked = Math.trunc(Number(body?.max_tokens) > 0 ? Number(body.max_tokens) : Number(body?.max_completion_tokens) > 0 ? Number(body.max_completion_tokens) : MAX_TOKENS)

  const forced = req.tool_choice?.type === 'any' || req.tool_choice?.type === 'tool'
  if (!q.noThinking && !forced) req.thinking = { type: 'adaptive', display: 'summarized' }
  req.max_tokens = tokenCap(asked, !!req.thinking, q)
  const effort = effortFor(mapEffort(body?.reasoning_effort), q)
  if (effort && !q.noEffort) req.output_config = { effort }
  if (!q.noSampling) {
    if (typeof body?.temperature === 'number') req.temperature = body.temperature
    if (typeof body?.top_p === 'number') req.top_p = body.top_p
  }
  const stop = typeof body?.stop === 'string' ? [body.stop] : Array.isArray(body?.stop) ? body.stop : []
  const stops = stop.filter((s: unknown) => typeof s === 'string' && s)
  if (stops.length) req.stop_sequences = stops
  return { req, clientStream: body?.stream === true, cached: !q.noCache, asked }
}

/** The output cap sent for asked: at least MIN_TOKENS with thinking, which
 *  counts against it, and at most the model's own. */
function tokenCap(asked: number, thinking: boolean, q: Quirks): number {
  const n = thinking ? Math.max(asked, MIN_TOKENS) : asked
  return q.maxTokens && n > q.maxTokens ? q.maxTokens : n
}

const EPHEMERAL = { type: 'ephemeral' } as const

/** The request as sent, with its cache breakpoints, in the Go server's key
 *  order. */
export function anthropicBody(call: Call): string {
  const r = call.req
  const block = (b: Block, mark: boolean): Block => {
    if (isRaw(b)) return b
    // Each kind's keys in the order Go writes them.
    const o: Block = { type: b.type }
    for (const k of ['text', 'id', 'name', 'input', 'tool_use_id', 'content', 'source']) {
      if (b[k] !== undefined && !(b[k] === '' && (k === 'id' || k === 'name' || k === 'tool_use_id'))) o[k] = b[k]
    }
    if (mark) o.cache_control = EPHEMERAL
    return o
  }
  let markTools = false
  const system = r.system?.map((b, i, all) => block(b, call.cached && i === all.length - 1))
  if (call.cached && !system?.length) markTools = true
  const messages = r.messages.map((m, mi, all) => {
    let at = -1
    if (call.cached && mi === all.length - 1) {
      for (let i = m.content.length - 1; i >= 0; i--) if (!isRaw(m.content[i])) { at = i; break }
    }
    return { role: m.role, content: m.content.map((b, i) => block(b, i === at)) }
  })
  const tools = r.tools?.map((t, i, all) => ({ name: t.name, ...(t.description ? { description: t.description } : {}), input_schema: t.input_schema, ...(markTools && i === all.length - 1 ? { cache_control: EPHEMERAL } : {}) }))
  const tc = r.tool_choice
  return JSON.stringify({
    model: r.model,
    max_tokens: r.max_tokens,
    ...(system?.length ? { system } : {}),
    messages,
    ...(tools?.length ? { tools } : {}),
    ...(tc ? { tool_choice: { type: tc.type, ...(tc.name ? { name: tc.name } : {}), ...(tc.disable_parallel_tool_use ? { disable_parallel_tool_use: true } : {}) } } : {}),
    ...(r.thinking ? { thinking: r.thinking } : {}),
    ...(r.output_config ? { output_config: r.output_config } : {}),
    ...(r.stop_sequences?.length ? { stop_sequences: r.stop_sequences } : {}),
    ...(r.temperature !== undefined ? { temperature: r.temperature } : {}),
    ...(r.top_p !== undefined ? { top_p: r.top_p } : {}),
    stream: true,
  })
}

const hasThinkingBlocks = (call: Call) => call.req.messages.some(m => m.content.some(isRaw))

/**
 * Takes out of the request what a 400 says the model refuses, and is
 * whether anything was. Each thing is taken out once; what belongs to the
 * model rather than to this request is remembered in q.
 */
export function relax(call: Call, errText: string, q: Quirks): boolean {
  const r = call.req
  const cap = /max_tokens:\s*\d+\s*>\s*(\d+)/.exec(errText)
  if (/signature/i.test(errText) && hasThinkingBlocks(call)) {
    // The history changed under a thinking block (a trimmed tool result, a
    // different system prompt or tool list): the blocks no longer verify,
    // and a turn without them does.
    for (const m of r.messages) m.content = m.content.filter(b => !isRaw(b))
  } else if (cap) {
    const n = Number(cap[1])
    if (!(n > 0 && n < r.max_tokens)) return false
    r.max_tokens = q.maxTokens = n
  } else if ((r.temperature !== undefined || r.top_p !== undefined) && /temperature|top_p|top_k/i.test(errText)) {
    // Before thinking: "temperature may only be set to 1 when thinking is
    // enabled" is about the caller's sampling, not the model.
    delete r.temperature; delete r.top_p; q.noSampling = true
  } else if (r.thinking && /thinking|adaptive|display/i.test(errText)) {
    delete r.thinking; q.noThinking = true
    r.max_tokens = tokenCap(call.asked, false, q)
  } else if (r.output_config && /effort|output_config/i.test(errText)) {
    // A level above high steps down; a model that refuses high or below
    // takes no effort at all.
    const i = EFFORTS.indexOf(r.output_config.effort)
    if (i > 2) {
      q.refusedEffort = (q.refusedEffort ?? 0) | (1 << i)
      r.output_config = { effort: effortFor(r.output_config.effort, q) }
    } else {
      delete r.output_config; q.noEffort = true
    }
  } else if ((r.tool_choice?.type === 'any' || r.tool_choice?.type === 'tool') && /tool_choice/i.test(errText)) {
    r.tool_choice = { type: 'auto' }
  } else if (call.cached && /cache_control/i.test(errText)) {
    call.cached = false; q.noCache = true
  } else {
    return false
  }
  return true
}

/** An error answer's message, decoded, else the body. */
function apiErrorText(text: string): string {
  try {
    const e = JSON.parse(text)?.error
    if (e && typeof e === 'object' && e.message !== undefined) return String(e.message)
    if (e !== undefined) return typeof e === 'string' ? e : JSON.stringify(e)
  } catch { /* not JSON */ }
  return text
}

const openAIError = (status: number, message: string) =>
  new Response(JSON.stringify({ error: { message, type: 'invalid_request_error' } }), { status, headers: { 'Content-Type': 'application/json' } })

/** fetch for a model endpoint, converting for one that speaks Anthropic's
 *  format. endpoint is null for the platform gateway. */
export async function modelFetch(url: string, init: RequestInit, endpoint?: EndpointOptions | null): Promise<Response> {
  if (!isAnthropic(endpoint)) return fetch(url, init)
  const method = (init.method ?? 'GET').toUpperCase()
  const [path, query = ''] = url.split('?', 2)
  if (method === 'GET' && path.endsWith('/models')) {
    // The listing pages at 20 by default.
    const has = query.split('&').some(kv => kv === 'limit' || kv.startsWith('limit='))
    return fetchOnOrigin(has ? url : `${url}${query ? '&' : '?'}limit=1000`, init)
  }
  if (method === 'POST' && path.endsWith('/chat/completions')) return anthropicChat(url, init)
  return fetch(url, init)
}

/** fetch following redirects on url's own origin only: the endpoint's key
 *  and headers go to no other host. */
async function fetchOnOrigin(url: string, init: RequestInit): Promise<Response> {
  const origin = new URL(url).origin
  for (let hops = 0; ; hops++) {
    const res = await fetch(url, { ...init, redirect: 'manual' })
    const to = res.headers.get('location')
    if (res.status < 300 || res.status > 399 || to === null) return res
    await res.body?.cancel()
    const next = new URL(to, url)
    if (next.origin !== origin) throw new TypeError(`fetch failed: not following a redirect from ${origin} to ${next.origin}`)
    if (hops >= 10) throw new TypeError('fetch failed: stopped after 10 redirects')
    url = next.href
  }
}

async function anthropicChat(url: string, init: RequestInit): Promise<Response> {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  let body: any
  try { body = JSON.parse(String(init.body ?? '')) } catch (e) { return openAIError(400, `the request is not JSON: ${(e as Error).message}`) }
  const [path, query] = url.split('?', 2)
  const target = path.replace(/\/chat\/completions$/, '/messages') + (query !== undefined ? `?${query}` : '')
  let host = ''
  try { const u = new URL(url); host = u.host + u.pathname.replace(/\/chat\/completions$/, '') } catch { /* named as given */ }
  // The endpoint and the credential it was called with, by digest: one
  // caller's refusals are not another's.
  const h = new Headers(init.headers)
  const cred = createHash('sha256').update(`${h.get('x-api-key') ?? ''}\0${h.get('authorization') ?? ''}\0${h.get('api-key') ?? ''}`).digest('hex').slice(0, 16)
  const key = `${host} ${cred} ${String(body?.model ?? '')}`
  const q: Quirks = { ...quirks.get(key) }
  const call = toAnthropic(body, q)
  const headers = { ...(init.headers as Record<string, string>), 'Content-Type': 'application/json', Accept: 'text/event-stream' }
  for (let attempt = 0; ; attempt++) {
    // No redirects: fetch would carry x-api-key to another host.
    const res = await fetch(target, { ...init, method: 'POST', headers, body: anthropicBody(call), redirect: 'error' })
    if (res.status === 400 && attempt < RETRIES) {
      const text = await res.text()
      if (relax(call, apiErrorText(text), q)) {
        if (!quirks.has(key) && quirks.size >= MAX_QUIRKS) quirks.clear()
        quirks.set(key, { ...q }); continue
      }
      return new Response(text, { status: 400, headers: res.headers })
    }
    // An error's body is Anthropic's {type, error: {type, message}}, whose
    // error.message is where the Studio reads an OpenAI error's.
    if (!res.ok) return res
    return translate(res, call.clientStream, String(body?.model ?? ''))
  }
}

/* ---- the answer ---- */

interface Chunk { id: string; object: string; created: number; model: string; choices: unknown[]; usage?: unknown }

function finishReason(stop: string): string {
  switch (stop) {
    case 'end_turn': case 'stop_sequence': case '': return 'stop'
    case 'tool_use': return 'tool_calls'
    // pause_turn: the API stopped mid-turn, to be sent back and continued,
    // so the answer so far is not all of it.
    case 'max_tokens': case 'model_context_window_exceeded': case 'pause_turn': return 'length'
    case 'refusal': return 'content_filter'
  }
  return stop
}

/** An error the API sent inside the stream. */
class ErrEvent extends Error {
  constructor(readonly raw: unknown) {
    const e = raw as { message?: unknown } | undefined
    super(e && typeof e === 'object' && e.message !== undefined ? String(e.message) : JSON.stringify(raw))
  }
}

interface BlockState { kind: string; toolIndex: number; args: boolean; thinking: string; signature: string }

/** Anthropic's events as chat completion chunks, keeping the whole answer
 *  for a request that was not streamed. */
class Answer {
  id = 'msg'
  blocks = new Map<number, BlockState>()
  nextTool = 0
  thinking: Block[] = []
  input = 0; output = 0; cacheW = 0; cacheR = 0
  stop = ''
  content = ''
  reasoning = ''
  calls: { id: string; type: 'function'; function: { name: string; arguments: string } }[] = []
  constructor(public model: string, readonly created: number, readonly emit?: (c: Chunk) => void) {}

  chunk(delta: Record<string, unknown>, finish: string | null = null, usage?: unknown) {
    this.emit?.({ id: this.id, object: 'chat.completion.chunk', created: this.created, model: this.model, choices: [{ index: 0, delta, finish_reason: finish }], ...(usage ? { usage } : {}) })
  }

  usage(u: Record<string, unknown> | undefined) {
    if (!u || typeof u !== 'object') return
    if (typeof u.input_tokens === 'number') this.input = u.input_tokens
    if (typeof u.output_tokens === 'number') this.output = u.output_tokens
    if (typeof u.cache_creation_input_tokens === 'number') this.cacheW = u.cache_creation_input_tokens
    if (typeof u.cache_read_input_tokens === 'number') this.cacheR = u.cache_read_input_tokens
  }

  usageOut() {
    const prompt = this.input + this.cacheW + this.cacheR
    return {
      prompt_tokens: prompt, completion_tokens: this.output, total_tokens: prompt + this.output,
      prompt_tokens_details: { cached_tokens: this.cacheR },
      cache_creation_input_tokens: this.cacheW, cache_read_input_tokens: this.cacheR,
    }
  }

  /** Thinking blocks go back only with a turn that said or called
   *  something, as only such a turn is sent back. */
  replayable() { return this.thinking.length > 0 && (this.content.trim() !== '' || this.calls.length > 0) }

  /** One event; true at message_stop. */
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  event(e: any): boolean {
    switch (e?.type) {
      case 'message_start':
        if (e.message?.id) this.id = e.message.id
        if (e.message?.model) this.model = e.message.model
        this.usage(e.message?.usage)
        this.chunk({ role: 'assistant', content: '' })
        return false
      case 'content_block_start': {
        const cb = e.content_block
        if (!cb) return false
        const st: BlockState = { kind: cb.type, toolIndex: 0, args: false, thinking: '', signature: '' }
        this.blocks.set(e.index ?? 0, st)
        if (st.kind === 'text' && cb.text) {
          this.content += cb.text
          this.chunk({ content: cb.text })
        } else if (st.kind === 'tool_use') {
          st.toolIndex = this.nextTool++
          this.calls.push({ id: cb.id ?? '', type: 'function', function: { name: cb.name ?? '', arguments: '' } })
          this.chunk({ tool_calls: [{ index: st.toolIndex, ...(cb.id ? { id: cb.id } : {}), type: 'function', function: { ...(cb.name ? { name: cb.name } : {}), arguments: '' } }] })
        } else if (st.kind === 'redacted_thinking') {
          this.thinking.push({ type: 'redacted_thinking', data: cb.data ?? '' })
        }
        return false
      }
      case 'content_block_delta': {
        const st = this.blocks.get(e.index ?? 0)
        const d = e.delta
        if (!st || !d) return false
        if (d.type === 'text_delta' && d.text) {
          this.content += d.text
          this.chunk({ content: d.text })
        } else if (d.type === 'input_json_delta' && d.partial_json && st.kind === 'tool_use') {
          st.args = true
          this.calls[st.toolIndex].function.arguments += d.partial_json
          this.chunk({ tool_calls: [{ index: st.toolIndex, function: { arguments: d.partial_json } }] })
        } else if (d.type === 'thinking_delta') {
          st.thinking += d.thinking ?? ''
          if (d.thinking) {
            this.reasoning += d.thinking
            this.chunk({ reasoning_content: d.thinking })
          }
        } else if (d.type === 'signature_delta') {
          st.signature += d.signature ?? ''
        }
        return false
      }
      case 'content_block_stop': {
        const st = this.blocks.get(e.index ?? 0)
        if (st?.kind === 'thinking') this.thinking.push({ type: 'thinking', thinking: st.thinking, signature: st.signature })
        if (st?.kind === 'tool_use' && !st.args) {
          // A call with no arguments streams none.
          this.calls[st.toolIndex].function.arguments = '{}'
          this.chunk({ tool_calls: [{ index: st.toolIndex, function: { arguments: '{}' } }] })
        }
        return false
      }
      case 'message_delta':
        if (e.delta?.stop_reason) this.stop = e.delta.stop_reason
        this.usage(e.usage)
        return false
      case 'message_stop':
        this.chunk(this.replayable() ? { thinking_blocks: this.thinking } : {}, finishReason(this.stop), this.usageOut())
        return true
      case 'error':
        throw new ErrEvent(e.error)
    }
    return false
  }
}

/** Feeds each event of an SSE body to a.event; true when it reached
 *  message_stop. */
async function readEvents(body: ReadableStream<Uint8Array>, a: Answer, onReader?: (r: ReadableStreamDefaultReader<Uint8Array>) => void): Promise<boolean> {
  const reader = body.getReader()
  onReader?.(reader)
  const dec = new TextDecoder()
  let buf = ''
  let data: string[] = []
  const flush = (): boolean => {
    if (!data.length) return false
    const raw = data.join('\n')
    data = []
    let e: unknown
    try { e = JSON.parse(raw) } catch { return false }
    return a.event(e)
  }
  const line = (l: string): boolean => {
    const t = l.replace(/\r$/, '')
    if (t === '') return flush()
    if (t.startsWith('data:')) data.push(t.slice(5).replace(/^ /, ''))
    return false
  }
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += dec.decode(value, { stream: true })
    let nl
    while ((nl = buf.indexOf('\n')) >= 0) {
      const l = buf.slice(0, nl)
      buf = buf.slice(nl + 1)
      if (line(l)) { reader.cancel().catch(() => {}); return true }
    }
  }
  if (buf && line(buf)) return true
  return flush()
}

/** A whole Message as the events that would have streamed it, for a server
 *  that answered a streamed request in one piece. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
function messageEvents(m: any, a: Answer): boolean {
  if (m?.type === 'error') return a.event({ type: 'error', error: m.error })
  const evs: unknown[] = [{ type: 'message_start', message: { id: m?.id, model: m?.model, usage: m?.usage } }]
  ;(Array.isArray(m?.content) ? m.content : []).forEach((b: Block, index: number) => {
    evs.push({ type: 'content_block_start', index, content_block: { type: b.type, id: b.id, name: b.name, data: b.data } })
    if (b.type === 'text') evs.push({ type: 'content_block_delta', index, delta: { type: 'text_delta', text: b.text } })
    if (b.type === 'tool_use') {
      const input = JSON.stringify(b.input ?? {})
      if (input !== '{}') evs.push({ type: 'content_block_delta', index, delta: { type: 'input_json_delta', partial_json: input } })
    }
    if (b.type === 'thinking') {
      evs.push({ type: 'content_block_delta', index, delta: { type: 'thinking_delta', thinking: b.thinking } })
      evs.push({ type: 'content_block_delta', index, delta: { type: 'signature_delta', signature: b.signature } })
    }
    evs.push({ type: 'content_block_stop', index })
  })
  evs.push({ type: 'message_delta', delta: { stop_reason: m?.stop_reason }, usage: m?.usage }, { type: 'message_stop' })
  for (const e of evs) if (a.event(e)) return true
  return false
}

async function readAnswer(res: Response, a: Answer, onReader?: (r: ReadableStreamDefaultReader<Uint8Array>) => void): Promise<boolean> {
  if (/event-stream/.test(res.headers.get('content-type') ?? '') && res.body) return readEvents(res.body, a, onReader)
  return messageEvents(await res.json(), a)
}

/** The Messages answer as the chat completion asked for. */
function translate(res: Response, stream: boolean, model: string): Response | Promise<Response> {
  const created = Math.floor(Date.now() / 1000)
  const headers: Record<string, string> = {}
  for (const k of ['retry-after', 'request-id']) { const v = res.headers.get(k); if (v) headers[k] = v }
  if (!stream) {
    return (async () => {
      const a = new Answer(model, created)
      try {
        if (!await readAnswer(res, a)) throw new Error('the answer ended before it finished')
      } catch (e) {
        if (e instanceof ErrEvent) return new Response(JSON.stringify({ error: e.raw }), { status: 502, headers: { ...headers, 'Content-Type': 'application/json' } })
        return openAIError(502, (e as Error).message)
      }
      const message = {
        role: 'assistant',
        content: a.content !== '' || !a.calls.length ? a.content : null,
        ...(a.reasoning ? { reasoning_content: a.reasoning } : {}),
        ...(a.calls.length ? { tool_calls: a.calls } : {}),
        ...(a.replayable() ? { thinking_blocks: a.thinking } : {}),
      }
      const body = { id: a.id, object: 'chat.completion', created, model: a.model, choices: [{ index: 0, message, finish_reason: finishReason(a.stop) }], usage: a.usageOut() }
      return new Response(JSON.stringify(body), { status: 200, headers: { ...headers, 'Content-Type': 'application/json' } })
    })()
  }
  const enc = new TextEncoder()
  let upstream: ReadableStreamDefaultReader<Uint8Array> | undefined
  const out = new ReadableStream<Uint8Array>({
    async start(ctl) {
      const a = new Answer(model, created, c => ctl.enqueue(enc.encode(`data: ${JSON.stringify(c)}\n\n`)))
      try {
        if (!await readAnswer(res, a, r => { upstream = r })) throw new Error('the answer ended before it finished')
        ctl.enqueue(enc.encode('data: [DONE]\n\n'))
        ctl.close()
      } catch (e) {
        if (e instanceof ErrEvent) {
          ctl.enqueue(enc.encode(`data: ${JSON.stringify({ error: e.raw })}\n\n`))
          ctl.close()
        } else {
          try { ctl.error(e) } catch { /* already closed */ }
        }
      }
    },
    cancel() { upstream?.cancel().catch(() => {}) },
  })
  return new Response(out, { status: 200, headers: { ...headers, 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' } })
}

/** Test hook: forget what models refused. */
export function resetAnthropicQuirksForTests(): void { quirks.clear() }
