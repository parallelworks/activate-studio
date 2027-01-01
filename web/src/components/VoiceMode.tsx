import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { Button, Loader, StatusDot, type BadgeVariant } from '@parallelworks/ui'
import { useAppConfig } from '../config'
import { ConnectActivate } from './ConnectActivate'
import { endVoiceMode, clearVoiceMode, startVoiceMode, useVoiceMode } from '../voice/mode'
import type { VoicePhase, VoiceSession, VoiceView } from '../voice/session'
import { dockedComposers } from '../chat/composerBox'

/**
 * Voice mode, a feature preview: the person talks in the open chat in place
 * of typing. The Voice button sits in the chat's composer, beside its send
 * button; the bar over the composer shows the conversation while it runs:
 * whether the voice listens or speaks, both voices' levels, what was last
 * said, and what the assistant is doing in the chat, with Mute and End.
 * What is asked and answered shows in the chat itself (voice/answer.ts).
 */

const PHASE: Record<VoicePhase, { text: string; tone: BadgeVariant; pulse?: boolean; off?: boolean }> = {
  connecting: { text: 'Connecting', tone: 'info', pulse: true },
  loading: { text: 'Loading the voice models', tone: 'info', pulse: true },
  listening: { text: 'Listening', tone: 'success' },
  thinking: { text: 'Listening', tone: 'success' },
  speaking: { text: 'Speaking', tone: 'accent' },
  ended: { text: 'Voice ended', tone: 'muted', off: true },
  failed: { text: 'Voice stopped', tone: 'error' },
}

const MIC = <svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true"><rect x="5.5" y="1.5" width="5" height="8" rx="2.5"/><path d="M3 7.5a5 5 0 0 0 10 0M8 12.5v2M5.5 14.5h5"/></svg>

/** The composer's Voice button: starts voice mode on the open chat, or a
 *  new one, and ends it. Shown where the preview is offered. */
export function VoiceButton() {
  const cfg = useAppConfig()
  const mode = useVoiceMode()
  if (!cfg.features?.voice?.enabled) return null
  const on = !!mode?.session.active
  return (
    <button type="button" className={on ? 'composer-voice on' : 'composer-voice'} aria-pressed={on}
      aria-label={on ? 'End voice' : 'Voice'} title={on ? 'End voice mode' : 'Talk in this chat in place of typing (feature preview)'}
      onClick={() => { if (on) endVoiceMode(); else startVoiceMode() }}>
      {MIC}
    </button>
  )
}

function useView(session: VoiceSession): VoiceView {
  const [view, setView] = useState<VoiceView>(session.view)
  useEffect(() => {
    setView(session.view)
    return session.subscribe(setView)
  }, [session])
  return view
}

/** Where the bar goes: over the composer shown in the canvas, as wide as it. */
function useDock(canvas: RefObject<HTMLElement | null>) {
  const [dock, setDock] = useState<{ left: number; width: number; bottom: number } | null>(null)
  useLayoutEffect(() => {
    let raf = 0, last = ''
    const place = () => {
      raf = window.setTimeout(place, 300) as unknown as number
      const c = canvas.current
      if (!c) return
      const box = dockedComposers(c).find(el => el.offsetParent !== null)
      if (!box) { if (last) { last = ''; setDock(null) } return }
      const a = c.getBoundingClientRect(), b = box.getBoundingClientRect()
      const next = { left: Math.round(b.left - a.left), width: Math.round(b.width), bottom: Math.round(a.bottom - b.top + 8) }
      const key = `${next.left}/${next.width}/${next.bottom}`
      if (key !== last) { last = key; setDock(next) }
    }
    place()
    return () => window.clearTimeout(raf)
  }, [canvas])
  return dock
}

/** The bar over the composer while voice mode runs, or after it stopped
 *  with something to say. */
export function VoiceBar({ canvas }: { canvas: RefObject<HTMLElement | null> }) {
  const mode = useVoiceMode()
  const dock = useDock(canvas)
  if (!mode) return null
  return <Bar session={mode.session} dock={dock} canvas={canvas} />
}

function Bar({ session, dock, canvas }: { session: VoiceSession; dock: { left: number; width: number; bottom: number } | null; canvas: RefObject<HTMLElement | null> }) {
  const view = useView(session)
  // The composer's dock makes room for the bar (styles.css, .voice-on).
  const barRef = useRef<HTMLElement>(null)
  useLayoutEffect(() => {
    const c = canvas.current, bar = barRef.current
    if (!c || !bar) return
    c.classList.add('voice-on')
    const size = () => c.style.setProperty('--voice-bar-h', `${bar.offsetHeight}px`)
    size()
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(size)
    ro?.observe(bar)
    return () => {
      ro?.disconnect()
      c.classList.remove('voice-on')
      c.style.removeProperty('--voice-bar-h')
    }
  }, [canvas])
  const [connected, setConnected] = useState(false)
  useEffect(() => setConnected(false), [session])
  const ph = PHASE[view.phase]
  const running = session.active
  const task = view.tasks.find(t => t.state === 'running')
  const lastTurn = [...view.turns].reverse().find(t => t.who !== 'note')
  const note = [...view.turns].reverse().find(t => t.who === 'note')
  const caption = view.hearing
    ? { who: 'You', text: view.hearing, live: true }
    : lastTurn ? { who: lastTurn.who === 'you' ? 'You' : 'Voice', text: lastTurn.text + (lastTurn.cut ? ' …' : ''), live: false } : null
  const style = dock ? { left: dock.left, width: dock.width, bottom: dock.bottom } : undefined
  return (
    <section ref={barRef} className={dock ? 'voice-bar docked' : 'voice-bar'} style={style} aria-label="Voice mode" data-testid="voice-bar" data-phase={view.phase}>
      <div className="voice-bar-row">
        <StatusDot variant={ph.tone} pulse={ph.pulse} off={ph.off} size={8} />
        <span className="voice-phase" role="status">{view.muted && running ? 'Muted' : ph.text}</span>
        {running && <VoiceMeter session={session} running={running} />}
        {!running && <span className="voice-bar-fill" />}
        <span className="voice-preview-tag">Preview</span>
        {running
          ? <>
              {view.phase === 'speaking' && <Button variant="ghost" size="sm" onClick={() => session.interrupt()}>Stop talking</Button>}
              <Button variant="secondary" size="sm" aria-pressed={view.muted} onClick={() => session.setMuted(!view.muted)}>{view.muted ? 'Unmute' : 'Mute'}</Button>
              <Button size="sm" onClick={() => endVoiceMode()}>End</Button>
            </>
          : <>
              <Button variant="secondary" size="sm" onClick={() => clearVoiceMode()}>Close</Button>
              <Button size="sm" onClick={() => startVoiceMode()}>Start again</Button>
            </>}
      </div>
      {view.message && !connected && <p className={view.phase === 'failed' ? 'voice-message failed' : 'voice-message'}>{view.message}</p>}
      {connected
        ? <p className="voice-message">ACTIVATE is connected. Press Start again to talk.</p>
        : view.needsActivate && <ConnectActivate host={view.needsActivate.host} onConnected={() => setConnected(true)} />}
      {running && task && (
        <p className="voice-task" data-testid="voice-task">
          <Loader inline decorative size={12} />
          <span className="voice-task-label">Working in the chat</span>
          <span className="voice-task-text" title={task.text}>{task.text}</span>
        </p>
      )}
      {running && caption && (
        <p className={caption.live ? 'voice-caption hearing' : 'voice-caption'} aria-live="polite">
          <span className="voice-who">{caption.who}</span>
          <span className="voice-text">{caption.text}</span>
        </p>
      )}
      {running && !caption && view.phase === 'listening' && (
        <p className="voice-caption hint">Speak when you are ready. What you ask goes into this chat, and the answer is spoken.</p>
      )}
      {running && note && note === view.turns[view.turns.length - 1] && <p className="voice-caption note">{note.text}</p>}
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
