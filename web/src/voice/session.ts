/**
 * Voice mode (a feature preview): the microphone, the speaker and the
 * conversation's socket. The Studio's server relays /api/voice/ws to the
 * voice service Settings name, a Speakrail service, at its live API: the
 * WebSocket form of the GPT-Live protocol, JSON events both ways, with
 * 24 kHz mono 16-bit audio in base64 both ways.
 *
 * The service is the speaking side: it hears the person, keeps the spoken
 * turn-taking (when to answer, a quick acknowledgement, being talked over)
 * and speaks. It has one tool, ask_assistant, which runs in the
 * background: the person's words go into the open chat as their message
 * (opts.answer, voice/answer.ts), the chat's assistant answers there as it
 * does a typed message, and its reply comes back for the voice to tell. The
 * voice talks on meanwhile, and the person can too.
 */

import { liveURL } from '../live'
import { OWN_REQUEST } from '../ownRequest'

export type VoicePhase = 'connecting' | 'loading' | 'listening' | 'thinking' | 'speaking' | 'ended' | 'failed'

/** A line of the spoken conversation: what the person said, what the
 *  voice said (cut when the person talked over it), or a note. */
export interface VoiceTurn { id: number; who: 'you' | 'assistant' | 'note'; text: string; cut?: boolean }

/** A request the assistant is working on in the chat. */
export interface VoiceTask { id: string; text: string; state: 'running' | 'done' | 'failed' | 'stopped' }

export interface VoiceView {
  phase: VoicePhase
  turns: VoiceTurn[]
  /** The words heard so far of what the person is saying. */
  hearing: string
  tasks: VoiceTask[]
  muted: boolean
  /** Why the conversation is loading, or why it failed. */
  message?: string
  /** It failed for want of the person's ACTIVATE sign-in, on this platform. */
  needsActivate?: { host?: string }
}

/** One request for the chat: the person's own words as heard, and the
 *  voice's reading of them. */
export interface VoiceAsk { heard: string; request: string; signal: AbortSignal }

export const SPEECH_HZ = 24000
const MAX_TURNS = 40
const MAX_TASKS = 3

/** The tool the voice hands requests to; the page runs it. */
export const ASK_TOOL = 'ask_assistant'
export const ASK_TOOL_SPEC = {
  type: 'function',
  name: ASK_TOOL,
  description: "Hand the user's request to the Studio assistant in the chat they have open. The assistant does the work: it "
    + 'searches their libraries and files, reads documents, runs tools and jobs, and writes its answer in the chat on their '
    + 'screen. Use it for every question or request beyond small talk, and for follow-ups about the chat. Async: returns a '
    + 'task_id at once; the result arrives later, possibly while someone is talking. Report it in one to three plain spoken '
    + 'sentences, say that the full answer is in the chat when it is longer, never read it out verbatim, and do not add '
    + 'details it did not give.',
  parameters: {
    type: 'object',
    properties: { request: { type: 'string', description: "the user's request in full, with every detail they gave (names, dates, numbers)" } },
    required: ['request'],
  },
}

/** Errors after which the service holds no conversation. */
const FATAL = new Set(['session_busy', 'engines_offloaded', 'engines_failed', 'not_enough_memory', 'host_unavailable', 'unknown_parameter', 'invalid_parameter', 'unsupported_audio_format'])

/** The capture worklet: each block of microphone samples, as they come. */
const WORKLET = `class Cap extends AudioWorkletProcessor { process(inputs) { const ch = inputs[0][0]; if (ch) this.port.postMessage(new Float32Array(ch)); return true } } registerProcessor('studio-voice-capture', Cap)`

/** A reply's text without the speech model's markup. */
export function cleanSpeech(s: string): string {
  return s.replace(/<\|[a-z_]+:[a-z_]+\|>/g, '').replace(/<\|[^>]*$/, '').replace(/\((laugh|sigh|cough|clears throat)\)/g, '').replace(/\s+/g, ' ').trim()
}

/** Float samples at rate `from` as 16-bit samples at `to`, each the mean
 *  of the samples it stands for, so speech keeps its shape. */
export function toPcm16(f: Float32Array, from: number, to: number): { pcm: Int16Array; peak: number } {
  const ratio = from / to
  const n = ratio === 1 ? f.length : Math.floor(f.length / ratio)
  const pcm = new Int16Array(n)
  let peak = 0
  for (let i = 0; i < n; i++) {
    let v: number
    if (ratio === 1) v = f[i]
    else {
      const a = Math.floor(i * ratio), b = Math.max(a + 1, Math.floor((i + 1) * ratio))
      let sum = 0
      for (let j = a; j < b && j < f.length; j++) sum += f[j]
      v = sum / (b - a)
    }
    v = Math.max(-1, Math.min(1, v))
    peak = Math.max(peak, Math.abs(v))
    pcm[i] = v * 32767
  }
  return { pcm, peak }
}

function toBase64(pcm: Int16Array): string {
  const bytes = new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength)
  let s = ''
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  return btoa(s)
}

function fromBase64(b64: string): Int16Array {
  const s = atob(b64)
  const out = new Int16Array(s.length >> 1)
  for (let i = 0; i < out.length; i++) out[i] = s.charCodeAt(2 * i) | (s.charCodeAt(2 * i + 1) << 8)
  return out
}

export interface VoiceOptions {
  /** Runs a request in the chat and gives what the voice is to tell. */
  answer: (ask: VoiceAsk) => Promise<string>
  /** The voice's instructions: who it speaks for, and the chat so far. */
  instructions?: string
  /** Tests open the socket themselves. */
  socket?: (url: string) => WebSocket
  /** Tests give the microphone and audio. */
  media?: () => Promise<MediaStream>
  audio?: (rate?: number) => AudioContext
}

export class VoiceSession {
  view: VoiceView = { phase: 'connecting', turns: [], hearing: '', tasks: [], muted: false }
  private listeners = new Set<(v: VoiceView) => void>()
  private ws: WebSocket | null = null
  private stream: MediaStream | null = null
  private micCtx: AudioContext | null = null
  private playCtx: AudioContext | null = null
  private source: MediaStreamAudioSourceNode | null = null
  private analyser: AnalyserNode | null = null
  private outGain: GainNode | null = null
  private anaBuf: Float32Array<ArrayBuffer> | null = null
  private sources: AudioBufferSourceNode[] = []
  private playCursor = 0
  /** The utterances whose playing has been reported. */
  private played = new Set<number>()
  private uttId = -1
  private interjections = new Set<number>()
  /** The reply being spoken, and its text as the service sends it. */
  private reply: VoiceTurn | null = null
  private replyRaw = ''
  private nextId = 1
  private stopped = false
  private started = false
  /** The person's words by turn, since the last request went to the chat. */
  private heard = new Map<number, string>()
  /** The requests running in the chat, by the service's call id. */
  private calls = new Map<string, { task: string; abort: AbortController }>()
  /** The microphone's level and the turn head's sense that someone speaks. */
  private micLevel = 0
  private head = 0
  private botSpeaking = false

  constructor(private opts: VoiceOptions) {}

  subscribe(fn: (v: VoiceView) => void): () => void {
    this.listeners.add(fn)
    return () => { this.listeners.delete(fn) }
  }

  private set(next: Partial<VoiceView>) {
    this.view = { ...this.view, ...next }
    for (const fn of this.listeners) fn(this.view)
  }

  /** The levels the meter draws, each 0 to 1. */
  levels(): { you: number; assistant: number } {
    let assistant = 0
    if (this.analyser && this.anaBuf && this.botSpeaking) {
      this.analyser.getFloatTimeDomainData(this.anaBuf)
      let sum = 0
      for (let i = 0; i < this.anaBuf.length; i++) sum += this.anaBuf[i] * this.anaBuf[i]
      assistant = Math.min(1, Math.sqrt(sum / this.anaBuf.length) * 6)
    }
    return { you: this.view.muted ? 0 : Math.min(1, this.micLevel * 1.6 + this.head * 0.3), assistant }
  }

  /**
   * Starts the conversation. Call it from the click that asks for it: the
   * speaker's audio is made before anything is awaited, which a browser
   * allows only while the click's gesture lasts.
   */
  async start(): Promise<void> {
    const audio = this.opts.audio ?? ((rate?: number) => new AudioContext(rate ? { sampleRate: rate } : undefined))
    try {
      this.playCtx = audio(SPEECH_HZ)
      void this.playCtx.resume()
      this.analyser = this.playCtx.createAnalyser()
      this.analyser.fftSize = 512
      this.analyser.smoothingTimeConstant = 0.5
      this.anaBuf = new Float32Array(this.analyser.fftSize)
      this.analyser.connect(this.playCtx.destination)
      this.outGain = this.playCtx.createGain()
      this.outGain.connect(this.analyser)
    } catch (e) {
      return this.fail(`This window cannot play audio: ${(e as Error).message ?? e}`)
    }
    if (!this.opts.media) {
      if (!window.isSecureContext) {
        return this.fail("Browsers offer the microphone only to pages on https or on this computer's own address (127.0.0.1). Open the Studio that way to talk with it.")
      }
      if (!navigator.mediaDevices?.getUserMedia) return this.fail('This window offers no microphone. Open the Studio in a browser to talk with it.')
    }
    try {
      this.stream = await (this.opts.media ?? (() => navigator.mediaDevices.getUserMedia({
        audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
      })))()
    } catch (e) {
      const name = (e as DOMException)?.name
      return this.fail(name === 'NotAllowedError' || name === 'SecurityError'
        ? 'Microphone access was refused. Allow it for this Studio, then start again.'
        // WebKit names a computer with no microphone an invalid constraint.
        : name === 'NotFoundError' || name === 'OverconstrainedError'
          ? 'No microphone was found. Connect one, or open the Studio on a computer that has one, then start again.'
          : `No microphone is available: ${(e as Error).message ?? e}`)
    }
    if (this.stopped) return this.release()
    try {
      // The microphone at the service's rate where the browser converts
      // it, and at the device's own rate otherwise (Firefox), converted here.
      try {
        this.micCtx = audio(SPEECH_HZ)
        this.source = this.micCtx.createMediaStreamSource(this.stream)
      } catch {
        void this.micCtx?.close()
        this.micCtx = audio()
        this.source = this.micCtx.createMediaStreamSource(this.stream)
      }
      const url = URL.createObjectURL(new Blob([WORKLET], { type: 'text/javascript' }))
      await this.micCtx.audioWorklet.addModule(url)
      URL.revokeObjectURL(url)
    } catch (e) {
      return this.fail(`The microphone could not be read: ${(e as Error).message ?? e}`)
    }
    if (this.stopped) return this.release()
    this.open()
  }

  private open() {
    const ws = (this.opts.socket ?? (u => new WebSocket(u)))(liveURL('/api/voice/ws'))
    this.ws = ws
    let opened = false
    ws.onmessage = ev => this.onMessage(ev.data)
    ws.onopen = () => {
      opened = true
      this.send({
        type: 'session.start',
        session: {
          model: 'speakrail',
          ...(this.opts.instructions ? { instructions: this.opts.instructions } : {}),
          audio: { format: { type: 'audio/pcm', rate: SPEECH_HZ } },
          delegation: { type: 'responses', responses: { tools: [ASK_TOOL_SPEC] } },
          speakrail: { events: true, playback_ack: true, async_tools: [ASK_TOOL] },
        },
      })
    }
    ws.onclose = () => {
      if (this.stopped) return
      if (!opened) void this.explainRefusal()
      else if (this.view.phase !== 'failed') this.set({ phase: 'ended', message: 'The voice service ended the conversation.' })
      this.release()
    }
  }

  /** The microphone goes to the service once it has started the session:
   *  what was said before would reach the recognizer late. */
  private listen() {
    const mic = this.micCtx, source = this.source
    if (!mic || !source || this.started) return
    this.started = true
    const node = new AudioWorkletNode(mic, 'studio-voice-capture')
    node.port.onmessage = (ev: MessageEvent<Float32Array>) => {
      const { pcm, peak } = toPcm16(ev.data, mic.sampleRate, SPEECH_HZ)
      this.micLevel = Math.min(1, peak * 2.5)
      this.send({ type: 'session.input_audio.append', audio: toBase64(pcm) })
    }
    source.connect(node)
    node.connect(mic.destination)
  }

  /** A socket that never opened says nothing of why: ask the server. */
  private async explainRefusal() {
    let why = 'The voice service could not be reached.'
    try {
      const r = await fetch('/api/voice/status', { headers: OWN_REQUEST })
      const b = await r.json() as { answers?: boolean; detail?: string; needs?: string; platform?: string }
      if (b.answers === false && b.detail) why = b.detail
      if (b.needs === 'activate') this.set({ needsActivate: { host: b.platform } })
    } catch { /* keep the plain reason */ }
    this.fail(why)
  }

  private fail(message: string) {
    this.set({ phase: 'failed', message, hearing: '' })
    this.release()
  }

  /** Stops what the voice is saying. */
  interrupt() {
    this.send({ type: 'speakrail.interrupt' })
  }

  /** Turns the microphone off and on; the service hears silence meanwhile. */
  setMuted(muted: boolean) {
    if (this.stopped) return
    this.send({ type: muted ? 'session.input_audio.mute' : 'session.input_audio.unmute' })
    this.set({ muted })
  }

  /** Ends the conversation. A request still running in the chat runs on
   *  there; only its spoken report is dropped. */
  stop() {
    if (this.stopped) return
    this.stopped = true
    this.send({ type: 'session.close' })
    this.release()
    if (this.view.phase !== 'failed') this.set({ phase: 'ended', message: undefined, hearing: '' })
  }

  get active(): boolean { return !this.stopped && this.view.phase !== 'failed' && this.view.phase !== 'ended' }

  private release() {
    this.stopPlayback()
    this.botSpeaking = false
    this.micLevel = 0
    this.head = 0
    this.calls.clear()
    const ws = this.ws
    this.ws = null
    if (ws) {
      ws.onclose = null
      ws.onmessage = null
      if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) ws.close()
    }
    this.stream?.getTracks().forEach(t => t.stop())
    this.stream = null
    void this.micCtx?.close().catch(() => {})
    void this.playCtx?.close().catch(() => {})
    this.micCtx = this.playCtx = null
    this.source = null
    this.analyser = null
    this.outGain = null
  }

  private stopPlayback() {
    for (const s of this.sources) { try { s.stop() } catch { /* already over */ } }
    this.sources = []
    this.playCursor = 0
  }

  private play(utt: number, pcm: Int16Array) {
    const ctx = this.playCtx
    if (!ctx || !pcm.length) return
    if (utt !== this.uttId) {
      // A new utterance cuts the one playing, unless that one was a remark
      // made while the person spoke: it plays out first.
      if (!this.interjections.has(this.uttId)) this.stopPlayback()
      this.uttId = utt
    }
    const buf = ctx.createBuffer(1, pcm.length, ctx.sampleRate)
    const ch = buf.getChannelData(0)
    for (let i = 0; i < pcm.length; i++) ch[i] = pcm[i] / 32768
    const src = ctx.createBufferSource()
    src.buffer = buf
    src.connect(this.outGain ?? ctx.destination)
    const now = ctx.currentTime
    if (this.playCursor <= now) this.playCursor = now + 0.008
    if (!this.played.has(utt)) {
      // The service times the turn-taking from when the voice is heard.
      this.played.add(utt)
      this.send({ type: 'speakrail.played', utt, delay_ms: Math.round((this.playCursor - now) * 1000) })
    }
    src.start(this.playCursor)
    this.playCursor += pcm.length / ctx.sampleRate
    this.sources.push(src)
    src.onended = () => { this.sources = this.sources.filter(s => s !== src) }
  }

  private send(event: object) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(event))
  }

  private addTurn(who: VoiceTurn['who'], text: string): VoiceTurn {
    const t: VoiceTurn = { id: this.nextId++, who, text }
    this.set({ turns: [...this.view.turns, t].slice(-MAX_TURNS) })
    return t
  }

  private updateTurn(t: VoiceTurn, next: Partial<VoiceTurn>) {
    Object.assign(t, next)
    this.set({ turns: this.view.turns.map(x => x.id === t.id ? { ...t } : x) })
  }

  private putTask(task: VoiceTask) {
    const rest = this.view.tasks.filter(x => x.id !== task.id)
    const done = rest.filter(x => x.state !== 'running').slice(-(MAX_TASKS - 1))
    this.set({ tasks: [...rest.filter(x => x.state === 'running'), ...done, task] })
  }

  /** One event from the service. */
  onMessage(data: unknown) {
    let m: Record<string, any>
    try { m = JSON.parse(String(data)) } catch { return }
    const kind = String(m.type ?? '')
    if (kind.startsWith('speakrail.')) return this.onHarness(kind.slice('speakrail.'.length), m)
    switch (kind) {
      case 'info':
        if (m.code === 'loading') this.set({ phase: 'loading', message: m.message || 'The voice service is loading its models.' })
        break
      case 'session.started':
        this.set({ phase: 'listening', message: undefined })
        this.listen()
        break
      case 'session.output_audio.delta':
        if (typeof m.delta === 'string') this.play(Number(m.utt ?? 0), fromBase64(m.delta))
        break
      case 'response.event':
        if (m.event?.type === 'response.output_item.done' && m.event.item?.type === 'function_call') this.onCall(m.event.item)
        break
      case 'session.closed':
        if (!this.stopped && this.view.phase !== 'failed') this.set({ phase: 'ended', message: 'The voice service ended the conversation.' })
        break
      case 'error': {
        const code = String(m.error?.code ?? '')
        const said = String(m.error?.message ?? 'The voice service failed.')
        const message = code === 'session_busy'
          ? 'Another conversation is using the voice service, which holds one at a time. Start again once it ends.'
          : code === 'unknown_parameter' && said.includes('async_tools')
            ? 'This voice service is older than voice mode: it cannot run a request in the background while it talks. Update the speakrail workflow and start it again.'
            : said
        if (FATAL.has(code)) this.fail(message)
        else this.addTurn('note', message)
        break
      }
    }
  }

  /** The harness's own events (session.speakrail.events). */
  private onHarness(kind: string, m: Record<string, any>) {
    switch (kind) {
      case 'head':
        this.head = Number(m.p?.[0]) || 0
        break
      case 'word':
        this.set({ hearing: this.view.hearing + String(m.raw ?? ` ${m.text ?? ''}`) })
        break
      case 'endpoint': {
        this.set({ hearing: '' })
        const text = String(m.text ?? '').trim()
        if (!text) break
        const turn = Number(m.turn ?? -1)
        const had = this.heard.get(turn)
        this.heard.set(turn, text)
        const last = this.view.turns[this.view.turns.length - 1]
        if (had !== undefined && last?.who === 'you') this.updateTurn(last, { text })
        else this.addTurn('you', text)
        break
      }
      case 'backchannel':
        this.set({ hearing: '' })
        break
      case 'interject':
        this.interjections.add(m.utt)
        this.addTurn('assistant', cleanSpeech(String(m.text ?? '')))
        break
      case 'reply_start':
        this.reply = null
        this.replyRaw = ''
        this.set({ phase: 'thinking' })
        break
      case 'reply_delta':
        this.botSpeaking = true
        if (this.view.phase !== 'speaking') this.set({ phase: 'speaking' })
        this.replyRaw += String(m.text ?? '')
        if (!this.reply) this.reply = this.addTurn('assistant', '')
        this.updateTurn(this.reply, { text: cleanSpeech(this.replyRaw) })
        break
      case 'reply_end':
        this.botSpeaking = false
        if (this.reply && !this.reply.text) this.set({ turns: this.view.turns.filter(t => t !== this.reply) })
        this.reply = null
        this.set({ phase: 'listening' })
        break
      case 'stop_audio':
        this.stopPlayback()
        this.botSpeaking = false
        if (this.reply) this.updateTurn(this.reply, { cut: true })
        this.reply = null
        this.set({ phase: 'listening' })
        break
      case 'duck':
        if (this.outGain && this.playCtx) this.outGain.gain.setTargetAtTime(Number(m.gain), this.playCtx.currentTime, 0.03)
        break
      case 'task_cancelled': {
        const c = this.calls.get(String(m.call_id))
        if (c) {
          this.calls.delete(String(m.call_id))
          c.abort.abort()
          const t = this.view.tasks.find(x => x.id === c.task)
          if (t) this.putTask({ ...t, state: 'stopped' })
        }
        break
      }
      case 'reset':
        this.addTurn('note', 'The voice started over')
        break
      case 'error':
        if (m.code === 'session_busy') this.fail('Another conversation is using the voice service, which holds one at a time. Start again once it ends.')
        break
    }
  }

  /** The voice handed a request on: the person's words since the last one
   *  go into the chat, and its reply goes back to be told. */
  private onCall(item: { call_id?: string; name?: string; arguments?: string }) {
    const callId = String(item.call_id ?? '')
    if (!callId || this.calls.has(callId)) return
    let args: Record<string, unknown> = {}
    try { args = JSON.parse(item.arguments || '{}') } catch { /* none */ }
    if (item.name !== ASK_TOOL) {
      this.result(callId, { error: `no tool named ${item.name}` })
      return
    }
    const heard = [...this.heard.values()].join(' ').replace(/\s+/g, ' ').trim()
    this.heard.clear()
    const request = String(args.request ?? args.question ?? '').trim()
    const abort = new AbortController()
    const task = `task-${this.nextId++}`
    this.calls.set(callId, { task, abort })
    this.putTask({ id: task, text: heard || request, state: 'running' })
    this.opts.answer({ heard, request, signal: abort.signal }).then(
      answer => {
        if (!this.calls.delete(callId)) return
        this.putTask({ id: task, text: heard || request, state: 'done' })
        this.result(callId, { answer })
      },
      (e: unknown) => {
        if (!this.calls.delete(callId)) return
        const why = String((e as Error)?.message ?? e)
        this.putTask({ id: task, text: heard || request, state: abort.signal.aborted ? 'stopped' : 'failed' })
        this.result(callId, { error: why })
      },
    )
  }

  private result(callId: string, output: object) {
    this.send({ type: 'response.item.create', item: { type: 'function_call_output', call_id: callId, output: JSON.stringify(output) } })
    this.send({ type: 'response.create' })
  }
}
