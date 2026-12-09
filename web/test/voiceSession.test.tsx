import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { ASK_TOOL, VoiceSession, cleanSpeech, toPcm16, type VoiceAsk } from '../src/voice/session'
import { askChat, currentAnswerer, releaseAnswerer, replyTo, setAnswerer, speakable, voiceInstructions, type Answerer } from '../src/voice/answer'
import { clearVoiceMode, endVoiceMode, startVoiceMode, voiceMode } from '../src/voice/mode'
import { VoiceBar } from '../src/components/VoiceMode'

/** A socket the test drives: what the page sent, and the service's side. */
class FakeSocket {
  static OPEN = 1
  static CONNECTING = 0
  readyState = 0
  sent: string[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onmessage: ((ev: { data: unknown }) => void) | null = null
  constructor(public url: string) {}
  send(d: string) { this.sent.push(d) }
  close() { this.readyState = 3 }
  open() { this.readyState = 1; this.onopen?.() }
  event(m: object) { this.onmessage?.({ data: JSON.stringify(m) }) }
  events() { return this.sent.map(x => JSON.parse(x)) }
  of(type: string) { return this.events().filter(e => e.type === type) }
}

/** Enough of Web Audio for the session: what it played and when. */
function fakeAudio() {
  const started: number[] = []
  const contexts: { rate?: number; closed: boolean }[] = []
  const audio = (rate?: number) => {
    const rec = { rate, closed: false }
    contexts.push(rec)
    const node = () => ({ connect: vi.fn() })
    return {
      sampleRate: rate ?? 48000, currentTime: 0, destination: {},
      resume: async () => {}, close: async () => { rec.closed = true },
      createAnalyser: () => ({ ...node(), fftSize: 0, smoothingTimeConstant: 0, getFloatTimeDomainData: (b: Float32Array) => b.fill(0.1) }),
      createGain: () => ({ ...node(), gain: { setTargetAtTime: vi.fn() } }),
      createMediaStreamSource: () => node(),
      audioWorklet: { addModule: async () => {} },
      createBuffer: (_c: number, n: number) => { const d = new Float32Array(n); return { getChannelData: () => d } },
      createBufferSource: () => ({ ...node(), buffer: null, stop: vi.fn(), start: (t: number) => { started.push(t) }, onended: null }),
    } as unknown as AudioContext
  }
  return { audio, started, contexts }
}

const track = () => ({ stop: vi.fn() })
let worklets: { port: { onmessage: ((ev: { data: Float32Array }) => void) | null } }[] = []

function setup(answer?: (ask: VoiceAsk) => Promise<string>, media?: () => Promise<MediaStream>) {
  const sockets: FakeSocket[] = []
  const a = fakeAudio()
  const tracks = [track()]
  const asks: VoiceAsk[] = []
  const s = new VoiceSession({
    instructions: 'Be the voice.',
    answer: answer ?? (async ask => { asks.push(ask); return 'It is 7DVN5.' }),
    socket: url => { const w = new FakeSocket(url); sockets.push(w); return w as unknown as WebSocket },
    media: media ?? (async () => ({ getTracks: () => tracks }) as unknown as MediaStream),
    audio: a.audio,
  })
  return { s, sockets, a, tracks, asks }
}

const call = (callId: string, args: object) => ({
  type: 'response.event', delegation_id: 'd1',
  event: { type: 'response.output_item.done', item: { type: 'function_call', call_id: callId, name: ASK_TOOL, arguments: JSON.stringify(args) } },
})

const flush = () => act(async () => { await new Promise(r => setTimeout(r, 0)) })

beforeEach(() => {
  worklets = []
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('AudioWorkletNode', class { port = { onmessage: null }; constructor() { worklets.push(this as never) } connect() {} })
  URL.createObjectURL = () => 'blob:worklet'
  URL.revokeObjectURL = () => {}
  HTMLCanvasElement.prototype.getContext = (() => null) as never
  vi.stubGlobal('isSecureContext', true)
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.useRealTimers(); endVoiceMode(); clearVoiceMode() })

describe('VoiceSession', () => {
  it('starts a live session with the one background tool, and sends the microphone only once it has started', async () => {
    const { s, sockets } = setup()
    await s.start()
    expect(sockets[0].url).toMatch(/^ws:\/\/[^/]+\/api\/voice\/ws$/)
    const w = sockets[0]
    w.open()
    const [start] = w.of('session.start')
    expect(start.session).toMatchObject({
      instructions: 'Be the voice.',
      audio: { format: { type: 'audio/pcm', rate: 24000 } },
      speakrail: { events: true, playback_ack: true, async_tools: [ASK_TOOL] },
    })
    expect(start.session.delegation.responses.tools.map((t: { name: string }) => t.name)).toEqual([ASK_TOOL])
    expect(start.session.speakrail.default_tools).toBeUndefined()
    expect(worklets).toHaveLength(0)
    w.event({ type: 'session.started', session: { id: 'sess_1' } })
    expect(s.view.phase).toBe('listening')
    expect(worklets).toHaveLength(1)
    worklets[0].port.onmessage!({ data: new Float32Array([0, 0.5, -0.5]) })
    const [audio] = w.of('session.input_audio.append')
    expect(typeof audio.audio).toBe('string')
  })

  it('follows a turn from what it hears to the spoken reply, and says when the reply starts playing', async () => {
    const { s, sockets, a } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'session.started' })
    w.event({ type: 'speakrail.word', raw: 'What is' })
    w.event({ type: 'speakrail.word', raw: ' our CAGE' })
    expect(s.view.hearing).toBe('What is our CAGE')
    w.event({ type: 'speakrail.endpoint', turn: 1, text: 'What is our CAGE code?' })
    expect(s.view.hearing).toBe('')
    w.event({ type: 'speakrail.reply_start', turn: 1, utt: 3 })
    w.event({ type: 'speakrail.reply_delta', text: 'Let me <|tts:pause|>check' })
    w.event({ type: 'speakrail.reply_delta', text: ' (laugh) that.' })
    expect(s.view.phase).toBe('speaking')
    w.event({ type: 'session.output_audio.delta', utt: 3, delta: btoa('\x01\x00\x02\x00') })
    w.event({ type: 'session.output_audio.delta', utt: 3, delta: btoa('\x01\x00\x02\x00') })
    expect(a.started).toHaveLength(2)
    expect(w.of('speakrail.played')).toEqual([{ type: 'speakrail.played', utt: 3, delay_ms: 8 }])
    w.event({ type: 'speakrail.reply_end', turn: 1 })
    expect(s.view.phase).toBe('listening')
    expect(s.view.turns.map(t => [t.who, t.text])).toEqual([['you', 'What is our CAGE code?'], ['assistant', 'Let me check that.']])
  })

  it('hands a request to the chat with the person\'s own words, and returns the answer as the tool\'s result', async () => {
    const { s, sockets, asks } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'session.started' })
    w.event({ type: 'speakrail.endpoint', turn: 1, text: 'I am on the darpa proposal' })
    w.event({ type: 'speakrail.endpoint', turn: 2, text: 'what is its due date' })
    w.event({ type: 'speakrail.endpoint', turn: 2, text: 'what is its due date?' })
    w.event(call('call_1', { request: 'What is the due date of the DARPA proposal?' }))
    expect(s.view.tasks).toMatchObject([{ state: 'running', text: 'I am on the darpa proposal what is its due date?' }])
    await flush()
    expect(asks[0]).toMatchObject({ heard: 'I am on the darpa proposal what is its due date?', request: 'What is the due date of the DARPA proposal?' })
    const [out] = w.of('response.item.create')
    expect(out.item).toEqual({ type: 'function_call_output', call_id: 'call_1', output: JSON.stringify({ answer: 'It is 7DVN5.' }) })
    expect(w.of('response.create')).toHaveLength(1)
    expect(s.view.tasks).toMatchObject([{ state: 'done' }])
    // The next request takes only what was said since.
    w.event({ type: 'speakrail.endpoint', turn: 3, text: 'and the page limit' })
    w.event(call('call_2', { request: 'page limit' }))
    await flush()
    expect(asks[1].heard).toBe('and the page limit')
  })

  it('reports a failed request as the tool\'s error, and stops one the voice cancels', async () => {
    let abort: AbortSignal | null = null
    const { s, sockets } = setup(async ask => {
      if (ask.request === 'fail') throw new Error('No chat is open to ask in.')
      abort = ask.signal
      return new Promise(() => {})
    })
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'session.started' })
    w.event(call('call_1', { request: 'fail' }))
    await flush()
    expect(JSON.parse(w.of('response.item.create')[0].item.output)).toEqual({ error: 'No chat is open to ask in.' })
    w.event(call('call_2', { request: 'long' }))
    await flush()
    w.event({ type: 'speakrail.task_cancelled', call_id: 'call_2' })
    expect(abort!.aborted).toBe(true)
    expect(s.view.tasks.at(-1)).toMatchObject({ state: 'stopped' })
    expect(w.of('response.item.create')).toHaveLength(1)
  })

  it('mutes, interrupts and ends with the protocol\'s events', async () => {
    const { s, sockets, tracks, a } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'session.started' })
    s.setMuted(true)
    expect(s.view.muted).toBe(true)
    s.interrupt()
    s.stop()
    expect(w.events().slice(1).map(e => e.type)).toEqual(['session.input_audio.mute', 'speakrail.interrupt', 'session.close'])
    expect(tracks[0].stop).toHaveBeenCalled()
    expect(a.contexts.every(c => c.closed)).toBe(true)
    expect(s.view.phase).toBe('ended')
  })

  it('says when the service is busy with another conversation, and ends', async () => {
    const { s, sockets } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'error', error: { code: 'session_busy', message: 'Another session is active' } })
    expect(s.view.phase).toBe('failed')
    expect(s.view.message).toContain('holds one at a time')
  })

  it('says when the voice service is too old for background requests', async () => {
    const { s, sockets } = setup()
    await s.start()
    sockets[0].open()
    sockets[0].event({ type: 'error', error: { code: 'unknown_parameter', message: "unknown speakrail options: ['async_tools']", param: 'session.speakrail' } })
    expect(s.view.phase).toBe('failed')
    expect(s.view.message).toContain('Update the speakrail workflow')
  })

  it('keeps going after an error that ends nothing', async () => {
    const { s, sockets } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'session.started' })
    w.event({ type: 'error', error: { code: 'engine_error', message: 'tts: slow' } })
    expect(s.view.phase).toBe('listening')
    expect(s.view.turns.at(-1)).toMatchObject({ who: 'note', text: 'tts: slow' })
  })

  it('says what is missing when the service is behind an ACTIVATE sign-in', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ answers: false, detail: 'Connect ACTIVATE to use it.', needs: 'activate', platform: 'platform.example' })))
    const { s, sockets } = setup()
    await s.start()
    sockets[0].onclose?.()
    await vi.waitFor(() => expect(s.view.phase).toBe('failed'))
    expect(s.view.message).toBe('Connect ACTIVATE to use it.')
    expect(s.view.needsActivate).toEqual({ host: 'platform.example' })
  })

  it('explains a refused microphone', async () => {
    const { s } = setup(undefined, async () => { throw Object.assign(new Error('no'), { name: 'NotAllowedError' }) })
    await s.start()
    expect(s.view.phase).toBe('failed')
    expect(s.view.message).toContain('Microphone access was refused')
  })

  it('cleans speech markup and converts audio', () => {
    expect(cleanSpeech('Hi <|tts:pause|>there (sigh) you')).toBe('Hi there you')
    const { pcm, peak } = toPcm16(new Float32Array([0, 1, -1, 0.5]), 48000, 24000)
    expect(Array.from(pcm)).toEqual([16383, -8191])
    expect(peak).toBe(0.5)
  })
})

/** A chat the test answers in. */
function chat(id: string | null, messages: Answerer['messages'] = []): Answerer & { sent: string[] } {
  const a = { conversationId: id, busy: false, messages: [...messages], sent: [] as string[], send(t: string) { a.sent.push(t) }, stop: vi.fn() }
  return a
}

describe('askChat', () => {
  afterEach(() => { setAnswerer('studio', null); setAnswerer('pwcode', null) })

  it('sends the words into the open chat and resolves with the reply once it is written', async () => {
    vi.useFakeTimers()
    const a = chat('c1', [{ role: 'user', content: 'hi' }, { role: 'assistant', content: 'Hello.' }])
    setAnswerer('studio', a)
    const got = askChat('what is our CAGE code', new AbortController().signal)
    await vi.advanceTimersByTimeAsync(300)
    expect(a.sent).toEqual(['what is our CAGE code'])
    a.busy = true
    a.messages.push({ role: 'user', content: 'what is our CAGE code' })
    await vi.advanceTimersByTimeAsync(3000)
    a.messages.push({ role: 'assistant', content: 'The CAGE code is **7DVN5**.' })
    a.busy = false
    await vi.advanceTimersByTimeAsync(2000)
    await expect(got).resolves.toBe('The CAGE code is **7DVN5**.')
  })

  it('waits for a reply being written before sending, and stops the reply when aborted', async () => {
    vi.useFakeTimers()
    const a = chat('c1')
    a.busy = true
    setAnswerer('studio', a)
    const stop = new AbortController()
    const got = askChat('next', stop.signal)
    await vi.advanceTimersByTimeAsync(1000)
    expect(a.sent).toEqual([])
    a.busy = false
    await vi.advanceTimersByTimeAsync(300)
    expect(a.sent).toEqual(['next'])
    stop.abort()
    await expect(got).rejects.toThrow()
    expect(a.stop).toHaveBeenCalled()
  })

  it('reads the reply from the pw code session a new chat passes to', async () => {
    vi.useFakeTimers()
    const studio = chat(null)
    setAnswerer('studio', studio)
    const got = askChat('list my runs', new AbortController().signal)
    await vi.advanceTimersByTimeAsync(300)
    expect(studio.sent).toEqual(['list my runs'])
    releaseAnswerer('studio', studio)
    const pw = chat('c9', [{ role: 'user', content: 'list my runs' }, { role: 'assistant', parts: [{ kind: 'text', text: 'Checking.' }] }])
    pw.busy = true
    setAnswerer('pwcode', pw)
    expect(currentAnswerer()).toBe(pw)
    await vi.advanceTimersByTimeAsync(2000)
    pw.messages.push({ role: 'assistant', content: 'You have two runs.' })
    pw.busy = false
    await vi.advanceTimersByTimeAsync(2000)
    await expect(got).resolves.toBe('You have two runs.')
  })

  it('takes a hidden chat\'s release as nothing when another has registered since', () => {
    const one = chat('a'), two = chat('b')
    setAnswerer('pwcode', one)
    setAnswerer('pwcode', two)
    releaseAnswerer('pwcode', one)
    expect(currentAnswerer()).toBe(two)
  })
})

describe('what is spoken', () => {
  it('takes Markdown out and says what stays on screen', () => {
    const md = '## Result\n\nThe **CAGE** code is `7DVN5` ([source](https://x.example/a)).\n\n- first item\n- second item.\n\n```bash\nls\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nSee https://example.com for more [1].'
    expect(speakable(md)).toBe('Result.\nThe CAGE code is 7DVN5 (source).\nfirst item.\nsecond item.\nSee a link for more.\n(The chat also shows a code block and a table.)')
  })

  it('cuts a long answer at a sentence and says the rest is in the chat', () => {
    const long = Array.from({ length: 40 }, (_, i) => `Sentence number ${i} is here.`).join(' ')
    const out = speakable(long, 200)
    expect(out.length).toBeLessThan(260)
    expect(out).toMatch(/here\.\n\(The answer goes on in the chat\.\)$/)
  })

  it('finds the reply to the person\'s message', () => {
    const msgs = [{ role: 'user', content: 'a' }, { role: 'assistant', content: 'A' }, { role: 'user', content: 'b' }, { role: 'assistant', content: 'step' }, { role: 'assistant', content: 'B' }]
    expect(replyTo(msgs, 'b')).toBe('B')
    expect(replyTo(msgs, 'a')).toBe('B')
    expect(replyTo(msgs.slice(0, 3), 'b')).toBeNull()
  })

  it('tells the voice what it is and what the chat holds', () => {
    const text = voiceInstructions([{ role: 'user', content: 'What is our UEI?' }, { role: 'assistant', content: 'It is **G734PGDYFZY3**.' }])
    expect(text).toContain('call ask_assistant')
    expect(text).toContain('User: What is our UEI? / Assistant: It is G734PGDYFZY3.')
    expect(voiceInstructions([])).not.toContain('The chat so far')
  })
})

describe('voice mode', () => {
  afterEach(() => { setAnswerer('studio', null) })

  it('binds to the chat its first request makes, and ends when another chat is opened', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('navigator', { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [] }) } })
    vi.stubGlobal('AudioContext', class { sampleRate = 24000; currentTime = 0; destination = {}; audioWorklet = { addModule: async () => {} }; resume() { return Promise.resolve() } close() { return Promise.resolve() } createAnalyser() { return { connect() {}, getFloatTimeDomainData() {} } } createGain() { return { connect() {}, gain: {} } } createMediaStreamSource() { return { connect() {} } } })
    setAnswerer('studio', chat(null))
    const s = startVoiceMode()
    expect(voiceMode()?.conversationId).toBeNull()
    setAnswerer('studio', chat('new-1'))
    expect(voiceMode()?.conversationId).toBe('new-1')
    expect(voiceMode()?.session).toBe(s)
    setAnswerer('studio', chat('other'))
    await vi.advanceTimersByTimeAsync(2500)
    expect(voiceMode()).toBeNull()
  })

  it('draws the bar with the request running in the chat, and its controls', async () => {
    vi.stubGlobal('navigator', { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [] }) } })
    vi.stubGlobal('AudioContext', class { sampleRate = 24000; currentTime = 0; destination = {}; audioWorklet = { addModule: async () => {} }; resume() { return Promise.resolve() } close() { return Promise.resolve() } createAnalyser() { return { connect() {}, getFloatTimeDomainData() {} } } createGain() { return { connect() {}, gain: {} } } createMediaStreamSource() { return { connect() {} } } })
    const sockets: FakeSocket[] = []
    vi.stubGlobal('WebSocket', class extends FakeSocket { constructor(u: string) { super(u); sockets.push(this) } })
    setAnswerer('studio', chat('c1'))
    const s = startVoiceMode()
    await flush()
    const canvas = { current: document.createElement('div') }
    render(<VoiceBar canvas={canvas} />)
    act(() => {
      sockets[0].open()
      sockets[0].event({ type: 'session.started' })
      sockets[0].event({ type: 'speakrail.endpoint', turn: 1, text: 'what is our CAGE code' })
      sockets[0].event(call('call_1', { request: 'CAGE code' }))
    })
    const bar = screen.getByTestId('voice-bar')
    expect(bar.dataset.phase).toBe('listening')
    expect(screen.getByTestId('voice-task').textContent).toContain('what is our CAGE code')
    expect(canvas.current.classList.contains('voice-on')).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: 'Mute' }))
    expect(s.view.muted).toBe(true)
    expect(screen.getByRole('status').textContent).toBe('Muted')
    fireEvent.click(screen.getByRole('button', { name: 'End' }))
    expect(voiceMode()).toBeNull()
    expect(screen.queryByTestId('voice-bar')).toBeNull()
  })
})
