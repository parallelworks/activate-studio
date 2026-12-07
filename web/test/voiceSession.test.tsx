import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { VoiceSession, cleanSpeech, toPcm16 } from '../src/voice/session'
import { VoicePanel } from '../src/components/VoicePanel'

/** A socket the test drives: what the page sent, and the service's side. */
class FakeSocket {
  static OPEN = 1
  readyState = 0
  binaryType = ''
  sent: (string | ArrayBuffer)[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onmessage: ((ev: { data: unknown }) => void) | null = null
  constructor(public url: string) {}
  send(d: string | ArrayBuffer) { this.sent.push(d) }
  close() { this.readyState = 3 }
  open() { this.readyState = 1; this.onopen?.() }
  event(m: object) { this.onmessage?.({ data: JSON.stringify(m) }) }
  commands() { return this.sent.filter((x): x is string => typeof x === 'string').map(x => JSON.parse(x)) }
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

function setup(media?: () => Promise<MediaStream>) {
  const sockets: FakeSocket[] = []
  const a = fakeAudio()
  const tracks = [track()]
  const s = new VoiceSession({
    socket: url => { const w = new FakeSocket(url); sockets.push(w); return w as unknown as WebSocket },
    media: media ?? (async () => ({ getTracks: () => tracks }) as unknown as MediaStream),
    audio: a.audio,
  })
  return { s, sockets, a, tracks }
}

beforeEach(() => {
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('AudioWorkletNode', class { port = { onmessage: null }; connect() {} })
  URL.createObjectURL = () => 'blob:worklet'
  URL.revokeObjectURL = () => {}
  HTMLCanvasElement.prototype.getContext = (() => null) as never
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe('VoiceSession', () => {
  it('opens the Studio\'s relay, and follows a turn from listening to the reply', async () => {
    const { s, sockets } = setup()
    await s.start()
    expect(sockets).toHaveLength(1)
    expect(sockets[0].url).toMatch(/^ws:\/\/[^/]+\/api\/voice\/ws$/)
    expect(s.view.phase).toBe('connecting')
    const w = sockets[0]
    w.open()
    w.event({ type: 'ready' })
    expect(s.view.phase).toBe('listening')
    w.event({ type: 'word', raw: 'What is' })
    w.event({ type: 'word', raw: ' our CAGE' })
    expect(s.view.hearing).toBe('What is our CAGE')
    w.event({ type: 'endpoint', text: 'What is our CAGE code?' })
    expect(s.view.hearing).toBe('')
    w.event({ type: 'reply_start' })
    expect(s.view.phase).toBe('thinking')
    w.event({ type: 'reply_delta', text: 'It is <|tts:pause|>7DVN5' })
    w.event({ type: 'reply_delta', text: ' (laugh) as filed.' })
    expect(s.view.phase).toBe('speaking')
    w.event({ type: 'reply_end' })
    expect(s.view.phase).toBe('listening')
    expect(s.view.turns.map(t => [t.who, t.text])).toEqual([['you', 'What is our CAGE code?'], ['assistant', 'It is 7DVN5 as filed.']])
  })

  it('marks a reply cut when the person talks over it', async () => {
    const { s, sockets } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'reply_start' })
    w.event({ type: 'reply_delta', text: 'The answer is long' })
    w.event({ type: 'stop_audio' })
    expect(s.view.phase).toBe('listening')
    expect(s.view.turns.at(-1)).toMatchObject({ who: 'assistant', cut: true })
  })

  it('shows a question to the Studio while it runs, and when it is answered', async () => {
    const { s, sockets } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    w.event({ type: 'tool', turn: 2, name: 'ask_studio', args: { question: 'Who is the contract POC?' }, result: { task_id: 's1' }, ms: 1 })
    expect(s.view.activity).toEqual([{ id: 's1', label: 'Asking the Studio', detail: 'Who is the contract POC?', state: 'running' }])
    w.event({ type: 'tool', turn: null, name: 'task_status', args: {}, result: {}, ms: 0 })
    w.event({ type: 'tool', turn: null, name: 'ask_studio', args: { task_id: 's1' }, result: { task_id: 's1', answer: 'Becca Pannone.' }, ms: 4200 })
    expect(s.view.activity).toEqual([{ id: 's1', label: 'Asking the Studio', detail: 'Who is the contract POC?', state: 'done', ms: 4200 }])
    w.event({ type: 'search', turn: 3, query: 'weather' })
    w.event({ type: 'search_done', turn: 3, n: -1, ms: 3000 })
    expect(s.view.activity.at(-1)).toMatchObject({ label: 'Searching the web', state: 'failed' })
  })

  it('plays speech in order, and says when each utterance starts', async () => {
    const { s, sockets, a } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    const frame = (utt: number, n: number) => { const b = new ArrayBuffer(4 + n * 2); new DataView(b).setUint16(0, utt, true); return b }
    s.onMessage(frame(7, 240))
    s.onMessage(frame(7, 240))
    expect(a.started).toHaveLength(2)
    expect(a.started[1]).toBeCloseTo(a.started[0] + 240 / 24000)
    expect(w.commands().filter(c => c.cmd === 'play_start')).toEqual([{ cmd: 'play_start', utt: 7, delay_ms: expect.any(Number) }])
    s.onMessage(frame(8, 240))
    expect(w.commands().filter(c => c.cmd === 'play_start').map(c => c.utt)).toEqual([7, 8])
  })

  it('says why: one conversation at a time, a refused or missing microphone, an address that does not answer', async () => {
    const { s, sockets } = setup()
    await s.start()
    sockets[0].open()
    sockets[0].event({ type: 'error', where: 'session', code: 'session_busy', detail: 'busy' })
    expect(s.view).toMatchObject({ phase: 'failed', message: expect.stringContaining('holds one at a time') })

    const denied = setup(async () => { throw Object.assign(new Error('denied'), { name: 'NotAllowedError' }) })
    await denied.s.start()
    expect(denied.s.view).toMatchObject({ phase: 'failed', message: expect.stringContaining('Microphone access was refused') })
    expect(denied.sockets).toHaveLength(0)

    for (const name of ['NotFoundError', 'OverconstrainedError']) {
      const none = setup(async () => { throw Object.assign(new Error('Invalid constraint'), { name }) })
      await none.s.start()
      expect(none.s.view).toMatchObject({ phase: 'failed', message: expect.stringContaining('No microphone was found.') })
    }

    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ service: 'http://127.0.0.1:8770', answers: false, detail: 'Nothing answers at 127.0.0.1:8770.' }))))
    const gone = setup()
    await gone.s.start()
    gone.sockets[0].onclose?.()
    await vi.waitFor(() => expect(gone.s.view).toMatchObject({ phase: 'failed', message: 'Nothing answers at 127.0.0.1:8770.' }))
  })

  it('says where the page has no microphone to offer', async () => {
    const a = fakeAudio()
    vi.stubGlobal('isSecureContext', false)
    const insecure = new VoiceSession({ audio: a.audio, socket: () => { throw new Error('no socket expected') } })
    await insecure.start()
    expect(insecure.view).toMatchObject({ phase: 'failed', message: expect.stringContaining('only to pages on https') })
    vi.stubGlobal('isSecureContext', true)
    vi.stubGlobal('navigator', { ...navigator, mediaDevices: undefined })
    const noMic = new VoiceSession({ audio: a.audio, socket: () => { throw new Error('no socket expected') } })
    await noMic.start()
    expect(noMic.view).toMatchObject({ phase: 'failed', message: 'This window offers no microphone. Open the Studio in a browser to talk with it.' })
    expect(a.contexts.every(c => c.closed)).toBe(true)
  })

  it('ends: tells the service, lets go of the microphone and the audio', async () => {
    const { s, sockets, tracks, a } = setup()
    await s.start()
    const w = sockets[0]
    w.open()
    s.interrupt()
    s.stop()
    expect(w.commands()).toEqual([{ cmd: 'interrupt' }, { cmd: 'stop' }])
    expect(tracks[0].stop).toHaveBeenCalled()
    expect(a.contexts.every(c => c.closed)).toBe(true)
    expect(s.view.phase).toBe('ended')
  })

  it('converts the microphone to 16 kHz, each sample the mean of those it stands for', () => {
    const f = new Float32Array([0.3, 0.3, 0.3, -0.6, -0.6, -0.6])
    const { pcm, peak } = toPcm16(f, 48000, 16000)
    expect(Array.from(pcm)).toEqual([Math.trunc(0.3 * 32767), Math.trunc(-0.6 * 32767)])
    expect(peak).toBeCloseTo(0.6)
    expect(cleanSpeech('Hi <|a:b|>there <|tts')).toBe('Hi there')
  })
})

describe('VoicePanel', () => {
  it('shows the state, what was said and what the assistant does, with Interrupt while it speaks', async () => {
    const { s, sockets } = setup()
    await s.start()
    const onClose = vi.fn()
    render(<VoicePanel session={s} onRestart={vi.fn()} onClose={onClose} />)
    expect(screen.getByRole('status').textContent).toBe('Connecting')
    const w = sockets[0]
    act(() => { w.open(); w.event({ type: 'ready' }) })
    expect(screen.getByRole('status').textContent).toBe('Listening')
    expect(screen.getByText(/Speak when you are ready/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Interrupt' })).toBeDisabled()
    act(() => {
      w.event({ type: 'endpoint', text: 'Who is our contract POC?' })
      w.event({ type: 'tool', turn: 1, name: 'ask_studio', args: { question: 'contract POC' }, result: { task_id: 's1' }, ms: 1 })
      w.event({ type: 'reply_start' })
      w.event({ type: 'reply_delta', text: 'Let me check.' })
    })
    expect(screen.getByRole('status').textContent).toBe('Speaking')
    expect(screen.getByText('Who is our contract POC?')).toBeInTheDocument()
    expect(screen.getByText('Let me check.')).toBeInTheDocument()
    expect(screen.getByText('Asking the Studio')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Interrupt' }))
    expect(w.commands()).toContainEqual({ cmd: 'interrupt' })
    fireEvent.click(screen.getByRole('button', { name: 'End' }))
    expect(w.commands()).toContainEqual({ cmd: 'stop' })
    expect(onClose).toHaveBeenCalled()
  })

  it('offers Start again once a conversation stopped', async () => {
    const { s, sockets } = setup()
    await s.start()
    const onRestart = vi.fn()
    render(<VoicePanel session={s} onRestart={onRestart} onClose={vi.fn()} />)
    act(() => { sockets[0].open(); sockets[0].event({ type: 'error', where: 'asr connect', detail: 'refused' }) })
    expect(screen.getByRole('status').textContent).toBe('Voice stopped')
    expect(screen.getByText('The voice service failed (asr connect): refused')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Start again' }))
    expect(onRestart).toHaveBeenCalled()
  })
})
