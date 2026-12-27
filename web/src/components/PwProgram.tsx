import { type ReactNode, useCallback, useEffect, useState } from 'react'
import { Button, Callout, Input, Modal } from '@parallelworks/ui'
import { api, announceChange, errText } from './accessShared'
import { pikoSaid } from '../pwcode/pikoUpdate'
import { chooseFileNatively, hasNativeFileChooser } from '../nativeShell'

/** A pw on this computer, as the server checked it
 *  (server-go/internal/pikoinstall/program.go, PW). */
export interface PW {
  path: string
  /** The file path links to, where it is a link. */
  linksTo?: string
  version?: string
  pikoVersion?: string
  /** A development build: a version that is not one of the platform's releases. */
  dev?: boolean
  /** Each place it was found: chosen, path, common, installed. */
  where?: string[]
  /** Why it is not taken, in one sentence. */
  why?: string
  inUse?: boolean
}

/** A piko running now, and the program it runs. */
export interface RunningPiko {
  name: string
  /** The account's piko, which the person's terminal uses too. */
  shared?: boolean
  path?: string
  version?: string
  differs?: boolean
  /** The Studio starts it again on the program in use once nothing runs in it. */
  moving?: boolean
  /** What runs in it now, while it waits. */
  turns?: number
  /** Why the last start again did not happen. */
  moveError?: string
}

/** GET /api/piko/program. */
export interface PwProgramState {
  canChange: boolean
  /** Whether a running piko may be started again from here (a Studio of one person). */
  canRestart?: boolean
  source: 'env' | 'chosen' | 'path' | 'common' | 'none'
  inUse?: PW
  env?: string
  chosenGone?: string
  usual?: PW
  found?: PW[]
  running?: RunningPiko[]
}

/** How a pw was found, as the row says it. */
export const FOUND_HOW: Record<string, string> = {
  chosen: 'chosen here',
  path: 'found on your PATH',
  common: 'found in a usual folder',
  env: 'set by PW_CLI',
  installed: 'installed by the Studio',
}

/** "pw 8.6.0, with piko 0.17.0", and a development build said so. */
export function pwSaid(p: PW): string {
  const pw = p.version ? `pw ${pikoSaid(p.version)}` : 'pw (its version could not be read)'
  return `${pw}${p.pikoVersion ? `, with piko ${pikoSaid(p.pikoVersion)}` : ''}${p.dev ? ', a development build' : ''}`
}

/** The program a running piko runs, by its file where known. */
const runsWhat = (r: RunningPiko) => r.path ?? (r.version ? `pw ${pikoSaid(r.version)}` : 'another program')

/** Reads the state; null until it has. */
export function usePwProgram(): { state: PwProgramState | null; error: string; reload: () => Promise<void> } {
  const [state, setState] = useState<PwProgramState | null>(null)
  const [error, setError] = useState('')
  const reload = useCallback(async () => {
    try {
      setState(await api<PwProgramState>('/api/piko/program'))
      setError('')
    } catch (e) { setError(errText(e)) }
  }, [])
  useEffect(() => { void reload() }, [reload])
  return { state, error, reload }
}

/**
 * Which pw the Studio runs piko from, and its change: one row, the same in
 * Settings, piko and Settings, Accounts, pw CLI. The full path (and what it
 * links to), pw's and piko's versions and how it was found; Change… opens the
 * list of every pw found, with a field for any other program (a development
 * build is often not called pw), each checked before it is kept. PW_CLI set,
 * the row says so and offers no change. Each piko running another program
 * than the one in use is named, as it goes on with the program it started
 * from until it starts again.
 */
export function PwProgram({ notFound, onChanged, ours, fallback, onlyIfSaid }: {
  /** More to say where no pw is found (Accounts: what that stops). */
  notFound?: ReactNode
  onChanged?: () => void
  /** The pw in use is the one the Studio installed. */
  ours?: boolean
  /** Shown until the row is read, and where the server has no answer for it. */
  fallback?: ReactNode
  /** Nothing unless there is something to say: PW_CLI set, or a chosen pw gone. */
  onlyIfSaid?: boolean
}) {
  const { state, reload } = usePwProgram()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState('')
  const [failed, setFailed] = useState('')

  const changed = async (said: string) => {
    setDone(said)
    await reload()
    announceChange()
    onChanged?.()
  }
  const useUsual = async () => {
    setBusy(true); setFailed(''); setDone('')
    try {
      const s = await api<PwProgramState>('/api/piko/program', { method: 'PUT', body: { path: null } })
      await changed(s.inUse ? `The Studio runs the usual pw again: ${s.inUse.path}.` : 'The Studio looks for pw by itself again.')
    } catch (e) { setFailed(errText(e)) } finally { setBusy(false) }
  }

  const restart = async (name: string) => {
    setBusy(true); setFailed(''); setDone('')
    try {
      await api<PwProgramState>('/api/piko/program/restart', { body: { name } })
      await reload()
    } catch (e) { setFailed(errText(e)) } finally { setBusy(false) }
  }
  // While a piko waits to start again, look again now and then.
  const waiting = (state?.running ?? []).some(r => r.moving)
  useEffect(() => {
    if (!waiting) return
    const t = window.setInterval(() => void reload(), 5000)
    return () => window.clearInterval(t)
  }, [waiting, reload])

  // Until the row is read, and where the server has no answer for it, what
  // the page said before.
  if (!state?.source) return <>{fallback ?? null}</>
  if (onlyIfSaid && !state.env && !state.chosenGone) return null
  const p = state.inUse
  const differ = (state.running ?? []).filter(r => r.differs)
  const usualOffered = state.canChange && (state.source === 'chosen' || !!state.chosenGone)
  return (
    <div className="pw-program" data-testid="pw-program">
      <div className="pw-program-row">
        <span className="pw-program-label">Program</span>
        <div className="pw-program-what">
          {p ? (
            <>
              <code data-testid="pw-program-path">{p.path}</code>
              {p.linksTo && <> <span className="muted">links to</span> <code>{p.linksTo}</code></>}
              <div className="muted">{pwSaid(p)}, {FOUND_HOW[state.source] ?? 'found'}{ours ? ', installed by the Studio' : ''}.</div>
            </>
          ) : (
            <span>The Studio finds no pw on this computer. It looked on your PATH and in the usual folders.{notFound ? <> {notFound}</> : null}</span>
          )}
        </div>
      </div>
      {state.canChange && (
        <div className="pw-program-actions">
          <Button variant="secondary" size="sm" disabled={busy} onClick={() => { setOpen(true); setDone(''); setFailed('') }}>Change…</Button>
          {usualOffered && <Button variant="secondary" size="sm" disabled={busy} onClick={() => void useUsual()}>Use the usual one</Button>}
        </div>
      )}
      {usualOffered && (
        <p className="muted pw-program-usual" data-testid="pw-program-usual">
          {state.usual
            ? <>The usual one is <code>{state.usual.path}</code>: {pwSaid(state.usual)}, {FOUND_HOW[state.usual.where?.[0] ?? ''] ?? 'found'}.</>
            : 'No usual one is found on your PATH or in the usual folders.'}
        </p>
      )}
      {state.env && (
        <p className="muted" data-testid="pw-program-env">PW_CLI names this program ({state.env}). It is changed where the Studio is started, not here.</p>
      )}
      {state.chosenGone && (
        <Callout tone="warning" size="sm">
          The pw chosen here, <code>{state.chosenGone}</code>, is not there now.
          {p ? <> The Studio runs <code>{p.path}</code> until you choose again.</> : ' Choose another, or use the usual one.'}
        </Callout>
      )}
      {differ.map(r => (
        <div key={r.name} className="pw-program-running" data-testid="pw-program-running">
          <span className="muted">
            {r.shared ? 'piko for your sign-in' : r.name.charAt(0).toUpperCase() + r.name.slice(1)} still runs <code>{runsWhat(r)}</code>.{' '}
            {r.moving
              ? (r.turns ? `It starts again on this program once nothing runs in it (${r.turns} running now).` : 'It starts again on this program in a moment.')
              : r.shared ? 'Your terminal shares it; it moves when it starts again.' : ''}
          </span>
          {r.moveError && <Callout tone="warning" size="sm">It was not started again: {r.moveError}</Callout>}
          {!r.moving && state.canRestart && (
            <Button variant="secondary" size="sm" disabled={busy} onClick={() => void restart(r.name)}>Start it again</Button>
          )}
        </div>
      ))}
      {done && <p className="muted" role="status">{done}</p>}
      {failed && <Callout tone="error" size="sm">{failed}</Callout>}
      {open && <PwProgramDialog state={state} onClose={() => setOpen(false)} onChosen={async s => { setOpen(false); await changed(`The Studio now runs ${s.inUse?.path ?? 'pw'}.`) }} />}
    </div>
  )
}

/** Every pw found, the one in use marked, and a field for another program,
 *  checked before it is kept. */
export function PwProgramDialog({ state, onClose, onChosen }: {
  state: PwProgramState
  onClose: () => void
  onChosen: (s: PwProgramState) => void | Promise<void>
}) {
  const [found, setFound] = useState<PW[] | null>(null)
  const [picked, setPicked] = useState(state.inUse?.path ?? '')
  const [typed, setTyped] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    let live = true
    api<PwProgramState>('/api/piko/program?all=1')
      .then(s => { if (live) setFound(s.found ?? []) })
      .catch(e => { if (live) { setFound([]); setError(errText(e)) } })
    return () => { live = false }
  }, [])
  const want = typed.trim() || picked
  const use = async () => {
    if (!want) return
    setBusy(true); setError('')
    try {
      await onChosen(await api<PwProgramState>('/api/piko/program', { method: 'PUT', body: { path: want } }))
    } catch (e) { setError(errText(e)) } finally { setBusy(false) }
  }
  const browse = async () => {
    try {
      const f = await chooseFileNatively({ message: 'Choose the pw program' })
      if (f) { setTyped(f); setError('') }
    } catch (e) { setError(errText(e)) }
  }
  return (
    <Modal open onClose={onClose} size="md" title="Which pw the Studio runs"
      description="piko runs from this program. Each one is run before it is kept, to check it answers as pw does and carries a piko this Studio works with."
      onSubmit={() => void use()}
      footer={<>
        <Button variant="secondary" onClick={onClose}>Cancel</Button>
        <Button variant="primary" type="submit" loading={busy} disabled={!want || (!typed.trim() && want === state.inUse?.path)}>Use this program</Button>
      </>}>
      {found === null ? <p className="muted">Looking on this computer…</p> : (
        <ul className="pw-program-list" role="radiogroup" aria-label="pw programs on this computer">
          {found.map(f => (
            <li key={f.path}>
              <label className={f.why ? 'pw-program-option refused' : 'pw-program-option'}>
                <input type="radio" name="pw-program" value={f.path} disabled={!!f.why} checked={!typed.trim() && picked === f.path}
                  onChange={() => { setPicked(f.path); setTyped(''); setError('') }} />
                <span>
                  <code>{f.path}</code>{f.inUse && <strong className="pw-program-inuse"> in use</strong>}
                  {f.linksTo && <> <span className="muted">links to</span> <code>{f.linksTo}</code></>}
                  <span className="muted block">{f.why ?? pwSaid(f)}{f.where?.length ? ` · ${f.where.map(w => FOUND_HOW[w] ?? w).join(', ')}` : ''}</span>
                </span>
              </label>
            </li>
          ))}
          {found.length === 0 && <li className="muted">No pw is on your PATH or in the usual folders.</li>}
        </ul>
      )}
      <label className="pw-program-other" htmlFor="pw-program-other">Another program, by its full path</label>
      <div className="key-row">
        <div className="grow">
          <Input id="pw-program-other" value={typed} autoComplete="off" spellCheck={false} placeholder="/home/me/src/core/bin/pw-dev"
            onChange={e => { setTyped(e.target.value); setError('') }} />
        </div>
        {hasNativeFileChooser() && <Button variant="secondary" onClick={() => void browse()}>Choose a file…</Button>}
      </div>
      <p className="muted small">Any file name will do: a development build is often not called pw.</p>
      {error && <div role="alert"><Callout tone="error" size="sm">{error}</Callout></div>}
    </Modal>
  )
}
