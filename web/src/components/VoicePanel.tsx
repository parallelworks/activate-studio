import { useEffect, useRef, useState } from 'react'
import { Button, Loader, StatusDot, type BadgeVariant } from '@parallelworks/ui'
import { VoiceSession, type VoicePhase, type VoiceView } from '../voice/session'

/**
 * Voice conversations, a feature preview: a card under the chat's controls
 * while a spoken conversation runs. It shows the conversation's state, a
 * level meter for both voices, what was said, and what the assistant is
 * doing for its reply (asking the Studio, searching). The conversation is
 * the session's (voice/session.ts); the chat starts it from its Voice
 * button, since the speaker may only start from a click.
 */

const PHASE: Record<VoicePhase, { text: string; tone: BadgeVariant; pulse?: boolean; off?: boolean }> = {
  connecting: { text: 'Connecting', tone: 'info', pulse: true },
  loading: { text: 'Loading the voice models', tone: 'info', pulse: true },
  listening: { text: 'Listening', tone: 'success' },
  thinking: { text: 'Thinking', tone: 'info', pulse: true },
  speaking: { text: 'Speaking', tone: 'accent' },
  ended: { text: 'Conversation ended', tone: 'muted', off: true },
  failed: { text: 'Voice stopped', tone: 'error' },
}

const live = (p: VoicePhase) => p !== 'ended' && p !== 'failed'

/** Starts a conversation; call it from the click that asks for one. */
export function startVoice(): VoiceSession {
  const s = new VoiceSession()
  void s.start()
  return s
}

export function VoicePanel({ session, onRestart, onClose }: { session: VoiceSession; onRestart: () => void; onClose: () => void }) {
  const [view, setView] = useState<VoiceView>(session.view)
  useEffect(() => {
    setView(session.view)
    return session.subscribe(setView)
  }, [session])
  const turnsRef = useRef<HTMLDivElement>(null)
  // The latest words in view as they come.
  useEffect(() => {
    const el = turnsRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [view.turns, view.hearing])

  const ph = PHASE[view.phase]
  const running = live(view.phase)
  return (
    <section className="voice-panel" aria-label="Voice conversation" data-testid="voice-panel" data-phase={view.phase}>
      <div className="voice-head">
        <StatusDot variant={ph.tone} pulse={ph.pulse} off={ph.off} size={8} />
        <span className="voice-phase" role="status">{ph.text}</span>
        <span className="voice-preview-tag">Preview</span>
      </div>
      <VoiceMeter session={session} running={running} />
      {view.message && <p className={view.phase === 'failed' ? 'voice-message failed' : 'voice-message'}>{view.message}</p>}
      {(view.turns.length > 0 || view.hearing) && (
        <div className="voice-turns" ref={turnsRef} aria-live="polite">
          {view.turns.map(t => (
            <p key={t.id} className={`voice-turn ${t.who}${t.cut ? ' cut' : ''}`}>
              {t.who !== 'note' && <span className="voice-who">{t.who === 'you' ? 'You' : 'Assistant'}</span>}
              <span className="voice-text">{t.text}{t.cut ? ' …' : ''}</span>
            </p>
          ))}
          {view.hearing && (
            <p className="voice-turn you hearing">
              <span className="voice-who">You</span>
              <span className="voice-text">{view.hearing}</span>
            </p>
          )}
        </div>
      )}
      {view.turns.length === 0 && !view.hearing && view.phase === 'listening' && (
        <p className="voice-hint">Speak when you are ready. Ask about anything in this Studio's libraries.</p>
      )}
      {view.activity.length > 0 && (
        <ul className="voice-activity">
          {view.activity.map(a => (
            <li key={a.id} className={a.state}>
              <span className="voice-activity-mark" aria-hidden="true">
                {a.state === 'running' ? <Loader inline decorative size={12} /> : a.state === 'done' ? '✓' : '!'}
              </span>
              <span className="voice-activity-label">{a.label}</span>
              {a.detail && <span className="voice-activity-detail" title={a.detail}>{a.detail}</span>}
              {a.ms != null && a.state !== 'running' && <span className="voice-activity-ms">{(a.ms / 1000).toFixed(1)} s</span>}
            </li>
          ))}
        </ul>
      )}
      <div className="voice-foot">
        {running
          ? <>
              <Button variant="secondary" size="sm" disabled={view.phase !== 'speaking' && view.phase !== 'thinking'} onClick={() => session.interrupt()}>Interrupt</Button>
              <Button size="sm" onClick={() => { session.stop(); onClose() }}>End</Button>
            </>
          : <>
              <Button variant="secondary" size="sm" onClick={onClose}>Close</Button>
              <Button size="sm" onClick={onRestart}>Start again</Button>
            </>}
      </div>
    </section>
  )
}

/** The meter's bar width and gap, in CSS pixels, and how often it moves on. */
const BAR = 3
const GAP = 3
const STEP_MS = 45

/** A color as the page computes it, in a form any canvas takes: a color()
 *  in sRGB, as a color-mix() token gives, becomes rgb(). */
export function canvasColor(c: string, fallback: string): string {
  const m = /^color\(srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/.exec(c)
  if (m) return `rgb(${m.slice(1, 4).map(v => Math.round(Number(v) * 255)).join(', ')})`
  return c || fallback
}

/**
 * A level meter for both voices: bars that move from right to left, as tall
 * as the voice that was loudest at that moment. Both are drawn in the
 * theme's accent, read from the page so the meter follows light, dark and
 * a custom accent: the person's voice at full strength, the assistant's
 * lighter, and quiet as faint dots.
 */
export function VoiceMeter({ session, running }: { session: VoiceSession; running: boolean }) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const inkRef = useRef<HTMLSpanElement>(null)
  useEffect(() => {
    const canvas = canvasRef.current
    const ctx = canvas?.getContext('2d')
    if (!canvas || !ctx) return
    const hist: { v: number; who: 0 | 1 }[] = []
    let you = 0, bot = 0, last = 0, raf = 0
    let ink = '#171717'
    let inkAt = -1e9
    const draw = (t: number) => {
      raf = requestAnimationFrame(draw)
      const w = canvas.clientWidth, h = canvas.clientHeight
      if (!w || !h) return
      const dpr = Math.min(2, window.devicePixelRatio || 1)
      if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
        canvas.width = Math.round(w * dpr)
        canvas.height = Math.round(h * dpr)
      }
      if (t - inkAt > 500 && inkRef.current) {
        inkAt = t
        ink = canvasColor(getComputedStyle(inkRef.current).color, ink)
      }
      const n = Math.max(1, Math.floor((w + GAP) / (BAR + GAP)))
      if (t - last >= STEP_MS || hist.length === 0) {
        last = t
        const lv = running ? session.levels() : { you: 0, assistant: 0 }
        // A fast rise and a slower fall, so a syllable shows and the bars settle.
        you += (lv.you - you) * (lv.you > you ? 0.6 : 0.25)
        bot += (lv.assistant - bot) * (lv.assistant > bot ? 0.6 : 0.25)
        hist.push(bot > you ? { v: bot, who: 1 } : { v: you, who: 0 })
        while (hist.length > n) hist.shift()
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, w, h)
      ctx.fillStyle = ink
      const x0 = w - hist.length * (BAR + GAP) + GAP
      for (let i = 0; i < hist.length; i++) {
        const { v, who } = hist[i]
        const quiet = v < 0.04
        const bh = quiet ? BAR : Math.max(BAR, Math.min(h, (0.12 + 0.88 * Math.sqrt(v)) * h))
        ctx.globalAlpha = quiet ? 0.2 : who === 1 ? 0.45 : 1
        const x = x0 + i * (BAR + GAP), y = (h - bh) / 2
        ctx.beginPath()
        if (ctx.roundRect) ctx.roundRect(x, y, BAR, bh, BAR / 2)
        else ctx.rect(x, y, BAR, bh)
        ctx.fill()
      }
      ctx.globalAlpha = 1
    }
    raf = requestAnimationFrame(draw)
    return () => cancelAnimationFrame(raf)
  }, [session, running])
  return (
    <div className="voice-meter" aria-hidden="true">
      <canvas ref={canvasRef} />
      <span ref={inkRef} className="voice-meter-ink" />
    </div>
  )
}
