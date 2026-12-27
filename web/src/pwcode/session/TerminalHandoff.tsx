import { handoffCommandParts, terminalHandoffPanel, usePwCodeTranslations } from '@parallelworks/piko'
import { Button, CopyCodeBlock, IconButton, Popover, useClosePopover } from '@parallelworks/ui'
import { TerminalIcon } from '@parallelworks/ui/icons'
import { useEffect, useState } from 'react'
import { openPikoTerminal, terminalProgram } from '../../nativeShell'
import { pwCode } from '../api'
import { pwCommand } from '../pwCommand'
import './TerminalHandoff.css'

export interface TerminalHandoffProps {
  machine: string
  sessionId: string
  /** The viewer, which a computer's command names. */
  username: string | undefined
  /** Runs the command in the Studio's own terminal; given only where that
   *  terminal reaches the session's machine. */
  onOpenTerminal?: (command: string) => void
}

/** Picks the open session up in pw code: the command copies for any terminal,
 *  and the Studio's terminal runs it in one press where it can. */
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

function HandoffPanel({ machine, sessionId, username, onOpenTerminal }: TerminalHandoffProps) {
  const t = usePwCodeTranslations('agents')
  const { data } = pwCode.useSessions()
  const panel = terminalHandoffPanel(data, machine, sessionId, username, t)
  if (panel.status !== 'ready') return <p className="pwcode-handoff-muted">{panel.note}</p>
  const resume = sessionCommand(data?.sessions, machine, sessionId, 'resumeCommand') ?? pwCommand(panel.handoff.command)
  // The Studio's launcher's command, where the Studio has one: it finds the
  // chat's daemon itself. #1519's command stays under Details for a
  // terminal without the launcher.
  const open = sessionCommand(data?.sessions, machine, sessionId, 'openCommand')
  const command = open ?? resume
  return (
    <div className="pwcode-handoff">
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
      {onOpenTerminal && <OpenInTerminal command={command} onOpen={onOpenTerminal} />}
    </div>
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

function OpenInTerminal({ command, onOpen }: { command: string; onOpen: (command: string) => void }) {
  const t = usePwCodeTranslations('agents')
  const close = useClosePopover()
  return (
    <Button variant="primary" icon={<TerminalIcon />} className="pwcode-handoff-open" onClick={() => { onOpen(command); close() }}>
      {t('terminal.open')}
    </Button>
  )
}
