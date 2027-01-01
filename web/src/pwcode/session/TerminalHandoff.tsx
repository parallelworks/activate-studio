import { handoffCommandParts, terminalHandoffPanel, usePwCodeTranslations } from '@parallelworks/piko'
import { Button, CopyCodeBlock, IconButton, Popover } from '@parallelworks/ui'
import { TerminalIcon } from '@parallelworks/ui/icons'
import { type RefObject, useCallback, useEffect, useRef, useState } from 'react'
import { openPikoTerminal, terminalProgram } from '../../nativeShell'
import { openPikoInTerminal, pikoReady, type PikoReady } from '../../terminal/socket'
import { pwCode } from '../api'
import { pwCommand } from '../pwCommand'
import './TerminalHandoff.css'

export interface TerminalHandoffProps {
  machine: string
  sessionId: string
  /** The viewer, which a computer's command names. */
  username: string | undefined
  /** The chat's name, which its tab in the Studio's terminal takes. */
  chatLabel?: string
}

/** Whether the last answer said piko never opens in the Studio's terminal
 *  here (the terminal off, sign-in on, Windows). That is mostly so for
 *  every chat, so the next chat's button starts shown or not as the last
 *  answer had it, until its own answer comes. */
let neverHere = false

/** A press's answer when the Studio itself did not answer. */
const NO_ANSWER: PikoReady = { ok: false, why: 'The Studio did not answer. Try again.', standing: false }

/** Whether the Studio's terminal can open the session, asked as it is shown,
 *  as the Studio's settings change, and by ask. */
function usePikoReady(sessionId: string): { answer: PikoReady | null; ask: (session: string) => Promise<PikoReady>; current: RefObject<string | null> } {
  const [answer, setAnswer] = useState<PikoReady | null>(null)
  const current = useRef<string | null>(sessionId)
  const asked = useRef(0)
  const ask = useCallback(async (session: string): Promise<PikoReady> => {
    const n = ++asked.current
    const r = await pikoReady(session).catch(() => NO_ANSWER)
    // Only the latest ask on the chat now open is shown.
    if (n === asked.current && current.current === session) {
      if (r !== NO_ANSWER) neverHere = !r.ok && r.standing
      setAnswer(r)
    }
    return r
  }, [])
  // The answer, asked as the chat opens, decides whether the button shows. A
  // press asks again and acts on that answer alone, so an answer that has
  // changed since (piko's first reply, piko installed) is never missed.
  useEffect(() => {
    current.current = sessionId
    setAnswer(null)
    void ask(sessionId)
    // Gone, or on another chat: an answer still out acts on nothing.
    return () => { current.current = null }
  }, [sessionId, ask])
  // The terminal switched on or off in Settings (or any change of the
  // Studio's settings) shows or hides the button at once.
  useEffect(() => {
    const again = () => { if (current.current) void ask(current.current) }
    window.addEventListener('ade:config-changed', again)
    return () => window.removeEventListener('ade:config-changed', again)
  }, [ask])
  return { answer, ask, current }
}

/** Opens the open session in the Studio's terminal, in one press. Where it
 *  cannot for now, the press opens the commands for any terminal with why;
 *  where it never can here, there is no button. The commands are always in
 *  the header's menu (TerminalCommands). */
export function TerminalHandoff(props: TerminalHandoffProps) {
  const { sessionId, chatLabel } = props
  const title = usePwCodeTranslations('agents')('terminal.title')
  const { answer, ask, current } = usePikoReady(sessionId)
  const [open, setOpen] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  const pressing = useRef<string | null>(null)
  useEffect(() => setOpen(false), [sessionId])
  if (answer ? !answer.ok && answer.standing : neverHere) return null
  const press = async () => {
    const session = sessionId
    if (pressing.current === session) return
    pressing.current = session
    const label = chatLabel?.trim() || 'piko'
    const r = await ask(session).finally(() => { if (pressing.current === session) pressing.current = null })
    // Another chat opened meanwhile, or this one closed: the press was for
    // the one left.
    if (current.current !== session) return
    if (r.ok) openPikoInTerminal({ session, label })
    else setOpen(true)
  }
  return (
    <>
      <IconButton ref={button} icon={<TerminalIcon />} label="Open in the Studio's terminal" size="sm"
        className="pwcode-handoff-main" onClick={() => { void press() }} />
      {open && button.current && (
        <Popover at={button.current} open onOpenChange={setOpen} align="end" finalFocus={button} title={title} className="pwcode-handoff-popover">
          <HandoffPanel {...props} studio={answer} />
        </Popover>
      )}
    </>
  )
}

/** The commands that go on with the session in any terminal, as a header's
 *  menu shows them. */
export function TerminalCommands(props: TerminalHandoffProps) {
  const { answer } = usePikoReady(props.sessionId)
  return <HandoffPanel {...props} studio={answer} />
}

function HandoffPanel({ machine, sessionId, username, studio }: TerminalHandoffProps & { studio: PikoReady | null }) {
  const t = usePwCodeTranslations('agents')
  const { data } = pwCode.useSessions()
  const panel = terminalHandoffPanel(data, machine, sessionId, username, t)
  if (panel.status !== 'ready') {
    return (
      <div className="pwcode-handoff">
        <StudioRefusal ready={studio} />
        <p className="pwcode-handoff-muted">{panel.note}</p>
      </div>
    )
  }
  const resume = sessionCommand(data?.sessions, machine, sessionId, 'resumeCommand') ?? pwCommand(panel.handoff.command)
  // The Studio's launcher's command, where the Studio has one: it finds the
  // chat's daemon itself. #1519's command stays under Details for a
  // terminal without the launcher.
  const open = sessionCommand(data?.sessions, machine, sessionId, 'openCommand')
  const command = open ?? resume
  return (
    <div className="pwcode-handoff">
      <StudioRefusal ready={studio} />
      <p className="pwcode-handoff-muted">{panel.body}</p>
      <div className="pwcode-handoff-command">
        <CopyCodeBlock text={command} label={panel.commandLabel} wrap>
          <CommandText command={command} />
        </CopyCodeBlock>
        {panel.anyTerminal && <p className="pwcode-handoff-note">{panel.anyTerminal}</p>}
      </div>
      {open && <OpenHere sessionId={sessionId} command={open} />}
      {open && (
        <details className="pwcode-handoff-details">
          <summary>Details</summary>
          <p className="pwcode-handoff-note">The same chat with pw itself, for a terminal where the Studio’s command is not found:</p>
          <CopyCodeBlock text={resume} label="pw command" wrap>
            <CommandText command={resume} />
          </CopyCodeBlock>
        </details>
      )}
      {panel.archived && <p className="pwcode-handoff-note">{panel.archived}</p>}
    </div>
  )
}

/** Why the Studio's terminal does not open this chat for now (no piko here,
 *  piko has not answered yet, the chat on another computer): the server's
 *  sentence. Where it never would here, or it would, nothing shows. */
function StudioRefusal({ ready }: { ready: PikoReady | null }) {
  if (!ready || ready.ok || ready.standing) return null
  return <p className="pwcode-handoff-note pwcode-handoff-studio">{ready.why}</p>
}

/** A command the server gives a session on this computer. resumeCommand
 *  reaches the daemon the session is in (the endpoint daemon's or the
 *  Studio's own) and names pw by its path where a new terminal does not
 *  find it; the package's command names neither. openCommand is the
 *  Studio's launcher's (activate-studio piko -r ID, or the Mac app's
 *  command), on a Studio of one its launcher started. */
function sessionCommand(sessions: readonly unknown[] | null | undefined, machine: string, sessionId: string,
  key: 'resumeCommand' | 'openCommand'): string | undefined {
  const row = sessions?.find((s) => {
    const o = s as { id?: unknown; machineId?: unknown }
    return o?.id === sessionId && o?.machineId === machine
  }) as Record<string, unknown> | undefined
  const v = row?.[key]
  return typeof v === 'string' && v !== '' ? v : undefined
}

/** Open in a terminal and Copy command, in the app's own window where it
 *  finds a terminal program: the window opens the launcher's command in
 *  this computer's terminal, given only the chat's id. A browser tab shows
 *  the command only. */
function OpenHere({ sessionId, command }: { sessionId: string; command: string }) {
  const [program, setProgram] = useState('')
  const [said, setSaid] = useState('')
  useEffect(() => {
    let live = true
    void terminalProgram().then((p) => { if (live) setProgram(p) })
    return () => { live = false }
  }, [])
  if (!program) return null
  return (
    <div className="pwcode-handoff-here">
      <div className="pwcode-handoff-buttons">
        <Button variant="primary" icon={<TerminalIcon />}
          onClick={() => { setSaid(''); openPikoTerminal(sessionId).catch((e: unknown) => setSaid(e instanceof Error ? e.message : String(e))) }}>
          Open in a terminal
        </Button>
        <Button variant="outline"
          onClick={() => { navigator.clipboard.writeText(command).then(() => setSaid('Copied.'), () => setSaid('The command could not be copied; select it above.')) }}>
          Copy command
        </Button>
      </div>
      {said && <p className="pwcode-handoff-note" role="status">{said}</p>}
    </div>
  )
}

/** The session reference sits in an atomic box, so a narrow panel breaks the
 *  line before it rather than at a hyphen inside the session id. */
function CommandText({ command }: { command: string }) {
  const { head, session } = handoffCommandParts(command)
  return (
    <span className="pwcode-handoff-text">
      <span aria-hidden="true" className="pwcode-handoff-prompt">$</span>
      {head}
      <span className="pwcode-handoff-session">{session}</span>
    </span>
  )
}
