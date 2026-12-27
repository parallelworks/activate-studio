import { handoffCommandParts, terminalHandoffPanel, usePwCodeTranslations } from '@parallelworks/piko'
import { Button, CopyCodeBlock, IconButton, Popover, useClosePopover } from '@parallelworks/ui'
import { TerminalIcon } from '@parallelworks/ui/icons'
import { useEffect, useState } from 'react'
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

/** Picks the open session up in pw code: the Studio's own terminal opens it
 *  in one press where it can, and the command copies for any terminal. */
export function TerminalHandoff(props: TerminalHandoffProps) {
  const t = usePwCodeTranslations('agents')
  const label = t('terminal.title')
  return (
    <Popover
      trigger={<IconButton icon={<TerminalIcon />} label={label} variant="outline" size="sm" />}
      title={label}
      className="pwcode-handoff-popover"
    >
      <HandoffPanel {...props} />
    </Popover>
  )
}

function HandoffPanel({ machine, sessionId, username, chatLabel }: TerminalHandoffProps) {
  const t = usePwCodeTranslations('agents')
  const { data } = pwCode.useSessions()
  const studio = usePikoReady(sessionId)
  const panel = terminalHandoffPanel(data, machine, sessionId, username, t)
  if (panel.status !== 'ready') {
    return (
      <div className="pwcode-handoff">
        <StudioTerminal ready={studio} sessionId={sessionId} label={chatLabel} />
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
      <StudioTerminal ready={studio} sessionId={sessionId} label={chatLabel} />
      <p className="pwcode-handoff-muted">{panel.body}</p>
      <div className="pwcode-handoff-command">
        <CopyCodeBlock text={command} label={panel.commandLabel} wrap>
          <CommandText command={command} />
        </CopyCodeBlock>
        {panel.anyTerminal && <p className="pwcode-handoff-note">{panel.anyTerminal}</p>}
      </div>
      {open && <OpenHere sessionId={sessionId} command={open} first={studio?.ok !== true} />}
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

/** The server's answer on whether piko opens in the Studio's terminal on
 *  this chat, asked as the panel opens; null until it comes. */
function usePikoReady(sessionId: string): PikoReady | null {
  const [ready, setReady] = useState<PikoReady | null>(null)
  useEffect(() => {
    let live = true
    setReady(null)
    pikoReady(sessionId).then(r => { if (live) setReady(r) }, () => { if (live) setReady(null) })
    return () => { live = false }
  }, [sessionId])
  return ready
}

/** Open in the Studio's terminal: the panel below the page opens piko on
 *  this chat, given its session ID only. Where it would be refused for now
 *  (no piko here, piko has not answered yet, the chat on another computer)
 *  the server's sentence shows in its place; where it never would here
 *  (the terminal off, sign-in on, Windows), nothing does. */
function StudioTerminal({ ready, sessionId, label }: { ready: PikoReady | null; sessionId: string; label?: string }) {
  const close = useClosePopover()
  // While the answer is out, the button's place is kept, so what is under
  // it does not move down under the pointer when it comes.
  if (!ready) {
    return (
      <Button variant="primary" icon={<TerminalIcon />} className="pwcode-handoff-open pwcode-handoff-held"
        aria-hidden="true" tabIndex={-1} disabled>
        Open in the Studio's terminal
      </Button>
    )
  }
  if (!ready.ok) return ready.standing ? null : <p className="pwcode-handoff-note pwcode-handoff-studio">{ready.why}</p>
  return (
    <Button variant="primary" icon={<TerminalIcon />} className="pwcode-handoff-open"
      onClick={() => { openPikoInTerminal({ session: sessionId, label: label?.trim() || 'piko' }); close() }}>
      Open in the Studio's terminal
    </Button>
  )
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
function OpenHere({ sessionId, command, first }: { sessionId: string; command: string; first: boolean }) {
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
        <Button variant={first ? 'primary' : 'outline'} icon={<TerminalIcon />}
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
