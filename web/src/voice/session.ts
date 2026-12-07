/**
 * Voice conversations (a feature preview): the microphone, the speaker and
 * the conversation's socket. The Studio's server relays /api/voice/ws to
 * the voice service Settings name, a Speakrail harness, whose protocol this
 * speaks: 16 kHz mono 16-bit microphone audio and JSON commands up; 24 kHz
 * mono 16-bit speech (each frame led by its utterance's id) and JSON events
 * down. The panel (components/VoicePanel.tsx) draws what this reports.
 */

import { liveURL } from '../live'
import { OWN_REQUEST } from '../ownRequest'

export type VoicePhase = 'connecting' | 'loading' | 'listening' | 'thinking' | 'speaking' | 'ended' | 'failed'

/** A line of the conversation: what the person said, what the assistant
 *  said (cut when the person talked over it), or a note. */
export interface VoiceTurn { id: number; who: 'you' | 'assistant' | 'note'; text: string; cut?: boolean }

/** Something the assistant did for a reply: a question to the Studio, a
 *  web search, a tool. */
export interface VoiceActivity { id: string; label: string; detail?: string; state: 'running' | 'done' | 'failed'; ms?: number }

export interface VoiceView {
  phase: VoicePhase
  turns: VoiceTurn[]
  /** The words heard so far of what the person is saying. */
  hearing: string
  activity: VoiceActivity[]
  /** Why the conversation is loading, or why it failed. */
  message?: string
}

export const CAPTURE_HZ = 16000
export const SPEECH_HZ = 24000
const MAX_TURNS = 40
const MAX_DONE_ACTIVITY = 3

/** Tool names the service reports, as the panel says them. */
const TOOL_LABEL: Record<string, string> = {
  ask_studio: 'Asking the Studio', ask_frontier: 'Asking a larger model', claude_code: 'Running a coding task',
  cancel_task: 'Stopped a task', reset_chat: 'Started over', record_note: 'Noted', list_add: 'Added to a list',
  todo_add: 'Added a to-do', counter: 'Counted', stopwatch: 'Stopwatch', get_weather: 'Weather',
  unit_convert: 'Converted', calculator: 'Calculated', dice_roll: 'Rolled dice', get_time: 'Time',
}
/** Tools that report nothing worth showing. */
const QUIET_TOOLS = new Set(['task_status'])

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

export interface VoiceOptions {
  /** How the assistant takes being talked over: duck (lower its voice and
   *  decide), word, head, or off. The service's own when unset. */
  barge?: 'off' | 'duck' | 'word' | 'head'
  /** Tests open the socket themselves. */
  socket?: (url: string) => WebSocket
  /** Tests give the microphone and audio. */
  media?: () => Promise<MediaStream>
  audio?: (rate?: number) => AudioContext
}

export class VoiceSession {
  view: VoiceView = { phase: 'connecting', turns: [], hearing: '', activity: [] }
  private listeners = new Set<(v: VoiceView) => void>()
  private ws: WebSocket | null = null
  private stream: MediaStream | null = null
  private micCtx: AudioContext | null = null
  private playCtx: AudioContext | null = null
  private analyser: AnalyserNode | null = null
  private outGain: GainNode | null = null
  private anaBuf: Float32Array<ArrayBuffer> | null = null
  private sources: AudioBufferSourceNode[] = []
  private playCursor = 0
  /** Whether the utterance playing has said when it started. */
  private uttStarted = false
  private uttId = -1
  private interjections = new Set<number>()
  /** The reply being spoken, and its text as the service sends it. */
  private reply: VoiceTurn | null = null
  private replyRaw = ''
  private nextId = 1
  private stopped = false
  private opened = false
  /** The microphone's level and the turn head's sense that someone speaks. */
  private micLevel = 0
  private head = 0
  private botSpeaking = false

  constructor(private opts: VoiceOptions = {}) {}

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
    return { you: Math.min(1, this.micLevel * 1.6 + this.head * 0.3), assistant }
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
    let source: MediaStreamAudioSourceNode
    try {
      // The microphone at the service's rate where the browser converts
      // it, and at the device's own rate otherwise (Firefox), converted here.
      try {
        this.micCtx = audio(CAPTURE_HZ)
        source = this.micCtx.createMediaStreamSource(this.stream)
      } catch {
        void this.micCtx?.close()
        this.micCtx = audio()
        source = this.micCtx.createMediaStreamSource(this.stream)
      }
      const url = URL.createObjectURL(new Blob([WORKLET], { type: 'text/javascript' }))
      await this.micCtx.audioWorklet.addModule(url)
      URL.revokeObjectURL(url)
    } catch (e) {
      return this.fail(`The microphone could not be read: ${(e as Error).message ?? e}`)
    }
    if (this.stopped) return this.release()
    this.open(source)
  }

  private open(source: MediaStreamAudioSourceNode) {
    const q = new URLSearchParams()
    if (this.opts.barge) q.set('barge', this.opts.barge)
    const url = liveURL('/api/voice/ws' + (q.size ? `?${q}` : ''))
    const ws = (this.opts.socket ?? (u => new WebSocket(u)))(url)
    ws.binaryType = 'arraybuffer'
    this.ws = ws
    ws.onmessage = ev => this.onMessage(ev.data)
    ws.onopen = () => {
      this.opened = true
      const mic = this.micCtx!
      const node = new AudioWorkletNode(mic, 'studio-voice-capture')
      node.port.onmessage = (ev: MessageEvent<Float32Array>) => {
        const { pcm, peak } = toPcm16(ev.data, mic.sampleRate, CAPTURE_HZ)
        this.micLevel = Math.min(1, peak * 2.5)
        if (ws.readyState === WebSocket.OPEN) ws.send(pcm.buffer)
      }
      source.connect(node)
      node.connect(mic.destination)
    }
    ws.onclose = () => {
      if (this.stopped) return
      if (!this.opened) void this.explainRefusal()
      else if (this.view.phase !== 'failed') this.set({ phase: 'ended', message: 'The voice service ended the conversation.' })
      this.release()
    }
  }

  /** A socket that never opened says nothing of why: ask the server. */
  private async explainRefusal() {
    let why = 'The voice service could not be reached.'
    try {
      const r = await fetch('/api/voice/status', { headers: OWN_REQUEST })
      const b = await r.json() as { answers?: boolean; detail?: string; error?: string }
      if (!r.ok && b.error) why = b.error
      else if (b.answers === false && b.detail) why = b.detail
    } catch { /* keep the plain reason */ }
    this.fail(why)
  }

  private fail(message: string) {
    this.set({ phase: 'failed', message, hearing: '' })
    this.release()
  }

  /** Stops the assistant's reply. */
  interrupt() {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ cmd: 'interrupt' }))
  }

  /** Ends the conversation. */
  stop() {
    if (this.stopped) return
    this.stopped = true
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ cmd: 'stop' }))
    this.release()
    if (this.view.phase !== 'failed') this.set({ phase: 'ended', message: undefined, hearing: '' })
  }

  private release() {
    this.stopPlayback()
    this.botSpeaking = false
    this.micLevel = 0
    this.head = 0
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
    this.analyser = null
    this.outGain = null
  }

  private stopPlayback() {
    for (const s of this.sources) { try { s.stop() } catch { /* already over */ } }
    this.sources = []
    this.playCursor = 0
    this.uttStarted = false
  }

  private play(utt: number, pcm: Int16Array) {
    const ctx = this.playCtx
    if (!ctx) return
    if (utt !== this.uttId) {
      // A new utterance cuts the one playing, unless that one was a remark
      // made while the person spoke: it plays out first.
      if (this.interjections.has(this.uttId)) this.uttStarted = false
      else this.stopPlayback()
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
    if (!this.uttStarted) {
      this.uttStarted = true
      this.send({ cmd: 'play_start', utt, delay_ms: (this.playCursor - now) * 1000 })
    }
    src.start(this.playCursor)
    this.playCursor += pcm.length / ctx.sampleRate
    this.sources.push(src)
    src.onended = () => { this.sources = this.sources.filter(s => s !== src) }
  }

  private send(cmd: object) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify(cmd))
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

  private putActivity(a: VoiceActivity) {
    const rest = this.view.activity.filter(x => x.id !== a.id)
    const done = rest.filter(x => x.state !== 'running').slice(-(MAX_DONE_ACTIVITY - 1))
    this.set({ activity: [...rest.filter(x => x.state === 'running'), ...done, a] })
  }

  private finishActivity(id: string, next: Partial<VoiceActivity>) {
    const a = this.view.activity.find(x => x.id === id)
    if (a) this.putActivity({ ...a, ...next })
  }

  /** One message from the service. */
  onMessage(data: unknown) {
    if (data instanceof ArrayBuffer) {
      if (data.byteLength < 4) return
      this.play(new DataView(data).getUint16(0, true), new Int16Array(data, 4, (data.byteLength - 4) >> 1))
      return
    }
    let m: Record<string, any>
    try { m = JSON.parse(String(data)) } catch { return }
    switch (m.type) {
      case 'info':
        if (m.code === 'loading') this.set({ phase: 'loading', message: m.message || 'The voice service is loading its models.' })
        break
      case 'ready':
        if (this.view.phase === 'connecting' || this.view.phase === 'loading') this.set({ phase: 'listening', message: undefined })
        break
      case 'head':
        this.head = Number(m.p?.[0]) || 0
        break
      case 'word':
        this.set({ hearing: this.view.hearing + String(m.raw ?? '') })
        break
      case 'endpoint':
        this.set({ hearing: '' })
        if (m.text) this.addTurn('you', String(m.text))
        break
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
      case 'search':
        this.putActivity({ id: `search-${m.turn}`, label: 'Searching the web', detail: String(m.query ?? ''), state: 'running' })
        break
      case 'search_done':
        this.finishActivity(`search-${m.turn}`, { state: m.n < 0 ? 'failed' : 'done', ms: m.ms, detail: m.n < 0 ? 'The search did not answer in time.' : `${m.n} results` })
        break
      case 'tool':
        this.onTool(m)
        break
      case 'duck':
        if (this.outGain && this.playCtx) this.outGain.gain.setTargetAtTime(Number(m.gain), this.playCtx.currentTime, 0.03)
        break
      case 'error':
        this.set({
          phase: 'failed', hearing: '',
          message: m.code === 'session_busy'
            ? 'Another conversation is using the voice service, which holds one at a time. Start again once it ends.'
            : m.code ? String(m.detail) : `The voice service failed (${m.where}): ${m.detail}`,
        })
        break
      case 'reset':
        this.addTurn('note', 'Started a new conversation')
        break
    }
  }

  private onTool(m: Record<string, any>) {
    const name = String(m.name ?? '')
    if (QUIET_TOOLS.has(name)) return
    const args = (m.args ?? {}) as Record<string, unknown>
    const result = (m.result ?? {}) as Record<string, unknown>
    const label = TOOL_LABEL[name] ?? name.replace(/_/g, ' ')
    // A task that runs on (ask_studio, ...) is reported when it starts,
    // with its task id, and again when it ends, by that id alone.
    if (args.task_id && Object.keys(args).length === 1 && m.turn == null) {
      this.finishActivity(String(args.task_id), result.error
        ? { state: 'failed', ms: m.ms, detail: String(result.error) }
        : { state: 'done', ms: m.ms })
      return
    }
    if (name === 'cancel_task' && result.ok && args.task_id) this.finishActivity(String(args.task_id), { state: 'failed', detail: 'Stopped' })
    const detail = typeof args.question === 'string' ? args.question : typeof args.task === 'string' ? args.task : undefined
    if (result.task_id && !result.error && !result.answer) {
      this.putActivity({ id: String(result.task_id), label, detail, state: 'running' })
      return
    }
    this.putActivity({ id: `tool-${this.nextId++}`, label, detail, state: result.error ? 'failed' : 'done', ms: m.ms })
  }
}
